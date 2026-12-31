package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// Why a variant is left out of the order of trial (see Candidates).
const (
	SkipNoDriver = "no_driver"    // an NVIDIA card is there but the driver does not answer (nvidia-smi absent or silent)
	SkipOldCUDA  = "cuda_too_old" // the driver announces a CUDA version older than the build
	SkipNoBuild  = "no_build"     // no pinned build of this variant for this system
)

// Variants returns the variants to try on this PC, in order: the best first, the processor always last. The caller installs
// each one and keeps the first that passes Prove.
func Variants(m hardware.Machine) []Variant {
	order, _ := Candidates(m)
	return order
}

// Candidates returns the order of Variants and, for each variant of the cards that was left out although the PC could
// have used it, one of the Skip reasons: the interface says why an NVIDIA card is not used.
func Candidates(m hardware.Machine) (order []Variant, skipped map[Variant]string) {
	skipped = map[Variant]string{}
	goos := m.OS
	if goos == "" {
		goos = runtime.GOOS
	}
	add := func(v Variant) {
		if _, err := archivesFor(goos, archOf(goos), v); err != nil {
			skipped[v] = SkipNoBuild
			return
		}
		order = append(order, v)
	}
	if len(m.Cards) == 0 && !m.CardsUnread { // the PC was read and has no card: nothing to download for one, nothing to warn about
		add(CPU)
		return order, skipped
	}
	if goos == "darwin" {
		add(Metal)
		return append(order, CPU), skipped
	}
	if slices.ContainsFunc(m.Cards, func(c hardware.Card) bool { return c.Vendor == "nvidia" }) {
		switch major, ok := cudaMajor(m.CUDA); {
		case !ok:
			skipped[CUDA13], skipped[CUDA12] = SkipNoDriver, SkipNoDriver
		case major >= 13:
			add(CUDA13)
			add(CUDA12)
		case major == 12:
			skipped[CUDA13] = SkipOldCUDA
			add(CUDA12)
		default:
			skipped[CUDA13], skipped[CUDA12] = SkipOldCUDA, SkipOldCUDA
		}
	}
	add(Vulkan)
	return append(order, CPU), skipped
}

// cudaMajor reads the major number of a CUDA version such as "13.0" or "12.4".
func cudaMajor(v string) (int, bool) {
	major, _, _ := strings.Cut(strings.TrimSpace(v), ".")
	n, err := strconv.Atoi(major)
	return n, err == nil && n > 0
}

// The first tokens that the tiny model writes after proveText at temperature 0, read from the processor build b13368.
// Every variant must give them: a card that computes badly (empty text, other tokens) is refused.
const proveText = "Once upon a time"

var proveTokens = []int{432, 383, 286, 261}

// proveTimeout is a variable for the tests.
var proveTimeout = 6 * time.Minute

// Prove starts the engine of a variant with the tiny model and asks for 16 tokens at temperature 0. It checks that the
// engine starts, that the text is not empty, that a variant of the cards gives the tokens of the processor build, and that
// the weights went to a card. The errors are *fault.Fault: engine.start (with engine.glibc and engine.vcruntime when the
// start says why), engine.gibberish (empty or wrong text), engine.offcard (no weights on a card).
//
// A Vulkan engine that gives an empty or wrong text is tried once more with cooperative matrices turned off
// (GGML_VK_DISABLE_COOPMAT=1). When that works, the engine is marked on disk and in in: every later start uses it.
// The processor variant is refused only for an empty text: it has no other variant behind it to compare with.
func Prove(ctx context.Context, in *Installed, tiny string) error {
	err := prove(ctx, *in, tiny)
	var f *fault.Fault
	if err == nil || !errors.As(err, &f) || f.Code != "engine.gibberish" || in.Variant != Vulkan || in.NoCoopMat {
		return err
	}
	if llamacpp.SetNoCoopMat(in.Server) != nil {
		return err
	}
	retry := *in
	retry.NoCoopMat = true
	if rerr := prove(ctx, retry, tiny); rerr != nil {
		llamacpp.ClearNoCoopMat(in.Server)
		if ctx.Err() != nil { // the user stopped the program during the retry: that is the answer, not the first fault
			return ctx.Err()
		}
		return err
	}
	*in = retry
	return nil
}

// proveExtra puts the weights on the card whatever the free memory: the 1 MiB model fits anywhere, and the default
// target of --fit (1 GiB free per card) would otherwise leave it on the processor of a PC whose card is busy.
var proveExtra = []string{"--fit", "off", "-ngl", "99"}

func prove(caller context.Context, in Installed, tiny string) error {
	ctx, cancel := context.WithTimeout(caller, proveTimeout)
	defer cancel()
	// stopped returns the caller's own stop; the internal timeout is an engine that never answers.
	stopped := func(err error) error {
		if caller.Err() != nil {
			return caller.Err()
		}
		if ctx.Err() != nil {
			return fault.New(llamacpp.CodeStart, err, "variant", string(in.Variant))
		}
		return nil
	}
	tmp, err := os.MkdirTemp("", "omnitalon-prove-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	job := proto.Job{ID: "prove", Engine: proto.Engine{Kind: "llamacpp", ServerPath: in.Server}, Model: proto.Model{Path: tiny},
		Settings: proto.Settings{Ctx: 128, Parallel: 1, ExtraArgs: slices.Concat(proveExtra, in.Variant.Options())}}
	srv, err := llamacpp.Start(ctx, job, filepath.Join(tmp, "server.log"))
	if err != nil {
		if e := stopped(err); e != nil {
			return e
		}
		code := llamacpp.CodeStart
		if se, ok := errors.AsType[*llamacpp.StartError](err); ok {
			code = se.Code
		}
		return fault.New(code, err, "variant", string(in.Variant))
	}
	defer srv.Stop()
	text, tokens, err := complete(ctx, srv.BaseURL)
	if err != nil {
		if e := stopped(err); e != nil {
			return e
		}
		return fault.New(llamacpp.CodeStart, fmt.Errorf("%w\n%w", err, placement(srv.Log())), "variant", string(in.Variant))
	}
	if in.Variant.OnCard() {
		cards, _, known := llamacpp.Placed(srv.Log())
		var mib float64
		for _, v := range cards {
			mib += v
		}
		if !known || mib <= 0 {
			return fault.New("engine.offcard", placement(srv.Log()), "variant", string(in.Variant))
		}
	}
	if strings.TrimSpace(text) == "" {
		return fault.New("engine.gibberish", placement(srv.Log()), "variant", string(in.Variant), "why", "empty")
	}
	if in.Variant.OnCard() && !slices.Equal(tokens[:min(len(tokens), len(proveTokens))], proveTokens) {
		return fault.New("engine.gibberish", fmt.Errorf("tokens %v, want %v\n%w", tokens, proveTokens, placement(srv.Log())), "variant", string(in.Variant), "why", "wrong")
	}
	return nil
}

// complete asks the server for 16 tokens at temperature 0 and returns the text and the token numbers.
func complete(ctx context.Context, base string) (text string, tokens []int, err error) {
	body, _ := json.Marshal(map[string]any{"prompt": proveText, "n_predict": 16, "temperature": 0, "return_tokens": true, "cache_prompt": false})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/completion", bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", nil, err
	}
	var out struct {
		Content string `json:"content"`
		Tokens  []int  `json:"tokens"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(data, &out) != nil {
		return "", nil, fmt.Errorf("completion: HTTP %d, %.200s", resp.StatusCode, data)
	}
	return out.Content, out.Tokens, nil
}
