// Package servertest stands in for the program: a Core with believable data, for the tests of the server and of the
// interface. No engine, no file, no network.
package servertest

import (
	"context"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/server"
)

// Scenes a Core starts from.
const (
	Fresh  = "fresh"  // first start: nothing chosen, no trial
	Done   = "done"   // one trial is done
	NoCard = "nocard" // first start on a PC without a card
)

// Core plays a trial in some seconds. Step is the time of one step; it is set before the first use.
type Core struct {
	server.Feed
	Step time.Duration

	mu       sync.Mutex
	scene    string
	need     api.Need
	settings api.Settings
	removed  map[string]bool
	added    []api.Planned
	erased   map[string]bool
	run      api.Run
	at       int           // steps of the script already played
	halt     chan struct{} // closed to stop the trial in progress
	trials   []api.Trial   // the last one first
	launched api.Launched

	Picks chan string // the choices of the user in the window of the system; nil: canceled at once
}

func New(scene string) *Core {
	c := &Core{Step: 700 * time.Millisecond, scene: scene, removed: map[string]bool{}, erased: map[string]bool{},
		need: api.Need{TestLang: "en"}, settings: api.Settings{Folder: folder, CheckUpdates: true},
		run: api.Run{State: "none", LeftS: -1}}
	if scene == Done {
		c.need = api.Need{Need: measure.Chat, Length: "messages", Priority: "balanced", Formula: "full", TestLang: "en"}
		c.run = api.Run{ID: 1, Need: c.need}
		c.finish()
	}
	return c
}

const folder = "/data/omnitalon/models"

func (c *Core) PC(ctx context.Context, again bool) (api.PC, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pc := api.PC{Machine: c.machine(), FitsMiB: 11008, Where: "card", Folder: c.settings.Folder, Version: "0.0.0-test", Present: c.present(),
		Hosts: []string{"github.com", "release-assets.githubusercontent.com", "huggingface.co", "cas-bridge.xethub.hf.co"}}
	if c.scene == NoCard {
		pc.FitsMiB, pc.Where = 11700, "ram"
	}
	return pc, nil
}

func (c *Core) machine() hardware.Machine {
	m := hardware.Machine{OS: "windows", OSVersion: "11 25H2", CPU: "AMD Ryzen 5 5600X 6-Core Processor", Threads: 12, RAMTotalMiB: 32688,
		RAMFreeMiB: 21420, DiskFreeMiB: 214000, Driver: "581.42", CUDA: "13.0", Monitored: true,
		Cards: []hardware.Card{{ID: "0000:0a:00.0", Name: "NVIDIA GeForce RTX 3060", Vendor: "nvidia", Kind: hardware.Dedicated,
			Source: "nvidia-smi", TotalMiB: 12288, FreeMiB: 11264, UtilPct: 3, TempC: 41}},
		Programs: []hardware.Program{{Name: "firefox.exe", UsedMiB: 412}, {Name: "dwm.exe", UsedMiB: 288}}}
	if c.scene == NoCard {
		m.CPU, m.Threads, m.RAMTotalMiB, m.RAMFreeMiB = "Intel Core i5-1135G7", 8, 16124, 11830
		m.Driver, m.CUDA, m.Cards, m.Programs = "", "", nil, nil
	}
	return m
}

// present lists the models on the disk: one of the user, and those of the trials.
func (c *Core) present() []api.Present {
	list := []api.Present{{ID: "user/mistral-7b-instruct-q4", Name: "mistral-7b-instruct-q4", SizeMiB: 4170}}
	if len(c.trials) > 0 {
		for _, p := range c.offers() {
			if !c.erased[p.Offer.ID] {
				list = append(list, api.Present{ID: p.Offer.ID, Name: p.Offer.Name, SizeMiB: p.Offer.WeightsMiB(), Ours: true})
			}
		}
	}
	return list
}

func (c *Core) offers() []api.Planned {
	offer := func(id, name, quant, arch, repo, reason string, size int64, experts bool, languages ...string) models.Offer {
		return models.Offer{ID: id, Name: name, Quant: quant, Arch: arch, Repo: repo, Revision: strings.Repeat("0", 40),
			Files:   []models.File{{Path: strings.ReplaceAll(id, "/", "-") + ".gguf", Size: size, SHA256: strings.Repeat("0", 64), Role: "weights"}},
			Experts: experts, CtxTrain: 131072, MinBuild: 12977, Languages: languages, Thinking: "switchable", Reason: reason,
			License:  models.License{ID: "apache-2.0", URL: "https://www.apache.org/licenses/LICENSE-2.0", Free: true},
			Sampling: map[string]any{"temperature": 0.7, "top_p": 0.8}, SourceURL: "https://huggingface.co/" + repo}
	}
	fit := "card"
	if c.scene == NoCard {
		fit = "ram"
	}
	list := []api.Planned{
		{Offer: offer("gemma-4-12b/qat-q4_0", "Gemma 4 12B", "QAT Q4_0", "gemma4", "example/gemma-4-12b-gguf", "best_fit", 7_410_000_000, false, "en", "fr", "de"),
			Fit: fit, NeedMiB: 9120, DownloadS: 610, LangOK: true},
		{Offer: offer("qwen3.5-4b/q4_k_m", "Qwen3.5 4B", "Q4_K_M", "qwen35", "example/qwen3.5-4b-gguf", "small_fast", 2_740_000_000, false, "en", "zh", "fr"),
			Fit: fit, NeedMiB: 4010, DownloadS: 226, LangOK: true},
		{Offer: offer("minicpm5-15b/q4_k_m", "MiniCPM5 15B", "Q4_K_M", "minicpm5", "example/minicpm5-15b-gguf", "experts", 9_020_000_000, true, "en", "zh"),
			Fit: fit, NeedMiB: 10480, DownloadS: -1},
	}
	list = append(list, c.added...)
	for i := range list {
		id := list[i].Offer.ID
		list[i].Removed = c.removed[id]
		list[i].OnDisk = strings.HasPrefix(id, "user/") || len(c.trials) > 0 && !c.erased[id]
		if list[i].OnDisk {
			list[i].DownloadS = 0
		}
	}
	return list
}

func (c *Core) Need(ctx context.Context) (api.Need, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.need, nil
}

func (c *Core) SetNeed(ctx context.Context, need api.Need) (api.Need, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.need = need
	return need, nil
}

func (c *Core) Keep(ctx context.Context, need api.Need) (api.Keep, error) {
	return api.Keep{Where: "card", AdvisedMiB: 2048, Choices: []api.KeepChoice{{KeepMiB: 2048, Model: "Gemma 4 12B", SizeMiB: 7067}, {KeepMiB: 4096, Model: "Qwen3.5 4B", SizeMiB: 2613}}}, nil
}

func (c *Core) Plan(ctx context.Context) (api.Plan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.plan(), nil
}

func (c *Core) plan() api.Plan {
	p := api.Plan{Need: c.need, Ctx: ctxOf(c.need), Models: c.offers(), Room: api.Room{FreeMiB: 214000},
		Formulas: []api.Estimate{{Formula: "express", TestS: 1500}, {Formula: "full", TestS: 3600}, {Formula: "night", TestS: 21600}}}
	kept := 0
	for _, m := range p.Models {
		if !m.Removed {
			kept++
			if !m.OnDisk {
				p.Room.NeedMiB += m.Offer.WeightsMiB()
			}
		}
	}
	if c.need.Need == "" || c.need.Length == "" || c.need.Priority == "" {
		p.Problems = append(p.Problems, *fault.New("need.missing", nil))
	}
	if kept == 0 {
		p.Problems = append(p.Problems, *fault.New("plan.empty", nil))
	}
	return p
}

func ctxOf(need api.Need) int {
	switch {
	case need.Length == "huge":
		return 131072
	case need.Length == "pages" || need.Need == measure.Documents:
		return 32768
	case need.Need == measure.Code || need.Need == measure.Tools:
		return 16384
	}
	return 8192
}

func (c *Core) AddModel(ctx context.Context, path string) (api.Plan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := strings.TrimSuffix(path[strings.LastIndexAny(path, `/\`)+1:], ".gguf")
	id := "user/" + name
	if !slices.ContainsFunc(c.added, func(p api.Planned) bool { return p.Offer.ID == id }) {
		c.added = append(c.added, api.Planned{Fit: "card", NeedMiB: 5300, OnDisk: true, LangOK: true, Offer: models.Offer{ID: id, Name: name, Quant: "Q4_K_M",
			Arch: "llama", CtxTrain: 32768, Thinking: "none", Reason: "user", Files: []models.File{{Path: path, Size: 4_372_000_000, Role: "weights"}}}})
	}
	return c.plan(), nil
}

func (c *Core) RemoveModel(ctx context.Context, id string) (api.Plan, error) {
	return c.setRemoved(id, true)
}
func (c *Core) RestoreModel(ctx context.Context, id string) (api.Plan, error) {
	return c.setRemoved(id, false)
}

func (c *Core) setRemoved(id string, removed bool) (api.Plan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removed[id] = removed
	return c.plan(), nil
}

func (c *Core) Run(ctx context.Context) (api.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.run, nil
}

func (c *Core) StartRun(ctx context.Context) (api.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run.State == "running" || c.run.State == "paused" || c.run.State == "stopping" {
		return c.run, fault.New("trial.open", nil)
	}
	if problems := c.plan().Problems; len(problems) > 0 {
		return c.run, &problems[0]
	}
	c.at = 0
	c.run = api.Run{ID: int64(len(c.trials)) + 1, Need: c.need, LeftS: -1}
	c.play()
	return c.run, nil
}

func (c *Core) ResumeRun(ctx context.Context) (api.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run.State == "paused" {
		c.play()
	}
	return c.run, nil
}

func (c *Core) StopRun(ctx context.Context) (api.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run.State == "running" {
		c.run.State = "stopping"
		close(c.halt)
		c.SendRun(c.run)
	}
	return c.run, nil
}

func (c *Core) AbandonRun(ctx context.Context) (api.Run, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.run.State == "running" {
		close(c.halt)
	}
	c.run = api.Run{State: "none", LeftS: -1}
	c.SendRun(c.run)
	return c.run, nil
}

// script is the trial that Core plays, one step after the other.
var script = []struct {
	phase, model string
	setting      []string
	done, total  int
	ranked       int // models in the provisional ranking
}{
	{"engine", "", nil, 0, 1, 0},
	{"download", "qwen3.5-4b/q4_k_m", nil, 0, 3, 0},
	{"download", "gemma-4-12b/qat-q4_0", nil, 1, 3, 0},
	{"download", "minicpm5-15b/q4_k_m", nil, 2, 3, 0},
	{"triage", "qwen3.5-4b/q4_k_m", nil, 0, 54, 0},
	{"triage", "gemma-4-12b/qat-q4_0", nil, 18, 54, 1},
	{"triage", "minicpm5-15b/q4_k_m", nil, 36, 54, 2},
	{"quality", "gemma-4-12b/qat-q4_0", nil, 12, 120, 3},
	{"quality", "qwen3.5-4b/q4_k_m", nil, 72, 120, 3},
	{"tune", "gemma-4-12b/qat-q4_0", []string{"ub/1024"}, 0, 8, 3},
	{"tune", "gemma-4-12b/qat-q4_0", []string{"cache/q8"}, 3, 8, 3},
	{"tune", "gemma-4-12b/qat-q4_0", []string{"ub/1024", "cache/q8"}, 7, 8, 3},
	{"control", "gemma-4-12b/qat-q4_0", []string{"ub/1024", "cache/q8"}, 20, 60, 3},
}

// play starts the trial at the step it reached. The lock is held.
func (c *Core) play() {
	c.halt = make(chan struct{})
	c.run.State = "running"
	c.show()
	go c.steps(c.halt)
}

func (c *Core) show() {
	s := script[c.at]
	c.run.Phase, c.run.Model, c.run.Setting, c.run.Done, c.run.Total = s.phase, s.model, s.setting, s.done, s.total
	c.run.LeftS, c.run.Variant, c.run.Ranking = (len(script)-c.at)*240, "", ranking()[:s.ranked]
	if c.at == 0 {
		c.run.LeftS = -1
	} else {
		c.run.Variant = "cuda13"
	}
	c.SendRun(c.run)
}

func (c *Core) steps(halt chan struct{}) {
	const liveEvery = 7 // live states sent during one step
	tick := time.NewTicker(max(c.Step/liveEvery, time.Millisecond))
	defer tick.Stop()
	for n := 1; ; n++ {
		select {
		case <-halt:
			c.mu.Lock()
			if c.run.State == "stopping" {
				c.run.State = "paused"
				c.SendRun(c.run)
			}
			c.mu.Unlock()
			return
		case <-tick.C:
		}
		c.mu.Lock()
		if c.run.State == "running" && c.halt == halt {
			c.SendLive(c.live(n))
			if n%liveEvery == 0 {
				if c.at++; c.at == len(script) {
					c.finish()
					c.SendRun(c.run)
					c.mu.Unlock()
					return
				}
				c.show()
			}
		}
		c.mu.Unlock()
	}
}

func (c *Core) live(n int) api.Live {
	machine := c.machine()
	live := api.Live{Cards: machine.Cards, RAMFreeMiB: machine.RAMFreeMiB - 900}
	switch s := script[c.at]; s.phase {
	case "engine", "download":
		total := int64(2_740_000_000)
		live.Download = &api.Download{Model: s.model, Done: total * int64(n%7) / 7, Total: total, BPS: 12_100_000}
		if s.model == "" {
			live.Download.Model = "engine"
		}
	default:
		live.Live = measure.Live{Phase: []string{"load", "read", "write", "write", "write", "write", "write"}[n%7],
			TPS: 44 + 3*math.Sin(float64(n)), Tokens: 40 * (n % 7)}
		for i := range live.Cards {
			live.Cards[i].FreeMiB, live.Cards[i].UtilPct, live.Cards[i].TempC = 2210, 96, 67
		}
	}
	return live
}

func (c *Core) finish() {
	c.run.State, c.run.Phase, c.run.Model, c.run.Setting, c.run.Done, c.run.Total, c.run.LeftS = "done", "done", "", nil, 0, 0, 0
	c.run.Variant, c.run.Ranking = "cuda13", ranking()
	c.erased = map[string]bool{}
	c.trials = append([]api.Trial{{ID: c.run.ID, At: "2027-01-05T18:42:10Z", State: "done", Need: c.run.Need, Winner: ranking()[0].Name}}, c.trials...)
}

func ranking() []api.Ranked {
	return []api.Ranked{
		{Model: "gemma-4-12b/qat-q4_0", Name: "Gemma 4 12B", Score: 0.88, Lo: 0.80, Hi: 0.95, Asked: 60, ReadTPS: 1240, WriteTPS: 45.2, TTFTS: 0.42, TimeS: 7.1, UsedMiB: 9120},
		{Model: "qwen3.5-4b/q4_k_m", Name: "Qwen3.5 4B", Score: 0.78, Lo: 0.68, Hi: 0.87, Asked: 60, ReadTPS: 3110, WriteTPS: 96.4, TTFTS: 0.17, TimeS: 3.3, UsedMiB: 4010},
		{Model: "minicpm5-15b/q4_k_m", Name: "MiniCPM5 15B", Score: 0.42, Lo: 0.17, Hi: 0.67, Asked: 12, ReadTPS: 890, WriteTPS: 38.8, TTFTS: 0.6, TimeS: 8.4, UsedMiB: 10480,
			Out: fault.New("model.wrong", nil, "right", 5, "asked", 12)},
	}
}

// find returns the trial asked, or the last one.
func (c *Core) find(id int64) (api.Trial, error) {
	for _, t := range c.trials {
		if id == 0 || t.ID == id {
			return t, nil
		}
	}
	return api.Trial{}, fault.New("trial.missing", nil)
}

func (c *Core) Answer(ctx context.Context, trial int64) (api.Answer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.answer(trial)
}

func (c *Core) answer(trial int64) (api.Answer, error) {
	t, err := c.find(trial)
	if err != nil {
		return api.Answer{}, err
	}
	r := ranking()
	settings := []string{"ub/1024", "cache/q8"}
	return api.Answer{TrialID: t.ID, At: t.At, Need: t.Need, Ctx: ctxOf(t.Need), GainPct: 14.2, Tuned: true, Threshold: 0.85,
		Winner: api.Option{Ranked: r[0], Quant: "QAT Q4_0", Variant: "cuda13", Settings: settings, Where: "card"},
		Faster: &api.Option{Ranked: r[1], Quant: "Q4_K_M", Variant: "cuda13", Where: "card"},
		Others: r[1:], Machine: c.machine(), Engine: "llama.cpp b13368", Bank: "1", Losers: c.losers()}, nil
}

func (c *Core) losers() []api.Present {
	var list []api.Present
	for _, p := range c.present() {
		if p.Ours && p.ID != ranking()[0].Model {
			list = append(list, p)
		}
	}
	return list
}

func (c *Core) Details(ctx context.Context, trial int64) (api.Details, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	answer, err := c.answer(trial)
	if err != nil {
		return api.Details{}, err
	}
	families := func(shift float64) []api.Family {
		return []api.Family{{Family: "conversation", Right: 18 - shift, Asked: 20}, {Family: "summary", Right: 17 - shift, Asked: 20}, {Family: "instructions", Right: 17.5 - shift, Asked: 20}}
	}
	return api.Details{Answer: &answer, Models: ranking(), Families: map[string][]api.Family{
		"gemma-4-12b/qat-q4_0": families(0), "qwen3.5-4b/q4_k_m": families(2)},
		Tuning: []api.Tuning{
			{Round: 1, ReadTPS: 1090, WriteTPS: 39.6, TimeS: 8.1},
			{Settings: []string{"ub/1024"}, Round: 1, ReadTPS: 1235, WriteTPS: 39.7, TimeS: 7.9, GainPct: 2.5},
			{Settings: []string{"cache/q8"}, Round: 1, ReadTPS: 1100, WriteTPS: 44.9, TimeS: 7.2, GainPct: 11.1, Kept: true},
			{Settings: []string{"threads/6"}, Round: 1, ReadTPS: -1, WriteTPS: -1, TimeS: -1, Fault: fault.New("engine.dies", nil)},
			{Settings: []string{"ub/1024", "cache/q8"}, Round: 2, ReadTPS: 1240, WriteTPS: 45.2, TimeS: 7.1, GainPct: 14.2, Kept: true},
		},
		Command: []string{"llama-server", "-m", folder + "/gemma-4-12b-qat-q4_0.gguf", "-c", "8192", "-ub", "1024", "-ctk", "q8_0", "-ctv", "q8_0", "--cors-origins", "localhost"}}, nil
}

func (c *Core) Trials(ctx context.Context) ([]api.Trial, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.trials), nil
}

func (c *Core) Launch(ctx context.Context, trial int64) (api.Launched, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.find(trial); err != nil {
		return api.Launched{}, err
	}
	c.launched = api.Launched{Running: true, Model: ranking()[0].Model, ChatURL: "http://127.0.0.1:21110/", APIURL: "http://127.0.0.1:21110/v1"}
	return c.launched, nil
}

func (c *Core) StopLaunch(ctx context.Context) (api.Launched, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.launched = api.Launched{}
	return c.launched, nil
}

func (c *Core) Launched(ctx context.Context) (api.Launched, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.launched, nil
}

func (c *Core) Command(ctx context.Context, trial int64, shell string) (string, error) {
	details, err := c.Details(ctx, trial)
	if err != nil {
		return "", err
	}
	text := strings.Join(details.Command, " ")
	if shell == "powershell" {
		text = "& " + text
	}
	return text, nil
}

func (c *Core) Shortcut(ctx context.Context, trial int64) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.find(trial)
	return "/desktop/Gemma 4 12B.lnk", err
}

func (c *Core) Export(ctx context.Context, trial int64, to string) (api.Export, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.find(trial); err != nil {
		return api.Export{}, err
	}
	if to == "lmstudio" {
		return api.Export{Text: "Context Length: 8192\nEvaluation Batch Size: 1024\nK/V Cache Quantization: q8_0\n", Kept: []string{"ub/1024", "cache/q8"}}, nil
	}
	return api.Export{Text: "FROM " + folder + "/gemma-4-12b-qat-q4_0.gguf\nPARAMETER num_ctx 8192\nPARAMETER temperature 0.7\n", Lost: []string{"ub/1024", "cache/q8"}}, nil
}

func (c *Core) Cleanup(ctx context.Context, ids []string, confirm bool) ([]api.Present, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	list := slices.DeleteFunc(c.present(), func(p api.Present) bool { return !p.Ours || !slices.Contains(ids, p.ID) })
	if confirm {
		for _, p := range list {
			c.erased[p.ID] = true
		}
	}
	return list, nil
}

func (c *Core) Share(ctx context.Context, trial int64, kind, lang string) (text, url string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, err := c.find(trial); err != nil && kind == "card" {
		return "", "", err
	}
	if kind == "problem" {
		return "Omnitalon 0.0.0-test, Windows 11 25H2\nengine.start\n", "https://github.com/Omniatek-fr/omnitalon/issues/new?template=problem.yml", nil
	}
	return "NVIDIA GeForce RTX 3060 12 GB\nGemma 4 12B QAT Q4_0, 45.2 tokens/s, 88 % (80 to 95)\n", "https://github.com/Omniatek-fr/omnitalon/issues/new?template=card.yml", nil
}

func (c *Core) Report(ctx context.Context) (string, error) {
	return "OMNITALON - DIAGNOSTIC FILE\n\nomnitalon 0.0.0-test, Windows 11 25H2\nfault engine.start variant=cuda13\n", nil
}

func (c *Core) SaveReport(ctx context.Context) (string, error) {
	return "/downloads/omnitalon-report-2027-01-05-1842.txt", nil
}

func (c *Core) Settings(ctx context.Context) (api.Settings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.settings, nil
}

func (c *Core) SetSettings(ctx context.Context, settings api.Settings) (api.Settings, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if settings.Folder == "" {
		settings.Folder = folder
	}
	c.settings = settings
	return settings, nil
}

func (c *Core) Folder(ctx context.Context, path string) (api.Folder, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == "" {
		path = c.settings.Folder
	}
	return api.Folder{Path: path, FreeMiB: 214000}, nil
}

func (c *Core) CanPick() bool { return true }

func (c *Core) Pick(ctx context.Context, ask api.Ask) (string, error) {
	if c.Picks == nil {
		return "", nil
	}
	select {
	case path := <-c.Picks:
		return path, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}
