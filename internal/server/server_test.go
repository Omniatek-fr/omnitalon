package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/server/servertest"
)

// site is a running server and what a page of it knows.
type site struct {
	*server.Server
	t      *testing.T
	core   *servertest.Core
	tokens chan string
	cookie string
	ended  chan error
	stop   context.CancelFunc
}

func start(t *testing.T, scene string, change ...func(*server.Server)) *site {
	t.Helper()
	s := &site{t: t, core: servertest.New(scene), tokens: make(chan string, 10), ended: make(chan error, 1)}
	srv, err := server.NewOnFreePort(s.core, func(_, token string) error { s.tokens <- token; return nil })
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range change {
		c(srv)
	}
	s.Server = srv
	ctx, stop := context.WithCancel(context.Background())
	s.stop = stop
	go func() { s.ended <- srv.Run(ctx) }()
	t.Cleanup(stop)
	return s
}

// signIn does what the page does with its address.
func (s *site) signIn() *site {
	s.t.Helper()
	res := s.do("POST", "/api/v1/session", `{"token":"`+<-s.tokens+`"}`)
	if res.StatusCode != 204 || len(res.Cookies()) != 1 {
		s.t.Fatalf("session: %d, cookies %v", res.StatusCode, res.Cookies())
	}
	s.cookie = res.Cookies()[0].String()
	return s
}

// do sends a request as the page would; headers alternates names and values, "" removes one.
func (s *site) do(method, path, body string, headers ...string) *http.Response {
	s.t.Helper()
	req, err := http.NewRequest(method, "http://"+s.Address()+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if method != "GET" && method != "HEAD" {
		req.Header.Set("Origin", "http://"+s.Address())
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.cookie != "" {
		req.Header.Set("Cookie", strings.SplitN(s.cookie, ";", 2)[0])
	}
	for i := 0; i < len(headers); i += 2 {
		if headers[i] == "Host" {
			req.Host = headers[i+1]
		} else if req.Header.Del(headers[i]); headers[i+1] != "" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { res.Body.Close() })
	return res
}

func read[T any](t *testing.T, res *http.Response) T {
	t.Helper()
	var value T
	if err := json.NewDecoder(res.Body).Decode(&value); err != nil {
		t.Fatalf("answer %d: %v", res.StatusCode, err)
	}
	return value
}

func TestGuardRefuses(t *testing.T) {
	s := start(t, servertest.Done).signIn()
	port := s.Address()[strings.LastIndex(s.Address(), ":"):]
	const run, begin = "/api/v1/run", "/api/v1/run/start"
	for _, c := range []struct {
		name, method, path string
		headers            []string
		status             int
		code               string
	}{
		{"name of another site pointing here", "GET", run, []string{"Host", "evil.example" + port}, 421, "request.refused"},
		{"same on the interface", "GET", "/", []string{"Host", "evil.example" + port}, 421, "request.refused"},
		{"our name on another port", "GET", run, []string{"Host", "127.0.0.1:80"}, 421, "request.refused"},
		{"name without a port", "GET", run, []string{"Host", "localhost"}, 421, "request.refused"},
		{"read from another site", "GET", run, []string{"Origin", "http://evil.example"}, 403, "request.refused"},
		{"write from another site", "POST", begin, []string{"Origin", "http://evil.example"}, 403, "request.refused"},
		{"write from another program of this PC", "POST", begin, []string{"Origin", "http://127.0.0.1:21110"}, 403, "request.refused"},
		{"write from the other name of this PC", "POST", begin, []string{"Origin", "http://localhost" + port}, 403, "request.refused"},
		{"write from a sandboxed page or a file", "POST", begin, []string{"Origin", "null"}, 403, "request.refused"},
		{"write without an origin", "POST", begin, []string{"Origin", ""}, 403, "request.refused"},
		{"preflight of another site", "OPTIONS", begin, []string{"Origin", "http://evil.example"}, 403, "request.refused"},
		{"image or script of another site", "GET", run, []string{"Sec-Fetch-Site", "cross-site"}, 403, "request.refused"},
		{"page of another port of this PC", "GET", run, []string{"Sec-Fetch-Site", "same-site"}, 403, "request.refused"},
		{"write announced from another site", "POST", begin, []string{"Sec-Fetch-Site", "cross-site"}, 403, "request.refused"},
		{"read without the cookie", "GET", run, []string{"Cookie", ""}, 401, "session.needed"},
		{"events without the cookie", "GET", "/api/v1/events", []string{"Cookie", ""}, 401, "session.needed"},
		{"write without the cookie", "POST", begin, []string{"Cookie", ""}, 401, "session.needed"},
		{"quit without the cookie", "POST", "/api/v1/quit", []string{"Cookie", ""}, 401, "session.needed"},
		{"unknown route without the cookie", "GET", "/api/v1/nothing", []string{"Cookie", ""}, 401, "session.needed"},
		{"cookie of another program", "GET", run, []string{"Cookie", "omnitalon_" + port[1:] + "=x"}, 401, "session.needed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := s.do(c.method, c.path, "", c.headers...)
			if got := read[fault.Fault](t, res).Code; res.StatusCode != c.status || got != c.code {
				t.Errorf("%d %s, want %d %s", res.StatusCode, got, c.status, c.code)
			}
			for name := range res.Header {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("header %s", name)
				}
			}
		})
	}
	if state := read[api.Run](t, s.do("GET", run, "")).State; state != "done" {
		t.Errorf("a refused request changed the trial: %s", state)
	}
	if res := s.do("GET", run, "", "Host", "localhost"+port, "Sec-Fetch-Site", "same-origin"); res.StatusCode != 200 {
		t.Errorf("localhost: %d", res.StatusCode)
	}
	if res := s.do("PUT", "/api/v1/need", `{}`, "Host", "localhost"+port, "Origin", "http://localhost"+port); res.StatusCode != 200 {
		t.Errorf("write on localhost: %d", res.StatusCode)
	}
}

func TestSession(t *testing.T) {
	s := start(t, servertest.Fresh)
	first := <-s.tokens
	open := func(token string, headers ...string) *http.Response {
		return s.do("POST", "/api/v1/session", `{"token":"`+token+`"}`, headers...)
	}
	for _, token := range []string{"", "wrong", first[1:]} {
		if res := open(token); res.StatusCode != 401 || len(res.Cookies()) > 0 {
			t.Errorf("token %q: %d, cookies %v", token, res.StatusCode, res.Cookies())
		}
	}
	if res := open(first, "Origin", "http://evil.example"); res.StatusCode != 403 {
		t.Errorf("token sent by another site: %d", res.StatusCode)
	}
	res := open(first)
	if res.StatusCode != 204 || len(res.Cookies()) != 1 {
		t.Fatalf("%d, cookies %v", res.StatusCode, res.Cookies())
	}
	cookie := res.Cookies()[0]
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" || !strings.Contains(s.Address(), strings.TrimPrefix(cookie.Name, "omnitalon_")) {
		t.Errorf("cookie: %+v", cookie)
	}
	if res := open(first); res.StatusCode != 401 {
		t.Errorf("token used twice: %d", res.StatusCode)
	}
	// Two double clicks open two tabs with the same token.
	if res := open(first, "Cookie", cookie.Name+"="+cookie.Value); res.StatusCode != 204 {
		t.Errorf("second tab of the same browser: %d", res.StatusCode)
	}
	if res := open(<-s.tokens); res.StatusCode != 204 {
		t.Errorf("next token: %d", res.StatusCode)
	}
}

// The disk is full when a page opens: the token in the file of the running program must keep opening pages and stopping it.
func TestTokenNotPublished(t *testing.T) {
	var published string // what a second start reads
	full := false
	srv, err := server.NewOnFreePort(servertest.New(servertest.Fresh), func(_, token string) error {
		if full {
			return errors.New("no space left")
		}
		published = token
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetLog(t.Logf)
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- srv.Run(ctx) }()
	t.Cleanup(func() { stop(); <-ended })
	s := &site{Server: srv, t: t}
	first := published
	for _, full = range []bool{true, false} {
		if res := s.do("POST", "/api/v1/session", `{"token":"`+published+`"}`); res.StatusCode != 204 {
			t.Errorf("disk full %v: %d", full, res.StatusCode)
		}
	}
	if published == first {
		t.Error("no new token once there is room again")
	}
	if res := s.do("POST", "/api/v1/session", `{"token":"`+first+`"}`); res.StatusCode != 401 {
		t.Errorf("token used once its successor is written: %d", res.StatusCode)
	}
}

func TestLogHasNoPath(t *testing.T) {
	var logged strings.Builder
	s := start(t, servertest.Done, func(s *server.Server) {
		s.SetLog(func(format string, args ...any) { fmt.Fprintf(&logged, format+"\n", args...) })
	}).signIn()
	body, _ := json.Marshal(map[string]string{"path": filepath.Join(t.TempDir(), "secret.gguf")})
	if res := s.do("POST", "/api/v1/plan/models", string(body)); res.StatusCode != 400 {
		t.Fatal(res.StatusCode)
	}
	if text := logged.String(); !strings.Contains(text, "path.wrong") || strings.Contains(text, "secret") {
		t.Errorf("log: %q", text)
	}
}

func TestInputs(t *testing.T) {
	s := start(t, servertest.Done).signIn()
	dir := t.TempDir()
	model, other := filepath.Join(dir, "mon modèle.gguf"), filepath.Join(dir, "photo.gguf")
	for path, content := range map[string]string{model: "GGUF....", other: "\x89PNG...."} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := func(p string) string {
		text, _ := json.Marshal(map[string]string{"path": p})
		return string(text)
	}
	folder := func(p string) string {
		text, _ := json.Marshal(api.Settings{Folder: p})
		return string(text)
	}
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"model of the user", "POST", "plan/models", path(model), 200, ""},
		{"path between quotes", "POST", "plan/models", path(` "` + model + `" `), 200, ""},
		{"not a model", "POST", "plan/models", path(other), 400, "path.wrong"},
		{"folder", "POST", "plan/models", path(dir), 400, "path.wrong"},
		{"missing file", "POST", "plan/models", path(filepath.Join(dir, "x.gguf")), 400, "path.wrong"},
		{"relative path", "POST", "plan/models", path("../x.gguf"), 400, "path.wrong"},
		{"models folder", "PUT", "settings", folder(dir), 200, ""},
		{"models folder is a file", "PUT", "settings", folder(model), 400, "path.wrong"},
		{"relative models folder", "PUT", "settings", folder("models"), 400, "path.wrong"},
		{"unknown choice", "POST", "pick", `{"what":"printer"}`, 400, "request.wrong"},
		{"unknown need", "PUT", "need", `{"need":"poetry"}`, 400, "request.wrong"},
		{"unknown field", "PUT", "need", `{"formule":"full"}`, 400, "request.wrong"},
		{"not JSON", "PUT", "need", `need=chat`, 400, "request.wrong"},
		{"body too big", "PUT", "need", `{"need":"` + strings.Repeat("x", 100<<10) + `"}`, 400, "request.wrong"},
		{"wrong trial number", "GET", "answer?id=-1", "", 400, "request.wrong"},
		{"no such trial", "GET", "answer?id=99", "", 404, "trial.missing"},
		{"unknown shell", "GET", "command?shell=perl", "", 400, "request.wrong"},
		{"refused by the program", "POST", "run/start", "", 409, "need.missing"},
		{"wrong method", "GET", "run/start", "", 404, "request.wrong"},
		{"unknown route", "GET", "nothing", "", 404, "request.wrong"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.code == "need.missing" {
				s.do("PUT", "/api/v1/need", `{}`)
			}
			res := s.do(c.method, "/api/v1/"+c.path, c.body)
			if got := read[fault.Fault](t, res); res.StatusCode != c.status || got.Code != c.code {
				t.Errorf("%d %+v, want %d %s", res.StatusCode, got, c.status, c.code)
			}
		})
	}
	if res := s.do("PUT", "/api/v1/need", `{}`, "Content-Type", "text/plain"); res.StatusCode != 400 {
		t.Errorf("a type that any site may send: %d", res.StatusCode)
	}
}

// Every route of docs/architecture.md answers with a list where the page expects a list.
func TestRoutes(t *testing.T) {
	s := start(t, servertest.Done).signIn()
	for _, route := range []string{
		"GET pc", "POST pc/read", "GET need", "GET plan", "DELETE plan/models?id=qwen3.5-4b/q4_k_m", "POST plan/models/restore?id=qwen3.5-4b/q4_k_m",
		"GET run", "POST run/start", "POST run/stop", "POST run/resume", "POST run/abandon", "GET answer", "GET answer?id=1", "GET details?id=1",
		"GET trials", "POST launch?id=1", "GET launch", "POST launch/stop", "GET command?id=1&shell=cmd", "POST shortcut?id=1",
		"GET export?id=1&to=ollama", "GET share?id=1&kind=card&lang=fr", "GET report", "POST report", "GET settings", "GET folder", "GET pick",
	} {
		method, path, _ := strings.Cut(route, " ")
		res := s.do(method, "/api/v1/"+path, "")
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != 200 || !json.Valid(body) || strings.Contains(string(body), ":null") {
			t.Errorf("%s: %d %s", route, res.StatusCode, body)
		}
		if res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("Content-Type") != "application/json" {
			t.Errorf("%s: headers %v", route, res.Header)
		}
	}
	ids := `{"ids":["qwen3.5-4b/q4_k_m","user/mistral-7b-instruct-q4"]`
	for _, body := range []string{ids + `}`, ids + `,"confirm":true}`} {
		if list := read[[]api.Present](t, s.do("POST", "/api/v1/cleanup", body)); len(list) != 1 || !list[0].Ours {
			t.Errorf("cleanup %s: %+v", body, list)
		}
	}
}

// listen reads the events until want returns true.
func listen(t *testing.T, res *http.Response, want func(name, data string) bool) {
	t.Helper()
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("events: %d %v", res.StatusCode, res.Header)
	}
	timeout := time.AfterFunc(10*time.Second, func() { res.Body.Close() })
	defer timeout.Stop()
	name := ""
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		if text, ok := strings.CutPrefix(lines.Text(), "event: "); ok {
			name = text
		} else if data, ok := strings.CutPrefix(lines.Text(), "data: "); ok && want(name, data) {
			return
		} else if lines.Text() == ":" && want("beat", "") {
			return
		}
	}
	t.Fatalf("the events ended: %v", lines.Err())
}

func TestEvents(t *testing.T) {
	const short = 200 * time.Millisecond // the stream outlives the time allowed to receive a request and to write once
	s := start(t, servertest.Done, func(s *server.Server) { s.SetTimeouts(short, short, short) }).signIn()
	s.core.Step = 10 * time.Millisecond
	res := s.do("GET", "/api/v1/events", "")
	listen(t, res, func(name, data string) bool {
		if name != "run" || !strings.Contains(data, `"state":"done"`) {
			t.Fatalf("first event: %s %s, want the whole state", name, data)
		}
		return true
	})
	beats := 0
	listen(t, res, func(name, _ string) bool {
		if name == "beat" {
			beats++
		}
		return beats == 3
	})
	if !s.Open() {
		t.Error("a page is open")
	}
	s.do("POST", "/api/v1/run/start", "")
	seen := map[string]bool{}
	listen(t, res, func(name, data string) bool {
		seen[name] = true
		return name == "run" && strings.Contains(data, `"state":"done"`)
	})
	if !seen["live"] {
		t.Error("no live state during the trial")
	}
	s.core.SendNotice(*fault.New("trial.slept", nil, "s", 42))
	listen(t, res, func(name, data string) bool {
		return name == "notice" && data == `{"code":"trial.slept","params":{"s":42}}`
	})

	for range server.MaxStreams - 1 {
		listen(t, s.do("GET", "/api/v1/events", ""), func(name, _ string) bool { return name == "run" })
	}
	if res := s.do("GET", "/api/v1/events", ""); res.StatusCode != 204 {
		t.Errorf("one stream too many: %d, a browser would have no connection left", res.StatusCode)
	}
}

// The user looks for a folder for longer than any time allowed to a request.
func TestPick(t *testing.T) {
	const short = 100 * time.Millisecond
	s := start(t, servertest.Done, func(s *server.Server) { s.SetTimeouts(short, short, short) }).signIn()
	s.core.Picks = make(chan string)
	dir := t.TempDir()
	photo := filepath.Join(dir, "photo.gguf")
	if err := os.WriteFile(photo, []byte("PNG"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ what, chosen, path, code string }{
		{"folder", dir + string(filepath.Separator), dir, ""}, {"folder", "", "", ""}, {"model", photo, "", "path.wrong"},
	} {
		res := s.do("POST", "/api/v1/pick", `{"what":"`+c.what+`","start":"","title":"Folder"}`)
		time.Sleep(5 * short)
		select {
		case s.core.Picks <- c.chosen:
		case <-time.After(5 * time.Second):
			t.Fatal("the window closed before the user chose")
		}
		got := read[api.Picked](t, res)
		if got.Path != c.path || (got.Fault == nil) != (c.code == "") || got.Fault != nil && got.Fault.Code != c.code {
			t.Errorf("%s %s: %+v", c.what, c.chosen, got)
		}
	}

	closed := make(chan string)
	go func() { // what reads the next choice is the window of the page that stays
		closed <- read[api.Picked](t, s.do("POST", "/api/v1/pick", `{"what":"folder","start":"","title":""}`)).Path
	}()
	gone := s.do("POST", "/api/v1/pick", `{"what":"folder","start":"","title":""}`)
	gone.Body.Close()
	time.Sleep(5 * short)
	s.core.Picks <- dir
	if got := <-closed; got != dir {
		t.Errorf("the window of a page that left is still open, and took %q", got)
	}
	s.do("POST", "/api/v1/pick", `{"what":"folder","start":"","title":""}`)
	s.stop()
	select {
	case <-s.ended:
	case <-time.After(1500 * time.Millisecond): // before the server gives up waiting
		t.Error("the window keeps the program open")
	}
}

// A page that stops reading (a sleeping tab) is dropped, and the trial never waits for it.
func TestSlowPage(t *testing.T) {
	s := start(t, servertest.Done, func(s *server.Server) { s.SetTimeouts(time.Second, 300*time.Millisecond, 100*time.Millisecond) }).signIn()
	conn, err := net.Dial("tcp", s.Address())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.(*net.TCPConn).SetReadBuffer(4096)
	io.WriteString(conn, "GET /api/v1/events HTTP/1.1\r\nHost: "+s.Address()+"\r\nCookie: "+strings.SplitN(s.cookie, ";", 2)[0]+"\r\n\r\n")
	for s.Streams() == 0 {
		time.Sleep(time.Millisecond)
	}
	big := api.Run{State: "running", Setting: []string{strings.Repeat("x", 1<<20)}}
	limit := time.Now().Add(10 * time.Second)
	for s.Streams() > 0 {
		before := time.Now()
		s.core.SendRun(big)
		if took := time.Since(before); took > 100*time.Millisecond {
			t.Fatalf("the trial waited %v for a page", took)
		}
		if time.Now().After(limit) {
			t.Fatal("the page that does not read is still there")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestQuit(t *testing.T) {
	s := start(t, servertest.Done).signIn()
	events := s.do("GET", "/api/v1/events", "")
	listen(t, events, func(name, _ string) bool { return name == "run" })
	if res := s.do("POST", "/api/v1/quit", ""); res.StatusCode != 204 {
		t.Fatalf("quit: %d", res.StatusCode)
	}
	if _, err := io.ReadAll(events.Body); err != nil {
		t.Errorf("the stream did not end cleanly: %v", err)
	}
	select {
	case err := <-s.ended:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still running")
	}
	if conn, err := net.Dial("tcp", s.Address()); err == nil {
		conn.Close()
		t.Error("the port is still taken")
	}
}

func TestInterface(t *testing.T) {
	s := start(t, servertest.Fresh, func(s *server.Server) {
		s.SetUI(fstest.MapFS{"index.html": {Data: []byte("<title>page")}, "assets/app-1a2b.js": {Data: []byte("run()")}})
	})
	for _, c := range []struct {
		path, kind, cache, body string
		status                  int
	}{
		{"/", "text/html; charset=utf-8", "no-cache", "<title>page", 200},
		{"/step/3", "text/html; charset=utf-8", "no-cache", "<title>page", 200},
		{"/assets/app-1a2b.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", "run()", 200},
		{"/assets/app-old.js", "text/plain; charset=utf-8", "", "404 page not found\n", 404},
		{"/../../server.go", "text/html; charset=utf-8", "no-cache", "<title>page", 200},
	} {
		res := s.do("GET", c.path, "")
		body, _ := io.ReadAll(res.Body)
		h := res.Header
		if res.StatusCode != c.status || h.Get("Content-Type") != c.kind || c.cache != "" && h.Get("Cache-Control") != c.cache || string(body) != c.body {
			t.Errorf("%s: %d %q %q %q", c.path, res.StatusCode, h.Get("Content-Type"), h.Get("Cache-Control"), body)
		}
		if !strings.HasPrefix(h.Get("Content-Security-Policy"), "default-src 'self';") || h.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: headers %v", c.path, h)
		}
	}
	if res := s.do("POST", "/", ""); res.StatusCode != 405 {
		t.Errorf("POST /: %d", res.StatusCode)
	}
}

// The page is announced in its language from the first byte: a browser does not offer to translate it.
func TestLanguageOfThePage(t *testing.T) {
	page, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, servertest.Fresh, func(s *server.Server) { s.SetUI(fstest.MapFS{"index.html": {Data: page}}) }).signIn()
	for _, c := range []struct{ setting, browser, want string }{
		{"", "fr-FR,fr;q=0.9,en;q=0.8", "fr"},
		{"", "de-DE,fr-CA;q=0.9,en;q=0.8", "fr"},
		{"", "en-US,en;q=0.9", "en"},
		{"", "de", "en"},
		{"", "", "en"},
		{"en", "fr-FR", "en"},
		{"fr", "en-US", "fr"},
	} {
		settings, err := s.core.Settings(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		settings.Lang = c.setting
		if _, err := s.core.SetSettings(t.Context(), settings); err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(s.do("GET", "/", "", "Accept-Language", c.browser).Body)
		if !strings.Contains(string(body), `<html lang="`+c.want+`" translate="no">`) || !strings.Contains(string(body), `<meta name="google" content="notranslate"`) {
			t.Errorf("setting %q, browser %q: %.200s", c.setting, c.browser, body)
		}
	}
}
