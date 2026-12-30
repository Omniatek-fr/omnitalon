package models

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

type fixture struct {
	srv   *httptest.Server
	blobs map[string][]byte // by path in the repository
	mu    sync.Mutex
	hits  int
	rng   []string // Range header of each request
	// serve, when set, answers instead of the plain handler.
	serve func(w http.ResponseWriter, r *http.Request, blob []byte, hit int) bool
}

func (f *fixture) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.hits }
func (f *fixture) reset()     { f.mu.Lock(); defer f.mu.Unlock(); f.hits = 0 }
func (f *fixture) ranges() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.rng...)
}

func newFixture(t *testing.T, files map[string]int) (*fixture, Offer) {
	t.Helper()
	fx := &fixture{blobs: map[string][]byte{}}
	o := Offer{ID: "t/q", Repo: "o/r", Revision: strings.Repeat("a", 40)}
	r := rand.New(rand.NewSource(1))
	for _, name := range []string{"m.gguf", "m-2.gguf"} {
		n, ok := files[name]
		if !ok {
			continue
		}
		b := make([]byte, n)
		r.Read(b)
		fx.blobs[name] = b
		sum := sha256.Sum256(b)
		role := "weights"
		if len(o.Files) > 0 {
			role = "disk_table"
		}
		o.Files = append(o.Files, File{Path: name, Size: int64(n), SHA256: hex.EncodeToString(sum[:]), Role: role})
	}
	fx.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fx.mu.Lock()
		fx.hits++
		hit := fx.hits
		fx.rng = append(fx.rng, r.Header.Get("Range"))
		fx.mu.Unlock()
		name := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		blob, ok := fx.blobs[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if fx.serve != nil && fx.serve(w, r, blob, hit) {
			return
		}
		http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(blob))
	}))
	t.Cleanup(fx.srv.Close)
	oldBase, oldBackoff, oldFree := HubURL, backoff, freeBytes
	HubURL = fx.srv.URL
	backoff = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	freeBytes = func(string) int64 { return 1 << 40 }
	t.Cleanup(func() { HubURL, backoff, freeBytes = oldBase, oldBackoff, oldFree })
	return fx, o
}

// cutAfter answers the first request with n bytes of the file and a closed connection.
func cutAfter(n int) func(http.ResponseWriter, *http.Request, []byte, int) bool {
	return func(w http.ResponseWriter, r *http.Request, blob []byte, hit int) bool {
		if hit != 1 {
			return false
		}
		w.Header().Set("Content-Length", itoa64(len(blob)))
		w.Write(blob[:n])
		w.(http.Flusher).Flush()
		panic(http.ErrAbortHandler)
	}
}

func itoa64(n int) string { return fmtInt(n) }

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}

func TestDownloadResumes(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 3 << 20})
	fx.serve = cutAfter(1_500_000)
	dir := t.TempDir()
	var lastDone, lastTotal int64
	paths, err := fetchAll(context.Background(), dir, o, func(done, total, _ int64) { lastDone, lastTotal = done, total })
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(dir, "o", "r", "m.gguf")
	if len(paths) != 1 || paths[0] != want {
		t.Fatalf("paths %v", paths)
	}
	got, _ := os.ReadFile(want)
	if string(got) != string(fx.blobs["m.gguf"]) {
		t.Error("content differs")
	}
	if _, err := os.Stat(want + PartSuffix); err == nil {
		t.Error("the part is still there")
	}
	if fx.count() != 2 || fx.ranges()[0] != "" || !strings.HasPrefix(fx.ranges()[1], "bytes=") || fx.ranges()[1] == "bytes=0-" {
		t.Errorf("requests: %d %q", fx.count(), fx.rng)
	}
	if lastDone != lastTotal || lastTotal != 3<<20 {
		t.Errorf("progress ends at %d of %d", lastDone, lastTotal)
	}
	// A second call finds the file complete and fetches nothing.
	if _, err := fetchAll(context.Background(), dir, o, nil); err != nil || fx.count() != 2 {
		t.Errorf("second call: %v, %d requests", err, fx.count())
	}
}

func TestDownloadResumesAPartFromAnotherRun(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 2 << 20})
	dir := t.TempDir()
	dest := Dest(dir, o, o.Files[0])
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest+PartSuffix, fx.blobs["m.gguf"][:700_000], 0o644)
	if _, err := fetchAll(context.Background(), dir, o, nil); err != nil {
		t.Fatal(err)
	}
	if fx.count() != 1 || fx.ranges()[0] != "bytes=700000-" {
		t.Errorf("requests %q", fx.rng)
	}
}

// Another program puts a file of that name while the download runs: it stays.
func TestDownloadNeverReplacesAFileThatCame(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	dir := t.TempDir()
	dest := Dest(dir, o, o.Files[0])
	fx.serve = func(http.ResponseWriter, *http.Request, []byte, int) bool {
		os.WriteFile(dest, []byte("of another program"), 0o644)
		return false
	}
	_, err := fetchAll(context.Background(), dir, o, nil)
	if f := fault.Of(err); err == nil || f.Params["reason"] != "exists" {
		t.Errorf("fault %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "of another program" {
		t.Errorf("the file was replaced (%d bytes)", len(b))
	}
}

// fetchAll is Download for a folder where nothing is ours.
func fetchAll(ctx context.Context, dir string, o Offer, p Progress) ([]string, error) {
	return Download(ctx, dir, o, p, Guard{})
}

type slowRead struct {
	io.ReadCloser
	d time.Duration
}

func (s slowRead) Read(p []byte) (int, error) { time.Sleep(s.d); return s.ReadCloser.Read(p) }

// slowDisk makes every read for a digest last d more, and counts the files opened for one.
func slowDisk(t *testing.T, d time.Duration) *int {
	old, opened := openRead, new(int)
	openRead = func(name string) (io.ReadCloser, error) {
		f, err := old(name)
		if err != nil {
			return nil, err
		}
		*opened++
		return slowRead{f, d}, nil
	}
	t.Cleanup(func() { openRead = old })
	return opened
}

// Reading the start of a big file again lasts longer than the wait allowed to a silent server.
func TestResumeWithADigestSlowerThanTheStall(t *testing.T) {
	oldStall := stall
	stall = 500 * time.Millisecond
	t.Cleanup(func() { stall = oldStall })
	fx, o := newFixture(t, map[string]int{"m.gguf": 8 << 20})
	slowDisk(t, 250*time.Millisecond) // 4 reads of 1 MiB: twice the stall
	dir := t.TempDir()
	dest := Dest(dir, o, o.Files[0])
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest+PartSuffix, fx.blobs["m.gguf"][:4<<20], 0o644)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fetchAll(ctx, dir, o, nil); err != nil {
		t.Fatal(err)
	}
	if fx.count() != 1 || fx.ranges()[0] != "bytes=4194304-" {
		t.Errorf("requests %q", fx.ranges())
	}
}

// A server that goes silent is dropped, and the rest is asked again.
func TestASilentServerIsDropped(t *testing.T) {
	oldStall := stall
	stall = 200 * time.Millisecond
	t.Cleanup(func() { stall = oldStall })
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	fx.serve = func(w http.ResponseWriter, r *http.Request, blob []byte, hit int) bool {
		if hit != 1 {
			return false
		}
		w.Header().Set("Content-Length", fmtInt(len(blob)))
		w.Write(blob[:1000])
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := fetchAll(ctx, t.TempDir(), o, nil); err != nil {
		t.Fatal(err)
	}
	if fx.count() != 2 || fx.ranges()[1] != "bytes=1000-" {
		t.Errorf("requests %q", fx.ranges())
	}
}

// A cut in the middle of a run does not read again what this run has already hashed.
func TestACutDoesNotHashAgain(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 3 << 20})
	fx.serve = cutAfter(1_500_000)
	opened := slowDisk(t, 0)
	if _, err := fetchAll(context.Background(), t.TempDir(), o, nil); err != nil {
		t.Fatal(err)
	}
	if fx.count() != 2 || *opened != 0 {
		t.Errorf("%d requests, %d files read again", fx.count(), *opened)
	}
}

// What is already on the disk is counted while it is checked, with no speed: the bar moves.
func TestTheCheckShowsProgress(t *testing.T) {
	for name, have := range map[string]int{"resume": 6 << 20, "complete": 8 << 20} {
		t.Run(name, func(t *testing.T) {
			fx, o := newFixture(t, map[string]int{"m.gguf": 8 << 20})
			slowDisk(t, 200*time.Millisecond)
			dir := t.TempDir()
			dest := Dest(dir, o, o.Files[0])
			os.MkdirAll(filepath.Dir(dest), 0o755)
			file := dest + PartSuffix
			if have == 8<<20 {
				file = dest
			}
			os.WriteFile(file, fx.blobs["m.gguf"][:have], 0o644)
			var during int
			last := int64(-1)
			_, err := fetchAll(context.Background(), dir, o, func(done, total, speed int64) {
				if done < last {
					t.Errorf("went back from %d to %d", last, done)
				}
				if done > 0 && done < int64(have) {
					during++
					if speed != -1 {
						t.Errorf("speed %d while checking", speed)
					}
				}
				last = done
			})
			if err != nil || during == 0 || last != 8<<20 {
				t.Errorf("%v, %d reports during the check, ends at %d", err, during, last)
			}
		})
	}
}

// A part longer than the file is of no use, and must not make the count negative.
func TestDownloadDropsATooLongPart(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	dir := t.TempDir()
	dest := Dest(dir, o, o.Files[0])
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest+PartSuffix, make([]byte, 2<<20), 0o644)
	last := int64(-1)
	if _, err := fetchAll(context.Background(), dir, o, func(d, _, _ int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if fx.ranges()[0] != "" || last != 1<<20 {
		t.Errorf("asked %q, ends at %d of %d", fx.ranges()[0], last, 1<<20)
	}
}

func TestDownloadRestartsWhenTheServerIgnoresRange(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	fx.serve = func(w http.ResponseWriter, r *http.Request, blob []byte, hit int) bool {
		w.Write(blob) // 200 with everything, whatever was asked
		return true
	}
	dir := t.TempDir()
	dest := Dest(dir, o, o.Files[0])
	os.MkdirAll(filepath.Dir(dest), 0o755)
	os.WriteFile(dest+PartSuffix, fx.blobs["m.gguf"][:1000], 0o644)
	var last int64
	if _, err := fetchAll(context.Background(), dir, o, func(d, _, _ int64) { last = d }); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dest); string(got) != string(fx.blobs["m.gguf"]) || last != 1<<20 {
		t.Errorf("restart: %d bytes counted", last)
	}
}

func TestDownloadNeedsRoom(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	need := int64(1<<20) + int64(DiskReserveMiB)<<20
	freeBytes = func(string) int64 { return need - 1 }
	_, err := fetchAll(context.Background(), t.TempDir(), o, nil)
	f := fault.Of(err)
	if f.Code != "disk.room" || f.Params["need_mib"] != int64(DiskReserveMiB+1) || f.Params["free_mib"] != (need-1)>>20 {
		t.Fatalf("%v %+v", err, f.Params)
	}
	if fx.count() != 0 {
		t.Error("a byte was asked for before the room was checked")
	}
	freeBytes = func(string) int64 { return need }
	if _, err := fetchAll(context.Background(), t.TempDir(), o, nil); err != nil {
		t.Errorf("exactly enough room: %v", err)
	}
	// What is already there is not counted again: a part of 1 MiB of 1 MiB needs the reserve only... and nothing if complete.
	dir := t.TempDir()
	fetchAll(context.Background(), dir, o, nil)
	freeBytes = func(string) int64 { return 0 }
	if _, err := fetchAll(context.Background(), dir, o, nil); err != nil {
		t.Errorf("complete file on a full disk: %v", err)
	}
}

// failingDisk writes n bytes, then the disk is full.
type failingDisk struct {
	*os.File
	left int
}

func (d *failingDisk) Write(p []byte) (int, error) {
	if d.left <= 0 {
		return 0, &os.PathError{Op: "write", Path: d.Name(), Err: fullErrno()}
	}
	n := min(len(p), d.left)
	d.left -= n
	n, _ = d.File.Write(p[:n])
	if n < len(p) {
		return n, &os.PathError{Op: "write", Path: d.Name(), Err: fullErrno()}
	}
	return n, nil
}

func fullErrno() error {
	if runtime.GOOS == "windows" {
		return syscall.Errno(112)
	}
	return syscall.ENOSPC
}

func TestDiskFullIsClear(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 2 << 20})
	old := openPart
	openPart = func(name string, flag int) (partFile, error) {
		f, err := os.OpenFile(name, flag, 0o644)
		return &failingDisk{f, 600_000}, err
	}
	t.Cleanup(func() { openPart = old })
	dir := t.TempDir()
	_, err := fetchAll(context.Background(), dir, o, nil)
	if f := fault.Of(err); f.Code != "disk.full" {
		t.Fatalf("%v", err)
	}
	if fx.count() != 1 {
		t.Errorf("a full disk was retried: %d requests", fx.count())
	}
	part := Dest(dir, o, o.Files[0]) + PartSuffix
	if fi, err := os.Stat(part); err != nil || fi.Size() != 600_000 {
		t.Fatalf("the part is kept for the resume: %v %v", fi, err)
	}
	openPart = old // room again
	if _, err := fetchAll(context.Background(), dir, o, nil); err != nil {
		t.Fatal(err)
	}
	if fx.ranges()[1] != "bytes=600000-" {
		t.Errorf("resume asked %q", fx.ranges()[1])
	}
}

func TestTwoPartModel(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20, "m-2.gguf": 2 << 20})
	dir := t.TempDir()
	var calls int
	var last, total int64
	paths, err := fetchAll(context.Background(), dir, o, func(d, tot, _ int64) {
		calls++
		if d < last-(2<<20) || d > tot {
			t.Errorf("progress %d of %d after %d", d, tot, last)
		}
		last, total = d, tot
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) != 2 || filepath.Base(paths[0]) != "m.gguf" || filepath.Base(paths[1]) != "m-2.gguf" {
		t.Errorf("paths %v", paths)
	}
	if total != 3<<20 || last != 3<<20 || calls < 2 {
		t.Errorf("progress %d of %d in %d calls", last, total, calls)
	}
	if fx.count() != 2 {
		t.Errorf("%d requests", fx.count())
	}
}

func TestDownloadChecksTheDigest(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	o.Files[0].SHA256 = strings.Repeat("0", 64)
	dir := t.TempDir()
	_, err := fetchAll(context.Background(), dir, o, nil)
	if f := fault.Of(err); f.Code != "model.download" || f.Params["reason"] != "digest" {
		t.Fatalf("%v", err)
	}
	for _, p := range []string{Dest(dir, o, o.Files[0]), Dest(dir, o, o.Files[0]) + PartSuffix} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s kept", p)
		}
	}
	_ = fx
}

func TestDownloadFaults(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	o.Files[0].Path = "absent.gguf"
	_, err := fetchAll(context.Background(), t.TempDir(), o, nil)
	if f := fault.Of(err); f.Code != "model.download" || f.Params["status"] != 404 || fx.count() != 1 {
		t.Errorf("404: %v after %d requests", err, fx.count())
	}
	fx.reset()
	o.Files[0].Path = "../up.gguf"
	if _, err := fetchAll(context.Background(), t.TempDir(), o, nil); fault.Of(err).Code != "model.download" || fx.count() != 0 {
		t.Errorf("unsafe path: %v", err)
	}
	// A server that always cuts: a few tries, then net.offline.
	fx2, o2 := newFixture(t, map[string]int{"m.gguf": 1 << 20})
	fx2.serve = func(w http.ResponseWriter, r *http.Request, _ []byte, _ int) bool { panic(http.ErrAbortHandler) }
	if _, err := fetchAll(context.Background(), t.TempDir(), o2, nil); fault.Of(err).Code != "net.offline" || fx2.count() != len(backoff)+1 {
		t.Errorf("offline: %v after %d requests", err, fx2.count())
	}
}

func TestCancelIsQuick(t *testing.T) {
	fx, o := newFixture(t, map[string]int{"m.gguf": 4 << 20})
	started := make(chan struct{})
	fx.serve = func(w http.ResponseWriter, r *http.Request, blob []byte, _ int) bool {
		w.Header().Set("Content-Length", fmtInt(len(blob)))
		w.Write(blob[:1000])
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done() // the server never sends the rest
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	dir := t.TempDir()
	go func() { _, err := fetchAll(ctx, dir, o, nil); done <- err }()
	<-started
	time.Sleep(100 * time.Millisecond)
	at := time.Now()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) || time.Since(at) > 2*time.Second {
			t.Errorf("%v after %v", err, time.Since(at))
		}
	case <-time.After(2 * time.Second):
		t.Fatal("still running 2 s after the cancel")
	}
	if fi, err := os.Stat(Dest(dir, o, o.Files[0]) + PartSuffix); err != nil || fi.Size() != 1000 {
		t.Errorf("the part is kept: %v %v", fi, err)
	}
}

// The digest of a big file is the long part: cancelling must not wait for it.
func TestCancelDuringTheDigest(t *testing.T) {
	p := filepath.Join(t.TempDir(), "big")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(16 << 30); err != nil { // sparse: reads as zeros
		t.Skip("no sparse file here:", err)
	}
	f.Close()
	ctx, cancel := context.WithCancel(context.Background())
	res := make(chan error, 1)
	go func() { res <- (&partial{path: p}).load(ctx, &meter{}) }()
	time.Sleep(100 * time.Millisecond)
	at := time.Now()
	cancel()
	if err := <-res; !errors.Is(err, context.Canceled) || time.Since(at) > time.Second {
		t.Errorf("%v after %v", err, time.Since(at))
	}
}

func TestSpeed(t *testing.T) {
	var speeds []int64
	m := &meter{total: 10000, p: func(_, _, s int64) { speeds = append(speeds, s) }}
	m.report(true) // the first report: nothing measured yet
	m.samples[0].at = time.Now().Add(-2 * time.Second)
	m.done = 4000
	m.report(true)
	if len(speeds) != 2 || speeds[0] != -1 || speeds[1] < 1900 || speeds[1] > 2100 {
		t.Errorf("speeds %v", speeds)
	}
}
