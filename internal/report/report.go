// Package report writes the diagnostic file: one text that a user sends when something fails on a PC that nobody else can see.
// It also keeps the log of the program, which is a part of it. Nothing is sent from here.
package report

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/share"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// Source is what a report is made of. Only Dir and Version are needed: what is missing is said, and the rest is written.
type Source struct {
	Dir      string // of the program
	Version  string
	Engine   string       // "llama.cpp b13368"
	Now      string       // what the program that runs is doing, "" when this is another program
	Store    *store.Store // nil: StoreErr says why
	StoreErr error
	Models   string            // folder of the models
	Testing  bool              // a trial runs: nothing is started that would spoil its measures
	Invented *hardware.Machine // the PC of the demo, instead of this one
	Mask     share.Masker
}

// header is the only part that is not masked: nothing in it comes from the PC.
const header = `OMNITALON - FICHIER DE DIAGNOSTIC / DIAGNOSTIC FILE

[FR] Omnitalon a écrit ce fichier sur ton PC parce que tu l'as demandé. Il aide à comprendre une panne : il
décrit le PC, les derniers essais, et contient la fin des journaux du programme et du moteur. Ton nom, le nom de
ton PC, tes dossiers, tes adresses et les numéros de série sont remplacés par <user>, <pc>, <path>, <email>,
<serial>... Le texte de tes discussions n'y est pas. Rien n'est envoyé tout seul : relis-le, puis envoie-le à la
personne qui t'a proposé Omnitalon.

[EN] Omnitalon wrote this file on your PC because you asked for it. It helps to understand a failure: it describes
the PC, the last trials, and holds the end of the logs of the program and of the engine. Your name, the name of your
PC, your folders, your addresses and the serial numbers are replaced by <user>, <pc>, <path>, <email>, <serial>...
The text of your chats is not in it. Nothing is sent by itself: read it, then send it to the person who told you about
Omnitalon.
`

// Limits of the parts. Together they stay under a million bytes, which every mail accepts.
const (
	maxText     = 1_000_000
	maxReadings = 120 << 10
	maxTrials   = 220 << 10
	maxSettings = 20 << 10
	maxLog      = 220 << 10
	maxCrash    = 60 << 10
	maxEngine   = 150 << 10
	maxLaunch   = 80 << 10
	maxLine     = 2000 // characters
)

// These are variables for the tests.
var (
	readingsTime = 40 * time.Second // drivers may hang, and an antivirus reads an engine before its first start
	otherTime    = 15 * time.Second // the database, the files
)

// Build writes the report, masked, in less than a minute whatever the state of the PC: a part that fails or that does not end says
// so, and leaves the others.
func Build(ctx context.Context, s Source) string {
	parts := []struct {
		title string
		max   int
		limit time.Duration
		write func(context.Context, *notes)
	}{
		{"PROGRAM", 10 << 10, otherTime, s.program},
		{"NOW", 20 << 10, otherTime, func(_ context.Context, n *notes) {
			n.add(orNone(s.Now, "Omnitalon was not asked: this file was written by a command"))
		}},
		{"LAST TRIALS", maxTrials, otherTime, s.trials},
		{"THIS PC", maxReadings, readingsTime, s.pc},
		{"SETTINGS", maxSettings, otherTime, s.settings},
		{"LOG OF THE PROGRAM", maxLog + maxCrash + 1<<10, otherTime, func(_ context.Context, n *notes) { n.add(programLog(s.Dir, maxLog)) }},
		{"LOG OF THE ENGINE, LAST START OF A TRIAL", maxEngine, otherTime, func(_ context.Context, n *notes) {
			n.add(engineLog(filepath.Join(s.Dir, "engine.log"), maxEngine, false))
		}},
		{"LOG OF THE LAUNCHED MODEL, WITHOUT THE CHATS", maxLaunch, otherTime, func(_ context.Context, n *notes) {
			n.add(engineLog(filepath.Join(s.Dir, "launch.log"), maxLaunch, true))
		}},
	}
	texts := make([]string, len(parts))
	var all sync.WaitGroup
	for i, p := range parts {
		all.Go(func() {
			text := within(ctx, p.limit, p.write)
			if len(text) > p.max {
				text = text[:p.max]
				text = text[:max(0, strings.LastIndexByte(text, '\n'))] + "\n(cut here)" // never inside a name
			}
			texts[i] = fmt.Sprintf("\n######## %s\n%s\n", p.title, strings.TrimSpace(text))
		})
	}
	all.Wait()
	text := header + tidy(s.Mask.Mask(clean(strings.Join(texts, ""))))
	if len(text) > maxText {
		text = strings.ToValidUTF8(text[:maxText], "") + "\n(cut here)\n"
	}
	return text
}

// notes is a text that can be read while it is written: what came before a part got stuck is kept.
type notes struct {
	mu sync.Mutex
	b  strings.Builder
}

func (n *notes) add(text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.b.WriteString(text + "\n")
}

func (n *notes) line(format string, args ...any) { n.add(fmt.Sprintf(format, args...)) }

func (n *notes) text() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.b.String()
}

// within runs f, and leaves it behind when it does not end.
func within(ctx context.Context, limit time.Duration, f func(context.Context, *notes)) string {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	n, done := &notes{}, make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				n.line("error: panic: %v", p)
			}
		}()
		f(ctx, n)
	}()
	select {
	case <-done:
	case <-time.After(limit + time.Second): // the context gave it a chance to say why
		n.line("error: not finished after %s", limit)
	case <-ctx.Done():
		select {
		case <-done:
		case <-time.After(time.Second):
			n.line("error: not finished after %s", limit)
		}
	}
	return n.text()
}

// clean gives plain lines: no control character, valid UTF-8 whatever the engine wrote.
func clean(text string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' && r != '\n' && r != '\t' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(text, "�"))
}

// tidy shortens the lines, once they are masked: a name cut in two would not be recognized.
func tidy(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if len(l) > maxLine {
			lines[i] = strings.ToValidUTF8(l[:maxLine], "") + "..."
		}
	}
	return strings.Join(lines, "\n")
}

func orNone(text, none string) string {
	if strings.TrimSpace(text) == "" {
		return none
	}
	return text
}

// ours are the names that the program gives in its folder: the user may have chosen one that holds files of his own.
var ours = regexp.MustCompile(`^(?:omnitalon|instance|engine\.log|launch\.log|crash\.log|models$|cache$)`)

func (s Source) program(_ context.Context, n *notes) {
	now := time.Now()
	n.line("omnitalon %s, %s/%s, %s, %s", s.Version, runtime.GOOS, runtime.GOARCH, runtime.Version(), s.Engine)
	n.line("written %s, UTC %s", now.Format("2006-01-02 15:04:05 -0700"), now.UTC().Format("15:04:05"))
	n.line("folder %s", s.Dir)
	for _, name := range []string{"OMNITALON_ENGINE_ARGS", "HTTPS_PROXY", "HTTP_PROXY", "ALL_PROXY"} {
		if v := os.Getenv(name); v != "" {
			n.line("%s=%s", name, v)
		}
	}
	if s.StoreErr != nil {
		n.line("error: the database cannot be read: %v", s.StoreErr)
	}
	entries, err := os.ReadDir(s.Dir)
	if err != nil {
		n.line("error: %v", err)
	}
	others := 0
	for _, e := range entries {
		if !ours.MatchString(e.Name()) {
			others++
		} else if info, err := e.Info(); err == nil {
			n.line("  %s  %12d  %s", info.ModTime().UTC().Format("2006-01-02 15:04:05"), info.Size(), e.Name())
		}
	}
	if others > 0 {
		n.line("  %d other names", others)
	}
	engines, _ := os.ReadDir(filepath.Join(s.Dir, "omnitalon-engine"))
	for _, e := range engines {
		n.line("  omnitalon-engine/%s", e.Name())
	}
}

func (s Source) settings(_ context.Context, n *notes) {
	if s.Store == nil {
		n.line("no database")
		return
	}
	list, err := s.Store.AllSettings()
	if err != nil {
		n.line("error: %v", err)
	}
	for _, kv := range list {
		n.line("%s = %s", kv[0], kv[1])
	}
}
