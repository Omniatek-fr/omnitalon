package fetch

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
)

var body = []byte("0123456789")

func sum(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

func init() { Backoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond} }

func want() proto.File { return proto.File{Path: "x", Size: int64(len(body)), SHA256: sum(body)} }

func get(t *testing.T, url, dest string, w proto.File) error {
	t.Helper()
	return Download(context.Background(), http.DefaultClient, url, nil, dest, w, nil)
}

func TestDownloadResumesAfterCut(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Content-Length", "10")
			w.Write(body[:4])
			w.(http.Flusher).Flush()
			panic(http.ErrAbortHandler)
		}
		var from int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		if from != 4 {
			t.Errorf("Range = %q", r.Header.Get("Range"))
		}
		w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-9/10", from))
		w.WriteHeader(http.StatusPartialContent)
		w.Write(body[from:])
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	if err := get(t, srv.URL, dest, want()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(dest)
	if string(b) != string(body) {
		t.Fatalf("contenu %q", b)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Fatal(".part restant")
	}
}

func TestDownloadRestartsWhenRangeIgnored(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", body[:4], 0o644)
	if err := get(t, srv.URL, dest, want()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dest); string(b) != string(body) {
		t.Fatalf("contenu %q", b)
	}
}

func TestDownloadWrongDigest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(body) }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	w := want()
	w.SHA256 = strings.Repeat("0", 64)
	if err := get(t, srv.URL, dest, w); !errors.Is(err, ErrDigest) {
		t.Fatalf("err = %v", err)
	}
	for _, p := range []string{dest, dest + ".part"} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s reste", p)
		}
	}
}

func TestDownloadRefusesMissingDigest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("appel inattendu") }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "a")
	if err := get(t, srv.URL, dest, proto.File{Path: "a"}); err == nil {
		t.Fatal("erreur attendue sans empreinte")
	}
	if _, err := os.Stat(dest); err == nil {
		t.Fatal("fichier écrit sans empreinte")
	}
}

func TestDownloadSkipsWhenPresent(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("appel inattendu") }))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest, body, 0o644)
	if err := get(t, srv.URL, dest, want()); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadRetriesServerErrors(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) < 3 {
			w.WriteHeader(502)
			return
		}
		w.Write(body)
	}))
	defer srv.Close()
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	if err := Download(context.Background(), c, srv.URL, nil, filepath.Join(t.TempDir(), "f"), want(), nil); err != nil {
		t.Fatal(err)
	}
}

func makeZip(t *testing.T, p string, files map[string]string, mode os.FileMode) {
	f, _ := os.Create(p)
	z := zip.NewWriter(f)
	for name, c := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, _ := z.CreateHeader(h)
		w.Write([]byte(c))
	}
	z.Close()
	f.Close()
}

func makeTarGz(t *testing.T, p string, entries []tar.Header) {
	f, _ := os.Create(p)
	g := gzip.NewWriter(f)
	tw := tar.NewWriter(g)
	for _, h := range entries {
		h := h
		if h.Typeflag == tar.TypeReg {
			h.Size = int64(len("c"))
		}
		tw.WriteHeader(&h)
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte("c"))
		}
	}
	tw.Close()
	g.Close()
	f.Close()
}

func TestExtractZipAndTarGz(t *testing.T) {
	d := t.TempDir()
	makeZip(t, filepath.Join(d, "a.zip"), map[string]string{"bin/llama-server": "z"}, 0o755)
	if err := Extract(filepath.Join(d, "a.zip"), filepath.Join(d, "z")); err != nil {
		t.Fatal(err)
	}
	makeTarGz(t, filepath.Join(d, "a.tar.gz"), []tar.Header{{Name: "build/bin/llama-server", Mode: 0o755, Typeflag: tar.TypeReg}})
	if err := Extract(filepath.Join(d, "a.tar.gz"), filepath.Join(d, "t")); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(d, "t", "build", "bin", "llama-server"))
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode()&0o100 == 0 {
		t.Fatal("droit d'exécution perdu")
	}
}

func TestExtractRefusesTraversal(t *testing.T) {
	d := t.TempDir()
	makeZip(t, filepath.Join(d, "a.zip"), map[string]string{"../x": "z"}, 0o644)
	makeTarGz(t, filepath.Join(d, "b.tar.gz"), []tar.Header{{Name: "/abs/x", Mode: 0o644, Typeflag: tar.TypeReg}})
	makeTarGz(t, filepath.Join(d, "c.tar.gz"), []tar.Header{{Name: "lien", Linkname: "/etc", Typeflag: tar.TypeSymlink}})
	for _, a := range []string{"a.zip", "b.tar.gz", "c.tar.gz"} {
		if err := Extract(filepath.Join(d, a), filepath.Join(d, "out", a)); err == nil {
			t.Fatalf("%s : erreur attendue", a)
		}
	}
	if _, err := os.Stat(filepath.Join(d, "out", "x")); !os.IsNotExist(err) {
		t.Fatal("fichier écrit hors du dossier")
	}
}

func TestExtractKeepsInnerSymlink(t *testing.T) {
	d := t.TempDir()
	makeTarGz(t, filepath.Join(d, "a.tar.gz"), []tar.Header{
		{Name: "lib/libggml.so.1", Mode: 0o644, Typeflag: tar.TypeReg},
		{Name: "lib/libggml.so", Linkname: "libggml.so.1", Typeflag: tar.TypeSymlink}})
	if err := Extract(filepath.Join(d, "a.tar.gz"), filepath.Join(d, "o")); err != nil {
		t.Fatal(err)
	}
}

func TestFindServer(t *testing.T) {
	d := t.TempDir()
	name := "llama-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	p := filepath.Join(d, "build", "bin", name)
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, nil, 0o755)
	got, err := FindServer(d)
	if err != nil || got != p {
		t.Fatalf("%q, %v", got, err)
	}
	if _, err := FindServer(t.TempDir()); err == nil {
		t.Fatal("erreur attendue")
	}
}

// Chaîne de liens « .. » qui monte d'un niveau à chaque maillon : rien ne doit être écrit hors du dossier.
func TestExtractRefusesSymlinkChain(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "eng", "x.tmp")
	a := filepath.Join(base, "a.tar.gz")
	f, _ := os.Create(a)
	g := gzip.NewWriter(f)
	w := tar.NewWriter(g)
	w.WriteHeader(&tar.Header{Name: "a/", Typeflag: tar.TypeDir, Mode: 0o755})
	w.WriteHeader(&tar.Header{Name: "a/b", Typeflag: tar.TypeSymlink, Linkname: ".."})
	w.WriteHeader(&tar.Header{Name: "a/b/c", Typeflag: tar.TypeSymlink, Linkname: ".."})
	body := []byte("pwned")
	w.WriteHeader(&tar.Header{Name: "a/b/c/evil", Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(body))})
	w.Write(body)
	w.Close()
	g.Close()
	f.Close()
	Extract(a, root)
	for _, p := range []string{filepath.Join(base, "eng", "evil"), filepath.Join(base, "evil")} {
		if _, err := os.Stat(p); err == nil {
			t.Fatalf("écrit hors du dossier : %s", p)
		}
	}
}

// Un fichier écrit à travers un lien posé par une entrée précédente ne sort pas non plus.
func TestExtractRefusesWriteThroughLink(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "out")
	makeTarGz(t, filepath.Join(base, "a.tar.gz"), []tar.Header{
		{Name: "d", Linkname: ".", Typeflag: tar.TypeSymlink},
		{Name: "d/../../x", Mode: 0o644, Typeflag: tar.TypeReg}})
	Extract(filepath.Join(base, "a.tar.gz"), root)
	if _, err := os.Stat(filepath.Join(base, "x")); err == nil {
		t.Fatal("écrit hors du dossier")
	}
}

func TestDownloadCompletePartIsCheckedBeforeAsking(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
	}))
	defer srv.Close()
	dest := filepath.Join(t.TempDir(), "f")
	os.WriteFile(dest+".part", body, 0o644)
	if err := get(t, srv.URL, dest, want()); err != nil {
		t.Fatal(err)
	}
}

func TestDownloadKeepsTryingWhileBytesArrive(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var from int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		if from > 0 {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-9/10", from))
			w.WriteHeader(http.StatusPartialContent)
		}
		w.Write(body[from : from+1]) // un octet, puis coupure
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()
	c := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	if err := Download(context.Background(), c, srv.URL, nil, filepath.Join(t.TempDir(), "f"), want(), nil); err != nil {
		t.Fatal(err)
	}
}
