package models

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Progress receives the bytes done and the bytes to fetch over every file of the offer, and the speed in bytes per
// second (-1 until it is measured). It is called twice a second at most, and once at the end.
// What a former run left on the disk is read again first: it is counted as it is checked, at the speed of the disk,
// and bytesPerSec stays -1 all that time. So done starts at 0 on a resume and climbs to what was already there.
type Progress func(done, total, bytesPerSec int64)

var (
	HubURL = "https://huggingface.co"
	client = &http.Client{Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}}
	// backoff: waits between attempts that received nothing. Variables so that tests are quick.
	backoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second}
	stall   = 60 * time.Second // no byte for this long: the attempt is dropped
	// freeBytes is the free space where dir lives, -1 when unknown.
	freeBytes = diskFree
	// openPart opens the partial file. A variable so that a test can make the disk full.
	openPart = func(name string, flag int) (partFile, error) { return os.OpenFile(name, flag, 0o644) }
	// openRead opens a file to compute its digest. A variable so that a test can make the disk slow.
	openRead = func(name string) (io.ReadCloser, error) { return os.Open(name) }
)

type partFile interface {
	io.Writer
	Sync() error
	Close() error
}

const bufSize = 256 << 10

// Download fetches the files of an offer under dir/<repo>/<file>, one after the other, and returns their paths in
// the order of o.Files (the first one is the file to hand to the engine). A file already complete is checked and
// kept; a partial one (<file>.part) is resumed with a Range request. Every file is checked against its SHA-256.
//
// Faults: disk.room (not enough room, with need_mib and free_mib, before any byte), disk.full (the disk filled up:
// the part stays for the resume), net.offline, model.download (the server refused, or the digest is wrong).
// Cancelling ctx stops within a moment, even while a digest is computed, and returns ctx.Err().
//
// A file that another program wrote is never replaced: when it is the right one it is used, else the fault is model.download
// with the reason exists.
func Download(ctx context.Context, dir string, o Offer, p Progress, g Guard) ([]string, error) {
	if !reRepo.MatchString(o.Repo) || !reRevision.MatchString(o.Revision) || len(o.Files) == 0 {
		return nil, fault.New("model.download", errors.New("offer has no repository or revision"), "reason", "offer")
	}
	paths := make([]string, len(o.Files))
	var total, have int64
	for i, f := range o.Files {
		if err := f.check(); err != nil {
			return nil, fault.New("model.download", err, "reason", "offer")
		}
		paths[i] = Dest(dir, o, f)
		total += f.Size
		have += present(paths[i], f.Size)
	}
	if need := total - have; need > 0 {
		if free := freeBytes(dir); free >= 0 && free < need+int64(DiskReserveMiB)<<20 {
			return nil, fault.New("disk.room", nil, "need_mib", (need+int64(DiskReserveMiB)<<20+1<<20-1)>>20, "free_mib", free>>20)
		}
	}
	m := &meter{total: total, p: p}
	m.report(true)
	for i, f := range o.Files {
		u := HubURL + "/" + o.Repo + "/resolve/" + o.Revision + "/" + escapePath(f.Path)
		if err := fetchFile(ctx, u, paths[i], f, m, g); err != nil {
			return nil, err
		}
	}
	m.report(true)
	return paths, nil
}

// PartSuffix ends the name of a file being fetched. It belongs to this program: others write ".part" files too.
const PartSuffix = ".omnitalon-part"

// Guard says what belongs to the program.
type Guard struct {
	Ours   func(path string) bool          // whether the program wrote the file that is there; nil: never
	Placed func(path string, f File) error // called as soon as a file is in place, before the next one; nil: nothing
}

func (g Guard) ours(path string) bool { return g.Ours != nil && g.Ours(path) }

func exists(f File) error {
	return fault.New("model.download", errors.New("another file has its name"), "reason", "exists", "file", f.Path)
}

// Missing is what Download would fetch: the files and the parts already under dir are left out.
func Missing(dir string, o Offer) int64 {
	n := o.DownloadBytes()
	for _, f := range o.Files {
		n -= present(Dest(dir, o, f), f.Size)
	}
	return n
}

const (
	probeBytes = 24 << 20
	probeWarm  = 700 * time.Millisecond // the first moments of a connection say little of its speed
	probeTime  = 2500 * time.Millisecond
)

// Probe measures the speed of the network on the start of a file of the offer, in bytes per second, for the estimates. It
// lasts about three seconds and keeps nothing. The fault is net.offline when nothing answers.
func Probe(ctx context.Context, o Offer) (bytesPerSec int64, err error) {
	if len(o.Files) == 0 || o.Repo == "" {
		return 0, errors.New("nothing to download")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", HubURL+"/"+o.Repo+"/resolve/"+o.Revision+"/"+escapePath(o.Files[0].Path), nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "omnitalon")
	req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", min(probeBytes, o.Files[0].Size)-1))
	resp, err := client.Do(req)
	if err != nil {
		return 0, fault.New("net.offline", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return 0, fmt.Errorf("the server answered %d", resp.StatusCode)
	}
	buf := make([]byte, bufSize)
	begin := time.Now()
	var all, late int64
	var from time.Time
	for {
		n, err := resp.Body.Read(buf)
		now := time.Now()
		if all += int64(n); from.IsZero() && now.Sub(begin) > probeWarm {
			from = now
		} else if !from.IsZero() {
			late += int64(n)
		}
		if err != nil || now.Sub(begin) > probeTime {
			if s := now.Sub(from).Seconds(); !from.IsZero() && s > 0.3 {
				return int64(float64(late) / s), nil
			}
			return int64(float64(all) / max(now.Sub(begin).Seconds(), 0.001)), nil // a fast network: all came at once
		}
	}
}

func escapePath(p string) string {
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// present is what is already on the disk for a file: all of it when it is there complete, else its partial file.
func present(dest string, size int64) int64 {
	if fi, err := os.Stat(dest); err == nil && fi.Mode().IsRegular() && fi.Size() == size {
		return size
	}
	if fi, err := os.Stat(dest + PartSuffix); err == nil && fi.Mode().IsRegular() && fi.Size() <= size {
		return fi.Size()
	}
	return 0
}

// meter counts the bytes of the whole offer and tells the caller about them.
type meter struct {
	total, done int64
	p           Progress
	last        time.Time
	samples     []sample
}

type sample struct {
	at   time.Time
	done int64
}

func (m *meter) add(n int64) {
	m.done += n
	m.report(false)
}

// checked counts bytes read from the disk: they say nothing about the speed of the network.
func (m *meter) checked(n int64) {
	m.samples = nil
	m.add(n)
}

func (m *meter) report(force bool) {
	now := time.Now()
	if m.p == nil || (!force && now.Sub(m.last) < 500*time.Millisecond) {
		return
	}
	m.last = now
	m.samples = append(m.samples, sample{now, m.done})
	for len(m.samples) > 1 && now.Sub(m.samples[0].at) > 6*time.Second {
		m.samples = m.samples[1:]
	}
	speed := int64(-1)
	if s := m.samples[0]; now.Sub(s.at) >= time.Second && m.done >= s.done {
		speed = int64(float64(m.done-s.done) / now.Sub(s.at).Seconds())
	}
	m.p(m.done, m.total, speed)
}

// ctxReader stops a read when the context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

// partial is a file being fetched. The digest follows the bytes on the disk from one attempt to the next, so that a
// cut does not make the program read gigabytes again.
type partial struct {
	path string
	h    hash.Hash
	n    int64 // bytes of the file in h, and counted by the meter
}

func (p *partial) reset(m *meter) {
	m.add(-p.n)
	p.h, p.n = sha256.New(), 0
}

func (p *partial) sum() string { return hex.EncodeToString(p.h.Sum(nil)) }

// load brings h level with the file on the disk, which it reads only when h does not know it yet.
func (p *partial) load(ctx context.Context, m *meter) error {
	if fi, err := os.Stat(p.path); err == nil && p.h != nil && fi.Size() == p.n {
		return nil
	}
	p.reset(m)
	f, err := openRead(p.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	buf := make([]byte, 1<<20)
	for {
		n, err := ctxReader{ctx, f}.Read(buf)
		p.h.Write(buf[:n])
		p.n += int64(n)
		m.checked(int64(n))
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func diskFull(err error) bool {
	var en syscall.Errno
	if !errors.As(err, &en) {
		return false
	}
	if runtime.GOOS == "windows" {
		return en == 112 || en == 39 // ERROR_DISK_FULL, ERROR_HANDLE_DISK_FULL
	}
	return en == syscall.ENOSPC
}

func fetchFile(ctx context.Context, url, dest string, f File, m *meter, g Guard) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return writeFault(dest, err)
	}
	if fi, err := os.Stat(dest); err == nil && fi.Mode().IsRegular() && fi.Size() == f.Size {
		whole := &partial{path: dest}
		if err := whole.load(ctx, m); err != nil {
			return failure(ctx, err)
		}
		if whole.sum() == f.SHA256 {
			os.Remove(dest + PartSuffix) // useless now
			return nil
		}
		whole.reset(m)
		if !g.ours(dest) {
			return exists(f)
		}
		// Ours, damaged: fetched again.
		if err := os.Remove(dest); err != nil {
			return writeFault(dest, err)
		}
	}
	if _, err := os.Lstat(dest); err == nil && !g.ours(dest) {
		return exists(f)
	}
	part := &partial{path: dest + PartSuffix}
	fails := 0 // attempts in a row that brought no byte
	var lastErr error
	for {
		if fails > 0 {
			if fails > len(backoff) {
				return lastErr
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff[fails-1]):
			}
		}
		got, err := attempt(ctx, url, part, f, m)
		switch {
		case err == nil:
			return finish(part, dest, f, m, g)
		case ctx.Err() != nil:
			return ctx.Err()
		case got > 0:
			fails = 1
		default:
			fails++
		}
		var ft *fault.Fault
		if errors.As(err, &ft) {
			if ft.Code != "net.offline" {
				return err // refused, disk full, damaged: retrying does not help
			}
		}
		lastErr = err
	}
}

// finish checks the digest computed while the file was written, then puts the file in place.
func finish(part *partial, dest string, f File, m *meter, g Guard) error {
	if part.sum() != f.SHA256 {
		part.reset(m)
		os.Remove(part.path)
		return fault.New("model.download", nil, "reason", "digest", "file", f.Path)
	}
	if _, err := os.Lstat(dest); err == nil && !g.ours(dest) { // it came during the download
		os.Remove(part.path)
		return exists(f)
	}
	if err := os.Rename(part.path, dest); err != nil {
		return writeFault(dest, err)
	}
	if g.Placed != nil {
		return g.Placed(dest, f)
	}
	return nil
}

func failure(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fault.New("internal", err)
}

func writeFault(path string, err error) error {
	if diskFull(err) {
		return fault.New("disk.full", err, "free_mib", freeBytes(filepath.Dir(path))>>20)
	}
	return fault.New("internal", err)
}

// attempt fetches what is missing of the file. It returns the bytes received, and a fault with code net.offline
// for a cut or a server that does not answer, which is worth another attempt.
// What is already on the disk is hashed before the request leaves: on a slow disk that lasts minutes, and neither the
// server nor the watchdog would wait.
func attempt(ctx context.Context, url string, part *partial, f File, m *meter) (got int64, err error) {
	if fi, err := os.Stat(part.path); err == nil && fi.Size() > f.Size { // not a part of this file
		if err := os.Remove(part.path); err != nil {
			return 0, writeFault(part.path, err)
		}
	}
	if err := part.load(ctx, m); err != nil {
		return 0, failure(ctx, err)
	}
	offset := part.n
	if offset == f.Size { // stopped between the last byte and the check
		return 0, nil
	}
	actx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	dog := time.AfterFunc(stall, func() { cancel(errStalled) })
	defer dog.Stop()
	req, err := http.NewRequestWithContext(actx, "GET", url, nil)
	if err != nil {
		return 0, fault.New("model.download", err, "reason", "request")
	}
	req.Header.Set("User-Agent", "omnitalon")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, offline(ctx, err)
	}
	defer resp.Body.Close()
	flag := os.O_CREATE | os.O_WRONLY
	switch {
	case resp.StatusCode == http.StatusPartialContent && offset > 0:
		if !strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", offset)) {
			os.Remove(part.path)
			part.reset(m)
			return 0, fault.New("net.offline", errors.New("the server answered another range"))
		}
		flag |= os.O_APPEND
	case resp.StatusCode == http.StatusOK:
		flag |= os.O_TRUNC
		part.reset(m)
	case resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		os.Remove(part.path)
		part.reset(m)
		return 0, fault.New("net.offline", errors.New("range refused: started again"))
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return 0, fault.New("net.offline", fmt.Errorf("server answered %d", resp.StatusCode))
	default:
		return 0, fault.New("model.download", nil, "reason", "http", "status", resp.StatusCode, "file", f.Path)
	}
	out, err := openPart(part.path, flag)
	if err != nil {
		return 0, writeFault(part.path, err)
	}
	defer out.Close()
	buf := make([]byte, bufSize)
	for {
		n, rerr := ctxReader{ctx, resp.Body}.Read(buf)
		if n > 0 {
			dog.Reset(stall)
			if _, werr := out.Write(buf[:n]); werr != nil {
				return got, writeFault(part.path, werr)
			}
			part.h.Write(buf[:n])
			part.n += int64(n)
			got += int64(n)
			m.add(int64(n))
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return got, offline(ctx, rerr)
		}
	}
	if err := out.Sync(); err != nil {
		return got, writeFault(part.path, err)
	}
	if part.n < f.Size {
		return got, fault.New("net.offline", fmt.Errorf("cut at %d of %d bytes", part.n, f.Size))
	}
	return got, nil
}

var errStalled = errors.New("no data received")

func offline(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return fault.New("net.offline", err)
}
