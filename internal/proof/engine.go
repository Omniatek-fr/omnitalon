package proof

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
)

// checkEngine installs the pinned llama.cpp and the tiny model, starts the server, asks for a few words and stops it.
func checkEngine(ctx context.Context, o Options) Check {
	if !o.Online {
		return Check{Skipped: "mode hors ligne (--offline) : le moteur se télécharge"}
	}
	if why := engineUnsupported(); why != "" {
		return Check{Skipped: why}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	dir := filepath.Join(o.WorkDir, "engine")
	var steps []string
	step := func(format string, args ...any) { steps = append(steps, fmt.Sprintf(format, args...)) }
	fail := func(format string, args ...any) Check {
		return failure("%s\n%s", fmt.Sprintf(format, args...), strings.Join(steps, "\n"))
	}

	begin := time.Now()
	server, model, err := engine.Install(ctx, dir)
	if err != nil {
		return fail("installation : %v", err)
	}
	step("installé en %.1f s : %s", time.Since(begin).Seconds(), filepath.Base(server))

	job := proto.Job{ID: "proof", Engine: proto.Engine{Kind: "llamacpp", ServerPath: server}, Model: proto.Model{Path: model},
		Settings: proto.Settings{Ctx: 128, Parallel: 1, ExtraArgs: engine.CPU.Options()}}
	begin = time.Now()
	srv, err := llamacpp.Start(ctx, job, filepath.Join(engine.Root(dir), "server.log"))
	if err != nil {
		return fail("démarrage : %v", err)
	}
	step("démarré en %.1f s, %s", time.Since(begin).Seconds(), srv.Version)
	step("ligne de commande : %s", strings.Join(srv.CommandLine, " "))

	text, askErr := ask(ctx, srv.BaseURL)
	if askErr != nil {
		step("journal du serveur :\n  %s", strings.Join(srv.LogTail(), "\n  "))
	} else {
		step("réponse : %q", clip(text, 120))
	}
	if err := srv.Stop(); err != nil {
		return fail("arrêt : %v", err)
	}
	if askErr != nil {
		return fail("question : %v", askErr)
	}
	if resp, err := (&http.Client{Timeout: 3 * time.Second}).Get(srv.BaseURL + "/health"); err == nil {
		resp.Body.Close()
		return fail("le serveur répond encore après son arrêt")
	}
	step("arrêté, le port ne répond plus")
	return Check{OK: true, Detail: strings.Join(steps, "\n")}
}

// ask sends a few words to the server and returns what it wrote.
func ask(ctx context.Context, base string) (string, error) {
	body, _ := json.Marshal(map[string]any{"prompt": "Once upon a time", "n_predict": 8, "temperature": 0})
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/completion", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var out struct {
		Content string `json:"content"`
	}
	if resp.StatusCode != 200 || json.Unmarshal(data, &out) != nil || strings.TrimSpace(out.Content) == "" {
		return "", fmt.Errorf("code %d, réponse sans texte : %s", resp.StatusCode, clip(string(data), 300))
	}
	return out.Content, nil
}
