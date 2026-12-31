package app

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/report"
	"github.com/Omniatek-fr/omnitalon/internal/share"
	"github.com/Omniatek-fr/omnitalon/internal/store"
)

// source says what the diagnostic file is made of. The folders of the models are masked whole.
func (a *App) source() report.Source {
	s := report.Source{Dir: a.dir, Version: a.version, Engine: EngineName, Store: a.store, Models: defaultFolder(a.dir)}
	if a.store != nil {
		s.Models = a.settings().Folder
		s.Mask = share.Here(append(a.changes().Added, s.Models)...) // a model in several parts: the others are masked as any path
	} else {
		s.Mask = share.Here(s.Models)
	}
	s.Mask.Data = a.dir
	return s
}

// Report gives the diagnostic file of a data folder, whether a program runs there or not. It reads a copy of the database.
func Report(ctx context.Context, dir, version string) string {
	a := &App{dir: dir, version: version}
	temp, err := os.MkdirTemp("", "omnitalon-report-")
	if err == nil {
		defer os.RemoveAll(temp)
		if a.store, err = opened(DatabasePath(dir), temp); err == nil {
			defer a.store.Close()
		}
	}
	s := a.source()
	if s.StoreErr = err; errors.Is(err, fs.ErrNotExist) {
		s.StoreErr = errors.New("there is none: no trial was ever prepared here")
	}
	if a.store != nil {
		open, _ := a.store.OpenTrial()
		w, _ := a.store.Trial(open)
		s.Testing = open != 0 && w.State == store.Running
	}
	return report.Build(ctx, s)
}

// opened does not wait for a disk that does not answer.
func opened(path, folder string) (*store.Store, error) {
	type result struct {
		s   *store.Store
		err error
	}
	done := make(chan result, 1)
	go func() { s, err := store.OpenCopy(path, folder); done <- result{s, err} }()
	select {
	case r := <-done:
		return r.s, r.err
	case <-time.After(15 * time.Second):
		return nil, errors.New("no answer after 15 s")
	}
}

// Report gives the diagnostic file of the program that runs, and keeps it: what the user has read is what SaveReport writes.
func (a *App) Report(ctx context.Context) (string, error) {
	s := a.source()
	s.Testing = a.testing()
	s.Now = a.now(a.launcher.State())
	return a.build(ctx, s)
}

func (a *App) build(ctx context.Context, s report.Source) (string, error) {
	text := report.Build(ctx, s)
	if err := ctx.Err(); err != nil { // the page left
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.reported = text
	return text, nil
}

// SaveReport writes on the PC the text of the last Report.
func (a *App) SaveReport(ctx context.Context) (string, error) {
	a.mu.Lock()
	text := a.reported
	a.mu.Unlock()
	if text == "" {
		var err error
		if text, err = a.Report(ctx); err != nil {
			return "", a.failed(err)
		}
	}
	path, err := report.Save(text)
	if err != nil {
		return "", a.failed(fault.New("path.wrong", withoutPath(err), "why", "unwritable"))
	}
	return path, nil
}

// now is what the pages show, for the report.
func (a *App) now(l api.Launched) string {
	a.mu.Lock()
	last := a.last
	a.mu.Unlock()
	text := "no fault since the start"
	if last != nil {
		text = "last fault: " + last.Line()
	}
	for name, v := range map[string]any{"trial": a.runner.Run(), "launched model": l} {
		b, _ := json.Marshal(v)
		text += "\n" + name + ": " + string(b)
	}
	return text
}
