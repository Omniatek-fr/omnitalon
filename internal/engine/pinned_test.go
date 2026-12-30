package engine

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
)

func digest(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// fakeArchive returns a .tar.gz holding one llama-server file in a folder.
func fakeArchive(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	content := []byte("#!/bin/sh\n")
	for _, name := range []string{"llama-test/llama-server", "llama-test/libggml-test.so"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		tw.Write(content)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func serve(t *testing.T, files map[string][]byte, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		b, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Write(b)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// install is the install of the first program version: one archive, then the tiny model.
func install(ctx context.Context, dir string, llama, model Asset) (server, modelPath string, err error) {
	in, err := installVariant(ctx, dir, CPU, []Asset{llama}, nil)
	if err != nil {
		return "", "", err
	}
	modelPath = filepath.Join(Root(dir), "models", model.Name)
	if err := download(ctx, model, modelPath, nil); err != nil {
		return "", "", err
	}
	return in.Server, modelPath, nil
}

func assets(srv *httptest.Server, archive, model []byte) (Asset, Asset) {
	return Asset{Name: "llama-test.tar.gz", URL: srv.URL + "/llama-test.tar.gz", SHA256: digest(archive), Size: int64(len(archive))},
		Asset{Name: "tiny.gguf", URL: srv.URL + "/tiny.gguf", SHA256: digest(model), Size: int64(len(model))}
}

func TestBadDigestIsRefused(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	llama.SHA256 = strings.Repeat("0", 64)
	dir := filepath.Join(t.TempDir(), "install")
	if _, _, err := install(context.Background(), dir, llama, tiny); err == nil {
		t.Fatal("a wrong digest must be refused")
	}
	var left []string
	filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && d.Name() != ownerName {
			left = append(left, p)
		}
		return nil
	})
	if len(left) != 0 {
		t.Fatalf("files left after a refused download: %v", left)
	}
}

// A valid install is recognised by its marker, not by the files it holds.
func TestInstallReusesOnlyMarkedInstall(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	dir := t.TempDir()
	server, modelPath, err := install(context.Background(), dir, llama, tiny)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(server) != "llama-server" || filepath.Base(modelPath) != "tiny.gguf" {
		t.Fatalf("paths: %s %s", server, modelPath)
	}
	first := hits.Load()
	if _, _, err := install(context.Background(), dir, llama, tiny); err != nil || hits.Load() != first {
		t.Fatalf("a valid install must be reused without download: err=%v hits=%d->%d", err, first, hits.Load())
	}
	// Files without a matching marker (here: a marker of another digest) are not trusted.
	if err := os.WriteFile(filepath.Join(Root(dir), folderName(CPU), markerName), []byte("other"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(server, []byte("tampered"), 0o755)
	server, _, err = install(context.Background(), dir, llama, tiny)
	if err != nil || hits.Load() == first {
		t.Fatalf("an install without a valid marker must be redone: err=%v", err)
	}
	if b, _ := os.ReadFile(server); string(b) != "#!/bin/sh\n" {
		t.Fatalf("tampered file kept: %q", b)
	}
}

// Brackets in the user's path are part of a name, not a pattern: "[a]" must not reach the folder "a".
func TestBracketsInThePathReachNoOtherFolder(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	parent := t.TempDir()
	mine := filepath.Join(Root(filepath.Join(parent, "a")), folderName(CPU)+".old-mine")
	stale := filepath.Join(Root(filepath.Join(parent, "[a]")), folderName(CPU)+".old-1")
	if _, err := ownRoot(filepath.Join(parent, "[a]")); err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{mine, stale} {
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := install(context.Background(), filepath.Join(parent, "[a]"), llama, tiny); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Errorf("a folder outside the install was removed: %v", err)
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("the old install was not removed")
	}
}

// A folder that Omnitalon did not create is never modified.
func TestForeignFolderIsLeftAlone(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	dir := t.TempDir()
	precious := filepath.Join(Root(dir), folderName(CPU), "mine", "precious.txt")
	if err := os.MkdirAll(filepath.Dir(precious), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(precious, []byte("keep"), 0o644)
	if _, _, err := install(context.Background(), dir, llama, tiny); err == nil || !strings.Contains(err.Error(), "empty or dedicated") {
		t.Fatalf("a foreign folder must be refused: %v", err)
	}
	if b, err := os.ReadFile(precious); err != nil || string(b) != "keep" {
		t.Fatalf("foreign content changed: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(Root(dir), ownerName)); err == nil || hits.Load() != 0 {
		t.Fatal("the foreign folder was touched")
	}
}

// A library lost after the install (antivirus quarantine) is restored by the next Install.
func TestInstallRepairsAMissingFile(t *testing.T) {
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	dir := t.TempDir()
	server, _, err := install(context.Background(), dir, llama, tiny)
	if err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(filepath.Dir(server), "libggml-test.so")
	if err := os.Remove(lib); err != nil {
		t.Fatal(err)
	}
	if _, _, err := install(context.Background(), dir, llama, tiny); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(lib); err != nil {
		t.Fatalf("library not restored: %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(Root(dir), folderName(CPU)+".old-*")); len(left) != 0 {
		t.Fatalf("old folder left: %v", left)
	}
}

func TestPinnedLifecycle(t *testing.T) {
	if os.Getenv("OMNITALON_NET") == "" {
		t.Skip("OMNITALON_NET is not set: no download")
	}
	if f := CheckGlibc(CPU); f != nil {
		t.Skip(f.Error())
	}
	dir := filepath.Join(t.TempDir(), "Dossier d'essai é")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	server, model, err := Install(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	job := proto.Job{ID: "pinned", Engine: proto.Engine{Kind: "llamacpp", ServerPath: server}, Model: proto.Model{Path: model},
		Settings: proto.Settings{Ctx: 128, Parallel: 1}}
	s, err := llamacpp.Start(ctx, job, filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	defer func() {
		if !stopped {
			s.Stop()
		}
	}()
	resp, err := http.Post(s.BaseURL+"/completion", "application/json", strings.NewReader(`{"prompt":"Once upon a time","n_predict":16}`))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Content string `json:"content"`
	}
	err = json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 || out.Content == "" {
		t.Fatalf("completion: status %d, content %q, err %v", resp.StatusCode, out.Content, err)
	}
	t0 := time.Now()
	if err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	stopped = true
	// Stop returns once the process has been reaped; the port must be free soon after.
	for time.Since(t0) < 10*time.Second {
		if l, err := net.Listen("tcp", strings.TrimPrefix(s.BaseURL, "http://")); err == nil {
			l.Close()
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the port is still taken 10 s after Stop")
}

// A stale staging folder that cannot be removed must stop the install: extracting over it would record its files as valid.
func TestStaleStagingThatStaysIsAnError(t *testing.T) {
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs a folder that the owner cannot empty")
	}
	archive, model := fakeArchive(t), []byte("not a model")
	var hits atomic.Int32
	srv := serve(t, map[string][]byte{"/llama-test.tar.gz": archive, "/tiny.gguf": model}, &hits)
	llama, tiny := assets(srv, archive, model)
	dir := t.TempDir()
	root, err := ownRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, folderName(CPU)+".partial", "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(locked, "stale"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chmod(locked, 0o500)
	t.Cleanup(func() { os.Chmod(locked, 0o755) })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, _, err := install(ctx, dir, llama, tiny); err == nil {
		t.Fatal("a staging folder that stays must be an error")
	}
	if hits.Load() != 0 {
		t.Fatalf("nothing must be downloaded before the staging folder is clean: %d hits", hits.Load())
	}
}

// The real engines of b13368 on this PC (set OMNITALON_NET to download them): the processor variant passes Prove with the
// tokens that proveTokens pins, tells its context and layers, and a Vulkan build on a PC without a card is refused as
// "off card" instead of passing for a processor.
func TestRealVariants(t *testing.T) {
	if os.Getenv("OMNITALON_NET") == "" {
		t.Skip("OMNITALON_NET is not set: no download")
	}
	if runtime.GOARCH != "amd64" {
		t.Skip("no pinned build")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	dir := t.TempDir()
	server, model, err := Install(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	in := Installed{Variant: CPU, Server: server}
	if err := Prove(ctx, &in, model); err != nil {
		t.Fatalf("processor: %v", err)
	}
	job := proto.Job{ID: "real", Engine: proto.Engine{Kind: "llamacpp", ServerPath: server}, Model: proto.Model{Path: model},
		Settings: proto.Settings{Ctx: 256, Parallel: 1, KeepMiB: 512}}
	s, err := llamacpp.Start(ctx, job, filepath.Join(dir, "server.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop()
	_, tokens, err := complete(ctx, s.BaseURL)
	if err != nil || len(tokens) < len(proveTokens) || !slices.Equal(tokens[:len(proveTokens)], proveTokens) {
		t.Fatalf("the tokens of the processor build are not the pinned ones: %v %v", tokens, err)
	}
	info := s.Info(ctx)
	t.Logf("version %q, info %+v, command %v", s.Version, info, s.CommandLine)
	// 256 tokens were asked, the tiny model was trained on 128: the engine caps the context, and Info says so.
	if info.Ctx != 128 || info.CtxTrain != 128 || info.TotalLayers != 6 {
		t.Fatalf("info = %+v", info)
	}
	if devices, ok := llamacpp.ListDevices(ctx, server); !ok {
		t.Fatal("the engine did not answer --list-devices")
	} else {
		t.Logf("processor engine sees %d cards", len(devices))
	}
	s.Stop()

	if f := CheckGlibc(Vulkan); f != nil {
		t.Skip(f.Error())
	}
	vk, err := InstallVariant(ctx, dir, Vulkan, nil)
	if err != nil {
		t.Fatal(err)
	}
	devices, _ := llamacpp.ListDevices(ctx, vk.Server)
	err = Prove(ctx, &vk, model)
	t.Logf("vulkan engine sees %v; Prove: %v", devices, err)
	if len(devices) == 0 && code(err) != "engine.offcard" {
		t.Fatalf("a Vulkan engine without a card must be refused as off card: %v", err)
	}
	for _, v := range []Variant{CPU, Vulkan} {
		if _, err := os.Stat(filepath.Join(Root(dir), folderName(v))); err != nil {
			t.Errorf("%s folder: %v", v, err)
		}
	}
}
