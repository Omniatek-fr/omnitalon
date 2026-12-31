// Package instance ties the program to this PC: its folders, the one program that runs at a time, the browser, sleep.
package instance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// MutexName is the Windows mutex that exists while the program runs. Only the installer tests it (AppMutex of Inno Setup): a
// mutex belongs to one session, and the lock of the data folder to the whole PC.
const MutexName = "Omnitalon.Instance"

const (
	stateName = "instance.json"
	lockName  = "instance.lock" // locked by the program that runs, and never removed while one may start
)

// DataDir is the folder of everything the program writes, except the models when the user chose another place. It may not
// exist yet: Acquire creates it.
func DataDir() (string, error) {
	if runtime.GOOS == "windows" {
		if dir := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(dir) {
			return filepath.Join(dir, "Omnitalon"), nil
		}
		return "", errors.New("LOCALAPPDATA is not set")
	}
	home, err := os.UserHomeDir()
	if runtime.GOOS == "darwin" {
		return filepath.Join(home, "Library", "Application Support", "Omnitalon"), err
	}
	if dir := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(dir) { // the standard says to ignore a relative one
		return filepath.Join(dir, "omnitalon"), nil
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".local", "share", "omnitalon"), nil
}

// State tells a second start how to reach the program that runs.
type State struct {
	Address string `json:"address"` // "127.0.0.1:21100"
	Token   string `json:"token"`   // opens one page
}

// URL opens the interface. The token is in the fragment: the browser never sends it, so it reaches no log.
func (s State) URL() string { return "http://" + s.Address + "/#t=" + s.Token }

// Lock belongs to the one program that runs. The system frees it when the program ends, even killed.
type Lock struct {
	dir  string
	free func()
}

// errHeld is returned by hold when another program has the lock.
var errHeld = errors.New("held by another program")

// Acquire creates dir if needed and takes the lock: the program starts. When another program has it and answers, Acquire
// returns no lock and the state of that program, whose page is then to open. Between the two, a program that is starting does
// not answer yet, and one that ends still has the lock while it stops its engine: Acquire waits for either to settle. After 15
// seconds, the fault is "instance.running".
func Acquire(ctx context.Context, dir string) (*Lock, State, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	for {
		lock, err := acquire(dir)
		if err == nil {
			return lock, State{}, nil
		} else if fault.Of(err).Code != "instance.running" {
			return nil, State{}, err
		}
		s, err := readState(dir)
		if err == nil {
			var conn net.Conn
			if conn, err = new(net.Dialer).DialContext(ctx, "tcp", s.Address); err == nil {
				conn.Close()
				return nil, s, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, State{}, fault.New("instance.running", err)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// acquire tries once. The fault "instance.running" means that another program has the lock.
func acquire(dir string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	free, err := hold(dir)
	if errors.Is(err, errHeld) {
		return nil, fault.New("instance.running", err)
	} else if err != nil {
		return nil, err
	}
	l := &Lock{dir: dir, free: free}
	if err := l.forget(); err != nil { // left by a program that was killed
		l.free()
		return nil, err
	}
	return l, nil
}

// Publish writes the state for the next start, readable by this user only.
func (l *Lock) Publish(s State) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(l.dir, stateName+".*.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = file.Write(raw)
	if err = errors.Join(err, file.Close()); err == nil {
		err = retry(func() error { return os.Rename(file.Name(), filepath.Join(l.dir, stateName)) })
	}
	if err != nil {
		os.Remove(file.Name())
	}
	return err
}

// Release is the last thing the program does: the installer then replaces its file.
func (l *Lock) Release() {
	l.forget() // Acquire does it again if it fails
	l.free()
}

func (l *Lock) forget() error {
	return retry(func() error {
		if err := os.Remove(filepath.Join(l.dir, stateName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	})
}

// retry insists for a moment: Windows refuses to replace or remove a file while another program reads it.
func retry(do func() error) (err error) {
	for range 20 {
		if err = do(); err == nil {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	return err
}

func readState(dir string) (State, error) {
	var s State
	raw, err := os.ReadFile(filepath.Join(dir, stateName))
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, err
	}
	if !strings.HasPrefix(s.Address, "127.0.0.1:") {
		return s, fmt.Errorf("address %q is not on this PC", s.Address)
	}
	return s, nil
}

// Stop asks the program that runs to quit and returns once it is gone, or nil at once when there is none. When it is
// still there at the end of ctx, the fault is "instance.running": it is never killed.
func Stop(ctx context.Context, dir string) error {
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return nil // never started: leave no folder behind
	}
	asked := false
	for {
		lock, err := acquire(dir)
		if err == nil {
			lock.Release()
			return nil
		} else if fault.Of(err).Code != "instance.running" {
			return err
		}
		if !asked {
			var s State
			if s, err = readState(dir); err == nil {
				err = askToQuit(ctx, s) // the token may have just served: read again the next one
				asked = err == nil
			}
		}
		select {
		case <-ctx.Done():
			return fault.New("instance.running", errors.Join(ctx.Err(), err))
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// askToQuit does what a page does: a session, then the button.
func askToQuit(ctx context.Context, s State) error { return ask(ctx, s, 5*time.Second, "quit") }

// Launch asks the program that runs to launch the model of a trial, and gives the state that opens its page.
func Launch(ctx context.Context, dir string, trial int64) (State, error) {
	s, err := readState(dir)
	if err != nil {
		return s, err
	}
	failed := ask(ctx, s, 20*time.Minute, "launch?id="+strconv.FormatInt(trial, 10))
	if s, err = readState(dir); err != nil { // the token has just served: the next one is there
		return s, err
	}
	return s, failed
}

func ask(ctx context.Context, s State, limit time.Duration, route string) error {
	client := &http.Client{Timeout: limit, Transport: &http.Transport{DisableKeepAlives: true}} // no proxy
	body, err := json.Marshal(map[string]string{"token": s.Token})
	if err != nil {
		return err
	}
	post := func(path, body string, cookies []*http.Cookie) ([]*http.Cookie, error) {
		origin := "http://" + s.Address
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, origin+"/api/v1/"+path, strings.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", "application/json")
		for _, c := range cookies {
			req.AddCookie(c)
		}
		res, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		res.Body.Close()
		if res.StatusCode/100 != 2 {
			return nil, fmt.Errorf("%s: %s", path, res.Status)
		}
		return res.Cookies(), nil
	}
	cookies, err := post("session", string(body), nil)
	if err != nil {
		return err
	}
	_, err = post(route, "", cookies)
	return err
}

const (
	idleLimit = 10 * time.Minute
	idleEvery = 5 * time.Second
)

// WaitIdle returns true once busy has said no for 10 minutes in a row: no page, no trial, no launched model. It returns
// false when ctx ends. The minutes when the PC sleeps do not count: the page needs a moment to come back after them.
func WaitIdle(ctx context.Context, busy func() bool) bool {
	tick := time.NewTicker(idleEvery)
	defer tick.Stop()
	for idle := time.Duration(0); idle < idleLimit; {
		select {
		case <-ctx.Done():
			return false
		case <-tick.C:
		}
		if idle += idleEvery; busy() {
			idle = 0
		}
	}
	return true
}

func checkURL(url string) error {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		return errors.New("not a web address") // the system would run a file, or read an option
	}
	return nil
}
