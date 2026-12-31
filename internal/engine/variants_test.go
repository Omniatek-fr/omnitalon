package engine

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/fetch"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
)

// want is what the pinned list must hold: the names, sizes and digests of the section "Valeurs" of the models file.
type want struct {
	name   string
	size   int64
	sha256 string
}

var wanted = map[platform][]want{
	{"windows", "amd64", CPU}:    {{"llama-b13368-bin-win-cpu-x64.zip", 27446602, "6ddc1b22f4d41c191097cb1474e6ccc64d76f006c2b178cb04c61e64cddc103f"}},
	{"windows", "amd64", Vulkan}: {{"llama-b13368-bin-win-vulkan-x64.zip", 30696248, "77549767d85ad0fa04d8c5823394baad7b24ee032e2f444b065c65d51e125a07"}},
	{"windows", "amd64", CUDA12}: {
		{"llama-b13368-bin-win-cuda-12.4-x64.zip", 389543210, "3295675782a69300436556f588fc56c3bd09200c6c9a259aca1114c0bcd56654"},
		{"cudart-llama-bin-win-cuda-12.4-x64.zip", 391443627, "8c79a9b226de4b3cacfd1f83d24f962d0773be79f1e7b75c6af4ded7e32ae1d6"}},
	{"windows", "amd64", CUDA13}: {
		{"llama-b13368-bin-win-cuda-13.5-x64.zip", 229711961, "587ec596e095bfdfa796197e47a8cd7116e580bf654d853f46fa5dd6e4efe70e"},
		{"cudart-llama-bin-win-cuda-13.5-x64.zip", 426314199, "c2bf4cc202bfbaaa7a0b75f5082457c3811326947bb216059b72839d844e9cba"}},
	{"linux", "amd64", CPU}:    {{"llama-b13368-bin-ubuntu-x64.tar.gz", 24501903, "20bc773e5520fd593df1cd7f51d9845f4b7e565296fbda940db739727358ba83"}},
	{"linux", "amd64", Vulkan}: {{"llama-b13368-bin-ubuntu-vulkan-x64.tar.gz", 29003767, "cf3808175fe69d93f2b5283a9585638603cb61a7b4e6bb7e03fc2f8994ebddd5"}},
	{"linux", "amd64", CUDA12}: {
		{"llama-b13368-bin-ubuntu-cuda-12.8-x64.tar.gz", 242645820, "ded84158a9ea5af84349398dee449a17ab266584a2aa77ddfd1cf8dd7729cf82"},
		{"cudart-llama-b13368-bin-ubuntu-cuda-12.8-x64.tar.gz", 594379620, "c9bd3c9415eecbd5295e160845264d153e6715977be83b3469130d2900f5bc22"}},
	{"darwin", "arm64", Metal}: {{"llama-b13368-bin-macos-arm64.tar.gz", 17629551, "615d610946ca893197d29d6fe4fced29db4a65aafc06c6883617902cdf8b066c"}},
	{"darwin", "arm64", CPU}:   {{"llama-b13368-bin-macos-arm64.tar.gz", 17629551, "615d610946ca893197d29d6fe4fced29db4a65aafc06c6883617902cdf8b066c"}},
}

func TestArchivesPerVariant(t *testing.T) {
	urls := map[string]bool{}
	for key, list := range wanted {
		got, err := archivesFor(key.goos, key.goarch, key.v)
		if err != nil || len(got) != len(list) {
			t.Fatalf("%v: %v %v", key, got, err)
		}
		for i, w := range list {
			a := got[i]
			if a.Name != w.name || a.Size != w.size || a.SHA256 != w.sha256 || a.URL != "https://github.com/ggml-org/llama.cpp/releases/download/b13368/"+w.name {
				t.Errorf("%v[%d] = %+v", key, i, a)
			}
			if urls[a.URL] && key.goos != "darwin" { // one archive computes both ways on a Mac
				t.Errorf("%s is listed twice", a.URL)
			}
			urls[a.URL] = true
		}
	}
	if len(archives) != len(wanted) {
		t.Errorf("%d entries, %d expected", len(archives), len(wanted))
	}
	if _, err := archivesFor("linux", "amd64", CUDA13); err == nil {
		t.Error("the release gives no Linux CUDA 13 build in the pinned list")
	}
	if _, err := archivesFor("windows", "amd64", Metal); err == nil {
		t.Error("Metal is for Macs")
	}
	if got, err := Archives(CPU); runtime.GOARCH == "amd64" && (err != nil || len(got) != 1 || !strings.Contains(got[0].URL, Build)) {
		t.Errorf("%+v %v", got, err)
	}
}

func machine(os, cuda string, vendors ...string) hardware.Machine {
	m := hardware.Machine{OS: os, CUDA: cuda}
	for _, v := range vendors {
		m.Cards = append(m.Cards, hardware.Card{Vendor: v, Kind: hardware.Dedicated})
	}
	return m
}

func TestVariantsOrder(t *testing.T) {
	for _, c := range []struct {
		name string
		m    hardware.Machine
		want []Variant
		skip map[Variant]string
	}{
		{"CUDA 13", machine("windows", "13.0", "nvidia"), []Variant{CUDA13, CUDA12, Vulkan, CPU}, nil},
		{"CUDA 12", machine("windows", "12.4", "nvidia"), []Variant{CUDA12, Vulkan, CPU}, map[Variant]string{CUDA13: SkipOldCUDA}},
		{"CUDA 11", machine("windows", "11.8", "nvidia"), []Variant{Vulkan, CPU}, map[Variant]string{CUDA13: SkipOldCUDA, CUDA12: SkipOldCUDA}},
		{"no NVIDIA card", machine("windows", "", "amd"), []Variant{Vulkan, CPU}, nil},
		{"no card", machine("linux", ""), []Variant{CPU}, nil},
		{"cards not read", hardware.Machine{OS: "windows", CardsUnread: true}, []Variant{Vulkan, CPU}, nil},
		// nvidia-smi is absent but the card is on the bus: Machine.CUDA is empty, and the reason is given.
		{"driver silent", machine("linux", "", "nvidia"), []Variant{Vulkan, CPU}, map[Variant]string{CUDA13: SkipNoDriver, CUDA12: SkipNoDriver}},
		// Linux has no CUDA 13 build in the pinned list.
		{"Linux CUDA 13", machine("linux", "13.0", "nvidia"), []Variant{CUDA12, Vulkan, CPU}, map[Variant]string{CUDA13: SkipNoBuild}},
		{"Linux CUDA 12", machine("linux", "12.8", "nvidia"), []Variant{CUDA12, Vulkan, CPU}, map[Variant]string{CUDA13: SkipOldCUDA}},
		{"two cards", machine("windows", "13.1", "intel", "nvidia"), []Variant{CUDA13, CUDA12, Vulkan, CPU}, nil},
		{"Mac", machine("darwin", "", "apple"), []Variant{Metal, CPU}, nil},
	} {
		order, skipped := Candidates(c.m)
		if !slices.Equal(order, c.want) || !slices.Equal(Variants(c.m), c.want) {
			t.Errorf("%s: order %v, want %v", c.name, order, c.want)
		}
		if c.skip == nil {
			c.skip = map[Variant]string{}
		}
		if len(skipped) != len(c.skip) {
			t.Errorf("%s: skipped %v, want %v", c.name, skipped, c.skip)
		}
		for v, why := range c.skip {
			if skipped[v] != why {
				t.Errorf("%s: %s skipped for %q, want %q", c.name, v, skipped[v], why)
			}
		}
	}
}

// Each reason of a Mac that no engine suits is said, and nothing on the others.
func TestMacFault(t *testing.T) {
	good := mac{apple: true, major: 13, minor: 3}
	for _, c := range []struct {
		m    mac
		arch string
		want string
	}{
		{good, "arm64", ""}, {mac{apple: true, major: 26}, "arm64", ""}, {mac{apple: true}, "arm64", ""},
		{mac{apple: true, major: 13, minor: 2}, "arm64", "engine.macos"}, {mac{apple: true, major: 12, minor: 7}, "arm64", "engine.macos"},
		{mac{major: 14}, "amd64", "engine.intel"}, {mac{apple: true, translated: true, major: 14}, "amd64", "engine.intel rosetta"},
	} {
		got := ""
		if f := macFault(c.m, c.arch); f != nil {
			why, _ := f.Params["why"].(string)
			got = strings.TrimSpace(f.Code + " " + why)
		}
		if got != c.want {
			t.Errorf("%+v: %q, want %q", c.m, got, c.want)
		}
	}
}

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	for _, n := range names {
		if err := tw.WriteHeader(&tar.Header{Name: n, Mode: 0o755, Size: int64(len(files[n])), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(files[n]))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for n, c := range files {
		w, err := zw.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, c)
	}
	zw.Close()
	return buf.Bytes()
}

// hosts serves files and counts the requests per path.
type hosts struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
}

func newHosts(t *testing.T, files map[string][]byte) *hosts {
	t.Helper()
	h := &hosts{hits: map[string]int{}}
	h.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.hits[r.URL.Path]++
		h.mu.Unlock()
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(h.Close)
	return h
}

func (h *hosts) count(path string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hits[path]
}

func (h *hosts) asset(path string, body []byte) Asset {
	return Asset{Name: path[1:], URL: h.URL + path, SHA256: digest(body), Size: int64(len(body))}
}

// A CUDA variant is two archives in one folder; the CPU variant, one in another.
func twoVariants(t *testing.T) (h *hosts, cpu, cuda []Asset) {
	t.Helper()
	engineTar := fakeArchive(t)
	cudaTar := tarGz(t, map[string]string{"llama-test/llama-server": "#!/bin/sh\n", "llama-test/libggml-cuda.so": "cuda backend"})
	libsTar := tarGz(t, map[string]string{"cudart-test/libcudart.so.12": "cudart", "cudart-test/libcublas.so.12": "cublas"})
	h = newHosts(t, map[string][]byte{"/cpu.tar.gz": engineTar, "/cuda.tar.gz": cudaTar, "/libs.tar.gz": libsTar})
	return h, []Asset{h.asset("/cpu.tar.gz", engineTar)}, []Asset{h.asset("/cuda.tar.gz", cudaTar), h.asset("/libs.tar.gz", libsTar)}
}

// Variants live in folders of their own: one is repaired, the other is neither downloaded nor touched.
func TestVariantsLiveSideBySide(t *testing.T) {
	h, cpu, cuda := twoVariants(t)
	dir, ctx := t.TempDir(), context.Background()
	inCPU, err := installVariant(ctx, dir, CPU, cpu, nil)
	if err != nil {
		t.Fatal(err)
	}
	inCUDA, err := installVariant(ctx, dir, CUDA12, cuda, nil)
	if err != nil {
		t.Fatal(err)
	}
	if inCPU.Variant != CPU || inCUDA.Variant != CUDA12 || filepath.Dir(inCPU.Server) == filepath.Dir(inCUDA.Server) {
		t.Fatalf("%+v %+v", inCPU, inCUDA)
	}
	for _, v := range []Variant{CPU, CUDA12} {
		if _, err := os.Stat(filepath.Join(Root(dir), folderName(v), markerName)); err != nil {
			t.Fatalf("%s has no marker of its own: %v", v, err)
		}
	}
	before, _ := os.Stat(inCPU.Server)
	if err := os.Remove(filepath.Join(filepath.Dir(inCUDA.Server), "libggml-cuda.so")); err != nil {
		t.Fatal(err)
	}
	cpuHits := h.count("/cpu.tar.gz")
	again, err := installVariant(ctx, dir, CUDA12, cuda, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(again.Server), "libggml-cuda.so")); err != nil {
		t.Fatalf("not repaired: %v", err)
	}
	if h.count("/cpu.tar.gz") != cpuHits || h.count("/cuda.tar.gz") != 2 || h.count("/libs.tar.gz") != 2 {
		t.Fatalf("hits: cpu %d, cuda %d, libs %d", h.count("/cpu.tar.gz"), h.count("/cuda.tar.gz"), h.count("/libs.tar.gz"))
	}
	if after, _ := os.Stat(inCPU.Server); !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the processor variant was touched by the repair of another")
	}
	// Nothing is left over: no archive, no staging folder.
	entries, _ := os.ReadDir(Root(dir))
	for _, e := range entries {
		if strings.Contains(e.Name(), "partial") || strings.Contains(e.Name(), ".old-") || e.Name() == "downloads" {
			t.Errorf("left over: %s", e.Name())
		}
	}
}

// The libraries of the second archive must be where the system looks for them, and the marker lists the files of both.
func TestCUDALibrariesAreFound(t *testing.T) {
	_, _, cuda := twoVariants(t)
	dir := t.TempDir()
	in, err := installVariant(context.Background(), dir, CUDA12, cuda, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(Root(dir), folderName(CUDA12), markerName))
	for _, f := range []string{"libggml-cuda.so", "libcudart.so.12", "libcublas.so.12"} {
		if !strings.Contains(string(raw), f) {
			t.Errorf("%s is not in the marker of the variant: %s", f, raw)
		}
	}
	if runtime.GOOS == "linux" {
		// The tarball of the libraries is a sibling folder: the environment points at it.
		env := strings.Join(llamacpp.Env(in.Server), "\n")
		libs := filepath.Join(Root(dir), folderName(CUDA12), "cudart-test")
		if !strings.Contains(env, "LD_LIBRARY_PATH="+libs) {
			t.Errorf("the libraries folder is not on the library path: %s", env)
		}
	}
}

// On Windows the archives are flat: the DLLs of the second one land next to llama-server.exe, where Windows looks first.
func TestWindowsCUDALibrariesAreBesideTheServer(t *testing.T) {
	engineZip := zipOf(t, map[string]string{"llama-server.exe": "exe", "ggml-cuda.dll": "backend"})
	libsZip := zipOf(t, map[string]string{"cudart64_12.dll": "rt", "cublas64_12.dll": "blas"})
	h := newHosts(t, map[string][]byte{"/engine.zip": engineZip, "/libs.zip": libsZip})
	dir := t.TempDir()
	in, err := installVariant(context.Background(), dir, CUDA12, []Asset{h.asset("/engine.zip", engineZip), h.asset("/libs.zip", libsZip)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"cudart64_12.dll", "cublas64_12.dll", "ggml-cuda.dll"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(in.Server), f)); err != nil {
			t.Errorf("%s is not beside llama-server.exe: %v", f, err)
		}
	}
}

// The progress covers the archives together, never goes back and ends at the total.
func TestProgressCoversEveryArchive(t *testing.T) {
	_, _, cuda := twoVariants(t)
	var last, total int64
	_, err := installVariant(context.Background(), t.TempDir(), CUDA12, cuda, func(done, of int64) {
		if done < last {
			t.Errorf("progress goes back: %d after %d", done, last)
		}
		last, total = done, of
	})
	if err != nil || total != cuda[0].Size+cuda[1].Size || last != total {
		t.Fatalf("done %d of %d, %v", last, total, err)
	}
}

// The engine folder of the first version goes when it carries our marker, with its leftovers; other folders stay.
func TestLegacyEngineFolderIsRemoved(t *testing.T) {
	_, cpu, _ := twoVariants(t)
	dir := t.TempDir()
	root, err := ownRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	write := func(rel, text string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(text), 0o644)
	}
	write("engine/llama-server", "old")
	write("engine/"+markerName, `{"sha256":"x","files":{"llama-server":3}}`)
	write("engine.partial/x", "x")
	write("engine.old-123/x", "x")
	write("models/keep.gguf", "model")
	if _, err := installVariant(context.Background(), dir, CPU, cpu, nil); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"engine", "engine.partial", "engine.old-123"} {
		if _, err := os.Stat(filepath.Join(root, gone)); err == nil {
			t.Errorf("%s was not removed", gone)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "models", "keep.gguf")); err != nil {
		t.Error("the models folder must stay")
	}

	// A folder named engine without our marker is not ours to remove.
	dir = t.TempDir()
	root, _ = ownRoot(dir)
	write("engine/precious.txt", "keep")
	if _, err := installVariant(context.Background(), dir, CPU, cpu, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "engine", "precious.txt")); err != nil {
		t.Error("a folder without our marker was removed")
	}
}

func TestGlibcIsCheckedBeforeAnyDownload(t *testing.T) {
	old := readGlibc
	defer func() { readGlibc = old }()
	for _, c := range []struct {
		have        [2]int
		ok          bool
		v           Variant
		fails       bool
		found, need string
	}{
		{[2]int{2, 36}, true, CPU, false, "", ""},
		{[2]int{2, 36}, true, Vulkan, false, "", ""},
		{[2]int{2, 36}, true, CUDA12, true, "2.36", "2.38"},
		{[2]int{2, 38}, true, CUDA13, false, "", ""},
		{[2]int{2, 31}, true, CPU, true, "2.31", "2.34"},
		{[2]int{3, 0}, true, CUDA12, false, "", ""},
		{[2]int{}, false, CUDA12, false, "", ""}, // unreadable, or Windows: the start of the engine tells
	} {
		readGlibc = func() (int, int, bool) { return c.have[0], c.have[1], c.ok }
		f := CheckGlibc(c.v)
		if (f != nil) != c.fails || (f != nil && (f.Code != "engine.glibc" || f.Params["found"] != c.found || f.Params["need"] != c.need)) {
			t.Errorf("glibc %v for %s: %+v", c.have, c.v, f)
		}
	}
	if _, err := Archives(CUDA12); err != nil {
		t.Skip("no CUDA build for this system")
	}
	readGlibc = func() (int, int, bool) { return 2, 36, true }
	_, err := InstallVariant(context.Background(), t.TempDir(), CUDA12, nil)
	var f *fault.Fault
	if !errors.As(err, &f) || f.Code != "engine.glibc" {
		t.Fatalf("err = %v", err)
	}
}

// A download that fails says why with a code: no network, or a refusal of the host. A refusal is never taken for "offline".
func TestDownloadFaults(t *testing.T) {
	oldBackoff := fetch.Backoff
	fetch.Backoff = []time.Duration{time.Millisecond}
	defer func() { fetch.Backoff = oldBackoff }()
	gone := newHosts(t, nil)
	refused := gone.asset("/nothing.tar.gz", []byte("x"))
	if err := download(context.Background(), refused, filepath.Join(t.TempDir(), "a.tar.gz"), nil); err == nil || fault.Of(err).Code != "engine.download" {
		t.Fatalf("a 404 is engine.download: %v", err)
	}
	gone.Close()
	if err := download(context.Background(), refused, filepath.Join(t.TempDir(), "a.tar.gz"), nil); err == nil || fault.Of(err).Code != "net.offline" {
		t.Fatalf("no server is net.offline: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := download(ctx, refused, filepath.Join(t.TempDir(), "a.tar.gz"), nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled install stays a cancel: %v", err)
	}
}

var (
	fakeOnce sync.Once
	fakePath string
	fakeErr  error
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == guard.Command {
		os.Exit(guard.Main())
	}
	code := m.Run()
	if fakePath != "" {
		os.RemoveAll(filepath.Dir(fakePath))
	}
	os.Exit(code)
}

// fakeServer returns a copy, in a folder of its own, of the fake llama-server of the llamacpp tests.
func fakeServer(t *testing.T) string {
	t.Helper()
	fakeOnce.Do(func() {
		dir, err := os.MkdirTemp("", "omnitalon-fake-")
		if err != nil {
			fakeErr = err
			return
		}
		bin := filepath.Join(dir, "fakeserver")
		if runtime.GOOS == "windows" {
			bin += ".exe"
		}
		if out, err := exec.Command("go", "build", "-o", bin, "./llamacpp/testdata/fakeserver").CombinedOutput(); err != nil {
			fakeErr = errors.New(string(out))
			return
		}
		fakePath = bin
	})
	if fakeErr != nil {
		t.Fatal(fakeErr)
	}
	b, err := os.ReadFile(fakePath)
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), filepath.Base(fakePath))
	if err := os.WriteFile(bin, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func proveWith(t *testing.T, v Variant, env map[string]string) (*Installed, error) {
	t.Helper()
	for k, val := range env {
		t.Setenv(k, val)
	}
	in := &Installed{Variant: v, Server: fakeServer(t)}
	tiny := filepath.Join(t.TempDir(), "tiny.gguf")
	os.WriteFile(tiny, []byte("x"), 0o644)
	return in, Prove(context.Background(), in, tiny)
}

func code(err error) string {
	if f, ok := errors.AsType[*fault.Fault](err); ok {
		return f.Code
	}
	if err == nil {
		return ""
	}
	return "not a fault: " + err.Error()
}

func TestProveAcceptsAGoodEngine(t *testing.T) {
	if _, err := proveWith(t, CPU, nil); err != nil {
		t.Errorf("processor: %v", err)
	}
	if _, err := proveWith(t, CUDA12, map[string]string{"FAKE_PLACE": "card"}); err != nil {
		t.Errorf("card: %v", err)
	}
}

// A variant of the cards whose weights stayed in memory is not what the user asked for: it is refused.
func TestProveRefusesAnOffCardEngine(t *testing.T) {
	for _, v := range []Variant{CUDA13, CUDA12, Vulkan} {
		if _, err := proveWith(t, v, nil); code(err) != "engine.offcard" {
			t.Errorf("%s: %v", v, err)
		}
	}
	// The line "offloaded 5/5 layers to GPU" of the fake log is not a proof: the weights are on the processor.
}

func TestProveRefusesAnEmptyAnswer(t *testing.T) {
	for _, v := range []Variant{CPU, CUDA12} {
		in, err := proveWith(t, v, map[string]string{"FAKE_PLACE": "card", "FAKE_COMPLETION": "empty"})
		if code(err) != "engine.gibberish" || llamacpp.NoCoopMat(in.Server) {
			t.Errorf("%s: %v", v, err)
		}
	}
}

func TestProveRefusesAWrongText(t *testing.T) {
	if in, err := proveWith(t, CUDA12, map[string]string{"FAKE_PLACE": "card", "FAKE_COMPLETION": "wrong"}); code(err) != "engine.gibberish" || llamacpp.NoCoopMat(in.Server) {
		t.Errorf("a wrong text on a card: %v", err)
	}
	// The processor variant has nothing to be compared with: it passes on any text.
	if _, err := proveWith(t, CPU, map[string]string{"FAKE_COMPLETION": "wrong"}); err != nil {
		t.Errorf("processor: %v", err)
	}
}

func TestProveReportsAnEngineThatDoesNotStart(t *testing.T) {
	_, err := proveWith(t, CPU, map[string]string{"FAKE_HELP": "fail"})
	var f *fault.Fault
	if !errors.As(err, &f) || f.Code != "engine.start" || f.Params["variant"] != "cpu" {
		t.Fatalf("err = %v", err)
	}
	if _, err := proveWith(t, CPU, map[string]string{"FAKE_HELP": "nocors"}); code(err) != "engine.start" {
		t.Fatalf("an engine without --cors-origins: %v", err)
	}
}

// A Vulkan engine whose text is empty or wrong is tried once with cooperative matrices off; when that works it is
// remembered, in the Installed and in the folder, so that every later start (even of a bench that only knows the path) uses it.
func TestProveRemembersTheCooperativeMatricesFix(t *testing.T) {
	in, err := proveWith(t, Vulkan, map[string]string{"FAKE_PLACE": "card", "FAKE_COMPLETION": "coopmat"})
	if err != nil {
		t.Fatalf("the retry must pass: %v", err)
	}
	if !in.NoCoopMat || !llamacpp.NoCoopMat(in.Server) || !slices.Contains(llamacpp.Env(in.Server), "GGML_VK_DISABLE_COOPMAT=1") {
		t.Fatalf("not remembered: %+v", in)
	}
	// A later install of the same folder reads the fact back from the disk.
	fresh := Installed{Variant: Vulkan, Server: in.Server, NoCoopMat: llamacpp.NoCoopMat(in.Server)}
	tiny := filepath.Join(t.TempDir(), "tiny.gguf")
	os.WriteFile(tiny, []byte("x"), 0o644)
	if err := Prove(context.Background(), &fresh, tiny); err != nil || !fresh.NoCoopMat {
		t.Fatalf("%+v %v", fresh, err)
	}
}

// When the retry fails as well, nothing is remembered and the first failure is the answer.
func TestProveForgetsAFixThatDoesNotWork(t *testing.T) {
	in, err := proveWith(t, Vulkan, map[string]string{"FAKE_PLACE": "card", "FAKE_COMPLETION": "empty"})
	if code(err) != "engine.gibberish" || in.NoCoopMat || llamacpp.NoCoopMat(in.Server) {
		t.Fatalf("%+v %v", in, err)
	}
	// A card engine that is not Vulkan is not retried.
	if in, err := proveWith(t, CUDA12, map[string]string{"FAKE_PLACE": "card", "FAKE_COMPLETION": "coopmat"}); code(err) != "engine.gibberish" || in.NoCoopMat {
		t.Fatalf("CUDA is not retried: %+v %v", in, err)
	}
}

func TestProveStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	in := &Installed{Variant: CPU, Server: fakeServer(t)}
	tiny := filepath.Join(t.TempDir(), "tiny.gguf")
	os.WriteFile(tiny, []byte("x"), 0o644)
	if err := Prove(ctx, in, tiny); err == nil || code(err) == "engine.gibberish" {
		t.Fatalf("err = %v", err)
	}
}

// The tiny model must go to the card whatever the free memory: with the default target of --fit (1 GiB free per card)
// a busy card would get no layer and a working variant would be refused.
func TestProvePlacesTheWeightsWithoutFitMargin(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	if _, err := proveWith(t, CUDA12, map[string]string{"FAKE_PLACE": "card", "FAKE_ARGS": args}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(args)
	line := strings.Split(string(b), "\n")
	// The last occurrence of an option wins in llama.cpp.
	last := slices.Index(line, "-ngl")
	if last < 1 || !slices.Equal(line[last-2:last+2], []string{"--fit", "off", "-ngl", "99"}) {
		t.Fatalf("command line: %q", line)
	}
}

// An engine that starts and never answers is the engine's fault, coded, not a bare deadline error.
func TestProveTimeoutIsAnEngineFault(t *testing.T) {
	old := proveTimeout
	proveTimeout = 2 * time.Second
	defer func() { proveTimeout = old }()
	_, err := proveWith(t, CUDA12, map[string]string{"FAKE_MODE": "deaf"})
	if f, ok := errors.AsType[*fault.Fault](err); !ok || f.Code != "engine.start" || f.Params["variant"] != "cuda12" {
		t.Fatalf("err = %v", err)
	}
	// The caller's own stop stays a stop.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	t.Setenv("FAKE_MODE", "deaf")
	in := &Installed{Variant: CUDA12, Server: fakeServer(t)}
	tiny := filepath.Join(t.TempDir(), "tiny.gguf")
	os.WriteFile(tiny, []byte("x"), 0o644)
	if err := Prove(ctx, in, tiny); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("caller deadline: %v", err)
	}
}

// A stop during the second Vulkan try is a stop, not the first fault.
func TestProveStopsDuringTheVulkanRetry(t *testing.T) {
	t.Setenv("FAKE_PLACE", "card")
	t.Setenv("FAKE_COMPLETION", "empty")
	in := &Installed{Variant: Vulkan, Server: fakeServer(t)}
	tiny := filepath.Join(t.TempDir(), "tiny.gguf")
	os.WriteFile(tiny, []byte("x"), 0o644)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for !llamacpp.NoCoopMat(in.Server) {
			time.Sleep(100 * time.Microsecond)
		}
		cancel()
	}()
	err := Prove(ctx, in, tiny)
	if !errors.Is(err, context.Canceled) || in.NoCoopMat || llamacpp.NoCoopMat(in.Server) {
		t.Fatalf("%+v %v", in, err)
	}
}

func TestWriteFaultCodesAFullDisk(t *testing.T) {
	wrapped := fmt.Errorf("archive : %w", &os.PathError{Op: "write", Path: "x", Err: syscall.ENOSPC})
	if f := fault.Of(writeFault(wrapped, "a.tar.gz")); f.Code != "disk.full" {
		t.Fatalf("code %s", f.Code)
	}
	if other := errors.New("boom"); writeFault(other, "x") != other {
		t.Fatal("another error must stay as it is")
	}
}

// A later archive that cannot be downloaded must not leave the extracted first one on the disk.
func TestFailedLaterArchiveLeavesNoStaging(t *testing.T) {
	_, _, cuda := twoVariants(t)
	cuda[1].URL += "-missing"
	oldBackoff := fetch.Backoff
	fetch.Backoff = []time.Duration{time.Millisecond}
	defer func() { fetch.Backoff = oldBackoff }()
	dir := t.TempDir()
	if _, err := installVariant(context.Background(), dir, CUDA12, cuda, nil); fault.Of(err).Code != "engine.download" {
		t.Fatalf("err = %v", err)
	}
	entries, _ := os.ReadDir(Root(dir))
	for _, e := range entries {
		if strings.Contains(e.Name(), "partial") {
			t.Errorf("left over: %s", e.Name())
		}
	}
}

// An old folder that cannot be removed does not block the install of a variant.
func TestStuckLegacyFolderDoesNotBlock(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a folder that Unix permissions can lock")
	}
	_, cpu, _ := twoVariants(t)
	dir := t.TempDir()
	root, _ := ownRoot(dir)
	legacy := filepath.Join(root, "engine")
	os.MkdirAll(filepath.Join(legacy, "sub"), 0o755)
	os.WriteFile(filepath.Join(legacy, "sub", "f"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(legacy, markerName), []byte(`{"sha256":"x","files":{"sub/f":1}}`), 0o644)
	os.Chmod(filepath.Join(legacy, "sub"), 0o555)
	defer os.Chmod(filepath.Join(legacy, "sub"), 0o755)
	if _, err := installVariant(context.Background(), dir, CPU, cpu, nil); err != nil {
		t.Fatalf("blocked: %v", err)
	}
}
