package server

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
)

// maxBody is far above the biggest thing the page sends.
const maxBody = 64 << 10

func wrong(what string, cause error) error { return fault.New("request.wrong", cause, "what", what) }

// decode reads the JSON body of a write.
func decode[T any](r *http.Request) (T, error) {
	var value T
	if kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); kind != "application/json" {
		return value, wrong("type", nil)
	}
	if err := json.UnmarshalRead(r.Body, &value, json.RejectUnknownMembers(true)); err != nil {
		return value, wrong("body", err)
	}
	return value, nil
}

// trialID reads the number of a trial. Without one: 0, the last trial that is done.
func trialID(r *http.Request) (int64, error) {
	text := r.URL.Query().Get("id")
	if text == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(text, 10, 64)
	if err != nil || id < 1 {
		return 0, wrong("id", nil)
	}
	return id, nil
}

// word reads a parameter that has a few possible values.
func word(r *http.Request, name string, known ...string) (string, error) {
	value := r.URL.Query().Get(name)
	if !slices.Contains(known, value) {
		return "", wrong(name, nil)
	}
	return value, nil
}

func modelID(r *http.Request) (string, error) {
	id := r.URL.Query().Get("id")
	if id == "" || len(id) > 500 {
		return "", wrong("id", nil)
	}
	return id, nil
}

// checkNeed accepts missing answers: the page saves each one as the user gives it.
func checkNeed(n api.Need) error {
	for _, answer := range []struct {
		name, value string
		known       []string
	}{
		{"need", n.Need, []string{"chat", "documents", "code", "tools", "reason"}},
		{"length", n.Length, []string{"messages", "pages", "huge"}},
		{"priority", n.Priority, []string{"fast", "balanced", "quality"}},
		{"formula", n.Formula, []string{"express", "full", "night"}},
		{"test_lang", n.TestLang, []string{"fr", "en"}},
	} {
		if answer.value != "" && !slices.Contains(answer.known, answer.value) {
			return wrong(answer.name, nil)
		}
	}
	if n.KeepMiB < 0 {
		return wrong("keep_mib", nil)
	}
	return nil
}

func checkSettings(s *api.Settings) error {
	if !slices.Contains([]string{"", "fr", "en"}, s.Lang) {
		return wrong("lang", nil)
	}
	if s.Folder == "" {
		return nil
	}
	folder, err := localPath(s.Folder)
	if err != nil {
		return err
	}
	if info, err := os.Stat(folder); err == nil && !info.IsDir() { // one that does not exist is for Core to create
		return fault.New("path.wrong", nil, "why", "file")
	}
	s.Folder = folder
	return nil
}

// localPath cleans a path typed or pasted by the user. It must be complete: the folder where the program runs means nothing
// to the user. A network path is refused, since only naming it makes Windows send the user's credentials to that PC.
func localPath(text string) (string, error) {
	text = strings.TrimSpace(text)
	if n := len(text); n >= 2 && text[0] == '"' && text[n-1] == '"' { // "Copy as path" in Windows adds them
		text = text[1 : n-1]
	}
	if strings.ContainsAny(text, "\x00\r\n") || !filepath.IsAbs(text) {
		return "", fault.New("path.wrong", nil, "why", "absolute")
	}
	text = filepath.Clean(text)
	if strings.HasPrefix(filepath.VolumeName(text), `\\`) {
		return "", fault.New("path.wrong", nil, "why", "network")
	}
	return text, nil
}

// modelFile checks that the path is a GGUF model that can be read. Core reads the rest of its header.
func modelFile(text string) (string, error) {
	path, err := localPath(text)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(path) // before opening: opening a pipe would wait forever
	if err != nil {
		why := "unreadable"
		if errors.Is(err, os.ErrNotExist) {
			why = "missing"
		}
		return "", fault.New("path.wrong", withoutPath(err), "why", why)
	}
	if !info.Mode().IsRegular() {
		return "", fault.New("path.wrong", nil, "why", "model")
	}
	file, err := os.Open(path)
	if err != nil {
		return "", fault.New("path.wrong", withoutPath(err), "why", "unreadable")
	}
	defer file.Close()
	magic := make([]byte, 4)
	if _, err := io.ReadFull(file, magic); err != nil || string(magic) != "GGUF" {
		return "", fault.New("path.wrong", withoutPath(err), "why", "model")
	}
	return path, nil
}

// checkAsk reads what the page wants chosen. A start that is not a path of this PC is left out: the window opens elsewhere.
func checkAsk(a *api.Ask) error {
	if a.What != "folder" && a.What != "model" {
		return wrong("what", nil)
	}
	if len(a.Title) > 200 || strings.ContainsFunc(a.Title, unicode.IsControl) {
		return wrong("title", nil)
	}
	a.Start, _ = localPath(a.Start)
	return nil
}

// withoutPath keeps the reason alone, for the log: the path holds the name of the user.
func withoutPath(err error) error {
	if e, ok := errors.AsType[*fs.PathError](err); ok {
		return e.Err
	}
	return err
}

// statuses of the codes; the others are 409: the request is right, the state of the program refuses it.
var statuses = map[string]int{
	"internal":      http.StatusInternalServerError,
	"trial.missing": http.StatusNotFound,
	"request.wrong": http.StatusBadRequest,
	"path.wrong":    http.StatusBadRequest,
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() != nil && errors.Is(err, context.Canceled) { // the page left, or the program ends: nothing went wrong
		s.writeFault(w, http.StatusServiceUnavailable, fault.New("internal", nil))
		return
	}
	f := fault.Of(err)
	status, ok := statuses[f.Code]
	if !ok {
		status = http.StatusConflict
	}
	s.logRequest(r, err)
	s.writeFault(w, status, f)
}

func (s *Server) writeFault(w http.ResponseWriter, status int, f *fault.Fault) { s.write(w, status, f) }

func (s *Server) write(w http.ResponseWriter, status int, value any) {
	text, err := json.Marshal(value, jsonOptions)
	if err != nil { // a number that JSON does not have: a mistake of the program
		s.logf("answer: %v", err)
		status, text = http.StatusInternalServerError, []byte(`{"code":"internal"}`)
	}
	http.NewResponseController(w).SetWriteDeadline(time.Now().Add(s.writeTimeout))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(text)
}
