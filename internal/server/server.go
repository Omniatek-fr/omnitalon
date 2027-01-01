// Package server serves the interface and its API to the browser of this PC, and to nobody else.
package server

import (
	"context"
	"crypto/rand"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// Ports of the interface. The browser ties its cookies and settings to the address: always trying the same ones first
// keeps them from one start to the next.
const (
	FirstPort = 21100
	LastPort  = 21109
)

const (
	prefix      = "/api/v1/"
	sessionPath = prefix + "session"
)

// jsonOptions: a nil list becomes [], which the page can read without a test, and a file name that is not valid text does
// not lose the whole answer.
var jsonOptions = json.JoinOptions(json.Deterministic(true), jsontext.AllowInvalidUTF8(true))

type Server struct {
	core     Core
	ui       fs.FS
	listener net.Listener
	address  string // "127.0.0.1:21100"
	port     string
	session  string // value of the cookie
	tokenMu  sync.Mutex
	token    string
	onToken  func(address, token string) error

	base     context.Context // ends with the program
	end      context.CancelFunc
	quit     chan struct{}
	quitOnce sync.Once

	streams  atomic.Int32
	lastSeen atomic.Int64 // nanoseconds since started
	started  time.Time

	logged atomic.Pointer[string] // the last fault written in the log: a page that asks again and again must not fill it

	readTimeout, writeTimeout, heartbeat time.Duration
	logf                                 func(format string, args ...any)
}

// New takes the port, or the first free one of the range when it is 0, and makes the first token. onToken receives it before New returns, then each new one, since a
// token serves once. It writes them where a second start of the program reads them (instance.Lock.Publish). When it fails, the
// token before stays valid.
func New(core Core, port int, onToken func(address, token string) error) (*Server, error) {
	var listener net.Listener
	var err error
	first, last := FirstPort, LastPort
	if port != 0 {
		first, last = port, port
	}
	for port := first; port <= last; port++ {
		if listener, err = net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port))); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("no free port from %d to %d: %w", first, last, err)
	}
	s := newServer(core, listener, onToken)
	if err := onToken(s.address, s.token); err != nil {
		listener.Close()
		return nil, err
	}
	return s, nil
}

func newServer(core Core, listener net.Listener, onToken func(address, token string) error) *Server {
	ui, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err) // the name is written above
	}
	s := &Server{core: core, ui: ui, listener: listener, address: listener.Addr().String(), session: rand.Text(), token: rand.Text(),
		onToken: onToken, quit: make(chan struct{}), started: time.Now(),
		readTimeout: 10 * time.Second, writeTimeout: 10 * time.Second, heartbeat: 15 * time.Second, logf: log.Printf}
	_, s.port, _ = net.SplitHostPort(s.address)
	s.base, s.end = context.WithCancel(context.Background())
	s.seen()
	return s
}

// Address is where the server listens: "127.0.0.1:21100".
func (s *Server) Address() string { return s.address }

// Open tells whether a page is open: a live stream, or a request in the last minute.
func (s *Server) Open() bool {
	return s.streams.Load() > 0 || time.Since(s.started)-time.Duration(s.lastSeen.Load()) < time.Minute
}

func (s *Server) seen() { s.lastSeen.Store(int64(time.Since(s.started))) }

// Run serves until ctx ends or the page asks to quit. On return the pages are disconnected and the port is free; what Core
// runs is still running, for the caller to stop.
func (s *Server) Run(ctx context.Context) error {
	defer s.end()
	web := &http.Server{Handler: s.handler(), ReadHeaderTimeout: s.readTimeout, ReadTimeout: s.readTimeout,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10,
		BaseContext: func(net.Listener) context.Context { return s.base }}
	ended := make(chan error, 1)
	go func() { ended <- web.Serve(s.listener) }()
	select {
	case err := <-ended:
		return err
	case <-ctx.Done():
	case <-s.quit:
	}
	s.end() // ends the streams and the requests in progress
	last, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := web.Shutdown(last); err != nil {
		return web.Close() // a connection does not end: leaving matters more
	}
	return nil
}

func (s *Server) handler() http.Handler {
	routes := s.routes()
	return s.guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			s.serveUI(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		routes.ServeHTTP(w, r)
	}))
}

func (s *Server) logRequest(r *http.Request, err error) {
	text := err.Error()
	if f, ok := errors.AsType[*fault.Fault](err); ok {
		text = f.Line()
	}
	text = fmt.Sprintf("%s %.200s: %s", r.Method, r.URL.Path, text) // never the parameters: they come from the user
	if last := s.logged.Swap(&text); last == nil || *last != text {
		s.logf("%s", text)
	}
}

type textAnswer struct {
	Text string `json:"text"`
}

type shareAnswer struct {
	Text string `json:"text"`
	URL  string `json:"url"`
}

type pathBody struct {
	Path string `json:"path"`
}

func (s *Server) routes() http.Handler {
	mux := http.NewServeMux()
	core := s.core
	// route calls Core and sends what it returns.
	route := func(method, path string, call func(ctx context.Context, r *http.Request) (any, error)) {
		mux.HandleFunc(method+" "+prefix+path, func(w http.ResponseWriter, r *http.Request) {
			ctx := r.Context()
			if method != http.MethodGet {
				ctx = s.base // a page that closes does not leave a write half done
			}
			value, err := call(ctx, r)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			s.write(w, http.StatusOK, value)
		})
	}
	// onTrial is a route about one trial.
	onTrial := func(method, path string, call func(ctx context.Context, r *http.Request, id int64) (any, error)) {
		route(method, path, func(ctx context.Context, r *http.Request) (any, error) {
			id, err := trialID(r)
			if err != nil {
				return nil, err
			}
			return call(ctx, r, id)
		})
	}

	mux.HandleFunc("POST "+sessionPath, s.openSession)
	mux.HandleFunc("GET "+prefix+"events", s.events)
	mux.HandleFunc("POST "+prefix+"quit", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		http.NewResponseController(w).Flush() // before the connections are closed
		s.quitOnce.Do(func() { close(s.quit) })
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		s.writeFault(w, http.StatusNotFound, fault.New("request.wrong", nil, "what", "route"))
	})

	route("GET", "pc", func(ctx context.Context, r *http.Request) (any, error) { return core.PC(ctx, false) })
	route("POST", "pc/read", func(ctx context.Context, r *http.Request) (any, error) { return core.PC(ctx, true) })

	route("GET", "need", func(ctx context.Context, r *http.Request) (any, error) { return core.Need(ctx) })
	route("PUT", "need", func(ctx context.Context, r *http.Request) (any, error) {
		need, err := decode[api.Need](r)
		if err == nil {
			err = checkNeed(need)
		}
		if err != nil {
			return nil, err
		}
		return core.SetNeed(ctx, need)
	})

	route("GET", "need/keep", func(ctx context.Context, r *http.Request) (any, error) {
		need := api.Need{Need: r.URL.Query().Get("need"), Length: r.URL.Query().Get("length")}
		if err := checkNeed(need); err != nil {
			return nil, err
		}
		return core.Keep(ctx, need)
	})

	route("GET", "plan", func(ctx context.Context, r *http.Request) (any, error) { return core.Plan(ctx) })
	route("POST", "plan/models", func(ctx context.Context, r *http.Request) (any, error) {
		body, err := decode[pathBody](r)
		if err != nil {
			return nil, err
		}
		path, err := modelFile(body.Path)
		if err != nil {
			return nil, err
		}
		return core.AddModel(ctx, path)
	})
	route("DELETE", "plan/models", func(ctx context.Context, r *http.Request) (any, error) {
		id, err := modelID(r)
		if err != nil {
			return nil, err
		}
		return core.RemoveModel(ctx, id)
	})
	route("POST", "plan/models/restore", func(ctx context.Context, r *http.Request) (any, error) {
		id, err := modelID(r)
		if err != nil {
			return nil, err
		}
		return core.RestoreModel(ctx, id)
	})

	for path, call := range map[string]func(context.Context) (api.Run, error){
		"run/start": core.StartRun, "run/stop": core.StopRun, "run/resume": core.ResumeRun, "run/abandon": core.AbandonRun,
	} {
		route("POST", path, func(ctx context.Context, r *http.Request) (any, error) { return call(ctx) })
	}
	route("GET", "run", func(ctx context.Context, r *http.Request) (any, error) { return core.Run(ctx) })

	onTrial("GET", "answer", func(ctx context.Context, r *http.Request, id int64) (any, error) { return core.Answer(ctx, id) })
	onTrial("GET", "details", func(ctx context.Context, r *http.Request, id int64) (any, error) { return core.Details(ctx, id) })
	route("GET", "trials", func(ctx context.Context, r *http.Request) (any, error) { return core.Trials(ctx) })

	onTrial("POST", "launch", func(ctx context.Context, r *http.Request, id int64) (any, error) { return core.Launch(ctx, id) })
	route("POST", "launch/stop", func(ctx context.Context, r *http.Request) (any, error) { return core.StopLaunch(ctx) })
	route("GET", "launch", func(ctx context.Context, r *http.Request) (any, error) { return core.Launched(ctx) })

	onTrial("GET", "command", func(ctx context.Context, r *http.Request, id int64) (any, error) {
		shell, err := word(r, "shell", "powershell", "cmd", "bash")
		if err != nil {
			return nil, err
		}
		text, err := core.Command(ctx, id, shell)
		return textAnswer{Text: text}, err
	})
	onTrial("POST", "shortcut", func(ctx context.Context, r *http.Request, id int64) (any, error) {
		path, err := core.Shortcut(ctx, id)
		return pathBody{Path: path}, err
	})
	onTrial("GET", "export", func(ctx context.Context, r *http.Request, id int64) (any, error) {
		to, err := word(r, "to", "ollama", "lmstudio")
		if err != nil {
			return nil, err
		}
		return core.Export(ctx, id, to)
	})
	route("POST", "cleanup", func(ctx context.Context, r *http.Request) (any, error) {
		body, err := decode[struct {
			IDs     []string `json:"ids"`
			Confirm bool     `json:"confirm"`
		}](r)
		if err != nil {
			return nil, err
		}
		return core.Cleanup(ctx, body.IDs, body.Confirm)
	})
	onTrial("GET", "share", func(ctx context.Context, r *http.Request, id int64) (any, error) {
		kind, err := word(r, "kind", "card", "problem")
		if err != nil {
			return nil, err
		}
		lang, err := word(r, "lang", "fr", "en")
		if err != nil {
			return nil, err
		}
		text, url, err := core.Share(ctx, id, kind, lang)
		return shareAnswer{Text: text, URL: url}, err
	})

	route("GET", "report", func(ctx context.Context, r *http.Request) (any, error) {
		text, err := core.Report(ctx)
		return textAnswer{Text: text}, err
	})
	route("POST", "report", func(ctx context.Context, r *http.Request) (any, error) {
		path, err := core.SaveReport(ctx)
		return pathBody{Path: path}, err
	})

	route("GET", "folder", func(ctx context.Context, r *http.Request) (any, error) {
		asked := api.Settings{Folder: r.URL.Query().Get("path")}
		err := checkSettings(&asked)
		var folder api.Folder
		if err == nil {
			folder, err = core.Folder(ctx, asked.Folder)
		}
		if f, ok := errors.AsType[*fault.Fault](err); ok { // the user is typing: nothing failed
			return api.Folder{Path: asked.Folder, FreeMiB: -1, Fault: f}, nil
		}
		return folder, err
	})
	route("GET", "pick", func(ctx context.Context, r *http.Request) (any, error) {
		return struct {
			Can bool `json:"can"`
		}{core.CanPick()}, nil
	})
	mux.HandleFunc("POST "+prefix+"pick", s.pick)

	route("GET", "settings", func(ctx context.Context, r *http.Request) (any, error) { return core.Settings(ctx) })
	route("PUT", "settings", func(ctx context.Context, r *http.Request) (any, error) {
		settings, err := decode[api.Settings](r)
		if err == nil {
			err = checkSettings(&settings)
		}
		if err != nil {
			return nil, err
		}
		return core.SetSettings(ctx, settings)
	})
	return mux
}
