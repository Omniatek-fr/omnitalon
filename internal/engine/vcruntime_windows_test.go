package engine

import (
	"context"
	"debug/pe"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// These tests run on a real Windows. Those that download need OMNITALON_NET=1. The folder has a space and an accent.
const (
	trustBadDigest   = windows.Errno(0x80096010) // TRUST_E_BAD_DIGEST
	trustNoSignature = windows.Errno(0x800B0100) // TRUST_E_NOSIGNATURE
)

func handleCount(t *testing.T) uint32 {
	t.Helper()
	proc, err := windows.LoadDLL("kernel32.dll")
	if err != nil {
		t.Fatal(err)
	}
	f, err := proc.FindProc("GetProcessHandleCount")
	if err != nil {
		t.Fatal(err)
	}
	h, _ := windows.GetCurrentProcess()
	var n uint32
	if r, _, e := f.Call(uintptr(h), uintptr(unsafe.Pointer(&n))); r == 0 {
		t.Fatal(e)
	}
	return n
}

func TestWindowsFileVersionIsReadable(t *testing.T) {
	sys, err := windows.GetSystemDirectory()
	if err != nil {
		t.Fatal(err)
	}
	v, err := readFileVersion(filepath.Join(sys, "kernel32.dll"))
	if err != nil || v.Major == 0 {
		t.Fatalf("version de kernel32.dll = %+v, erreur %v", v, err)
	}
	t.Logf("kernel32.dll %d.%d ; runtime to provide : %v", v.Major, v.Minor, systemNeedsRuntime())
}

// tampered copies a file and changes one byte of its code section.
func tampered(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	f, err := pe.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	text := f.Section(".text")
	if text == nil {
		t.Fatal("pas de section .text")
	}
	b[text.Offset+16] ^= 0xFF
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// refused checks that the file is refused with the code, and can be removed at once.
func refused(t *testing.T, path string, code windows.Errno) {
	t.Helper()
	err := verifySigned(path)
	if err == nil || !errors.Is(err, code) {
		t.Errorf("%s : erreur = %v, attendu %#x", filepath.Base(path), err, uintptr(code))
	}
	if err := os.Remove(path); err != nil {
		t.Errorf("%s cannot be removed after the refusal : %v", filepath.Base(path), err)
	}
}

func TestWindowsSignatureOfThePinnedLibraries(t *testing.T) {
	if os.Getenv("OMNITALON_NET") == "" {
		t.Skip("OMNITALON_NET is not set: no download")
	}
	dir := filepath.Join(t.TempDir(), "Dossier d'essai é")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(dir, vcRuntime.Archive.Name)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := download(ctx, vcRuntime.Archive, archive, nil); err != nil {
		t.Fatal(err)
	}
	libs := filepath.Join(dir, "libs")
	os.MkdirAll(libs, 0o755)
	if err := extractRuntime(archive, libs, vcRuntime.Files, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}

	t.Run("real files are accepted quickly", func(t *testing.T) {
		for _, f := range vcRuntime.Files {
			start := time.Now()
			err := verifySigned(filepath.Join(libs, f.Name))
			if d := time.Since(start); err != nil || d > 2*time.Second {
				t.Errorf("%s : erreur %v en %v", f.Name, err, d)
			}
		}
	})
	t.Run("a changed byte is refused", func(t *testing.T) {
		for _, f := range vcRuntime.Files {
			bad := filepath.Join(dir, "bad-"+f.Name)
			tampered(t, filepath.Join(libs, f.Name), bad)
			refused(t, bad, trustBadDigest)
		}
	})
	t.Run("an unsigned program is refused", func(t *testing.T) {
		self := filepath.Join(dir, "unsigned.exe")
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		copyFile(t, exe, self)
		refused(t, self, trustNoSignature)
	})
	t.Run("another publisher is refused with its name", func(t *testing.T) {
		other := os.Getenv("OMNITALON_SIGNED_OTHER")
		if other == "" {
			t.Skip("OMNITALON_SIGNED_OTHER is not set")
		}
		org := os.Getenv("OMNITALON_SIGNED_OTHER_ORG")
		if org == "" {
			t.Fatal("OMNITALON_SIGNED_OTHER_ORG must give the exact organisation of the signer")
		}
		c := filepath.Join(dir, "other"+filepath.Ext(other))
		copyFile(t, other, c)
		err := verifySigned(c)
		t.Logf("organisation lue : %v", err)
		// The exact name: the organisation of the issuer's certificate would be another one.
		if want := fmt.Sprintf("le signataire est %q, pas", org); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("erreur = %v, attendu : %s", err, want)
		}
		if err := os.Remove(c); err != nil {
			t.Errorf("removal after the refusal : %v", err)
		}
	})
	t.Run("1000 checks leak nothing", func(t *testing.T) {
		good := filepath.Join(libs, vcRuntime.Files[0].Name)
		bad := filepath.Join(dir, "loop-bad.dll")
		tampered(t, good, bad)
		verifySigned(good) // warm-up: the system loads its own libraries once
		runtime.GC()
		before := handleCount(t)
		for i := 0; i < 1000; i++ {
			if i%2 == 0 {
				if err := verifySigned(good); err != nil {
					t.Fatalf("tour %d : %v", i, err)
				}
			} else if err := verifySigned(bad); !errors.Is(err, trustBadDigest) {
				t.Fatalf("tour %d : %v", i, err)
			}
			runtime.GC()
		}
		if after := handleCount(t); after > before+50 { // the system opens a few of its own; a leak gives one per check
			t.Errorf("handles: %d before, %d after", before, after)
		}
		if err := os.Remove(bad); err != nil {
			t.Error(err)
		}
	})
}

type refuseAll struct{ n atomic.Int32 }

func (r *refuseAll) RoundTrip(*http.Request) (*http.Response, error) {
	r.n.Add(1)
	return nil, errors.New("network refused by the test")
}

func TestWindowsRealInstallThenOffline(t *testing.T) {
	if os.Getenv("OMNITALON_NET") == "" {
		t.Skip("OMNITALON_NET is not set: no download")
	}
	dir := filepath.Join(t.TempDir(), "Dossier d'essai é")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	server, model, err := Install(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	needed := systemNeedsRuntime()
	t.Logf("server %s; model %s ; runtime to provide : %v", server, model, needed)
	for _, f := range vcRuntime.Files {
		if there := fileExists(filepath.Join(filepath.Dir(server), f.Name)); there != needed {
			t.Errorf("%s beside the server: %v, expected %v", f.Name, there, needed)
		}
	}

	old := httpClient
	rt := &refuseAll{}
	httpClient = &http.Client{Transport: rt}
	defer func() { httpClient = old }()
	server2, model2, err := Install(ctx, dir)
	if err != nil || server2 != server || model2 != model || rt.n.Load() != 0 {
		t.Fatalf("second Install: %v, %d requests (server %q, model %q)", err, rt.n.Load(), server2, strings.TrimSpace(model2))
	}

	// The engine is there without its libraries, as on a PC that lost them: they alone are downloaded.
	t.Run("completed in place", func(t *testing.T) {
		runtimeWanted = func() bool { return true } // also on a PC that has them
		defer func() { runtimeWanted = systemNeedsRuntime }()
		folder := filepath.Join(Root(dir), folderName(CPU))
		path := filepath.Join(folder, markerName)
		var m marker
		b, err := os.ReadFile(path)
		if err == nil {
			err = json.Unmarshal(b, &m)
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range vcRuntime.Files {
			if err := os.Remove(filepath.Join(filepath.Dir(server), f.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			delete(m.Files, runtimeKey(folder, server, f.Name))
		}
		if b, err = json.Marshal(m); err == nil {
			err = os.WriteFile(path, b, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
		seen := &recorder{}
		httpClient = &http.Client{Transport: seen}
		server3, _, err := Install(ctx, dir)
		if err != nil || server3 != server {
			t.Fatalf("Install : %v (serveur %q)", err, server3)
		}
		if len(seen.urls) != 1 || seen.urls[0] != vcRuntime.Archive.URL {
			t.Errorf("requests = %v, expected only %s", seen.urls, vcRuntime.Archive.URL)
		}
		for _, f := range vcRuntime.Files {
			if info, err := os.Stat(filepath.Join(filepath.Dir(server), f.Name)); err != nil || info.Size() != f.Size {
				t.Errorf("%s n'est pas revenu : %v", f.Name, err)
			}
		}
	})
}

// recorder keeps the address of each request.
type recorder struct{ urls []string }

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	r.urls = append(r.urls, req.URL.String())
	return http.DefaultTransport.RoundTrip(req)
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }
