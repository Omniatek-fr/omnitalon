package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/launch"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/store"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
	"github.com/Omniatek-fr/omnitalon/internal/trial/demo"
)

func TestChoose(t *testing.T) {
	for _, c := range []struct {
		formula string
		keep    map[string]bool
		want    string // tried, then the spares
	}{
		{"full", nil, "abcd/"},
		{"full", map[string]bool{"b": false}, "acd/"},
		{"express", nil, "a/bc"},
		{"express", map[string]bool{"a": false}, "b/cd"},
		{"express", map[string]bool{"c": true}, "c/ab"},
		{"express", map[string]bool{"a": false, "b": true, "c": true, "d": false}, "bc/"},
		{"express", map[string]bool{"a": false, "b": false, "c": false, "d": false}, "/"},
	} {
		var list []api.Planned
		for _, id := range []string{"a", "b", "c", "d"} {
			list = append(list, api.Planned{Offer: models.Offer{ID: id}})
		}
		choose(list, c.formula, c.keep)
		tried, spares := "", ""
		for _, x := range list {
			switch {
			case x.Removed:
			case x.Spare:
				spares += x.Offer.ID
			default:
				tried += x.Offer.ID
			}
		}
		if got := tried + "/" + spares; got != c.want {
			t.Errorf("%s %v: %q, want %q", c.formula, c.keep, got, c.want)
		}
	}
}

// A card that another program holds is said so, with what it could hold; the other ways are offered only when they work.
func TestNothingFits(t *testing.T) {
	offers, err := models.Load()
	if err != nil {
		t.Fatal(err)
	}
	pc := func(cardMiB, freeMiB, ramMiB int) hardware.Machine {
		m := hardware.Machine{OS: "linux", Threads: 8, RAMTotalMiB: ramMiB, RAMFreeMiB: ramMiB - 1000, DiskFreeMiB: 500000, Monitored: true,
			Programs: []hardware.Program{{Name: "llama-server", UsedMiB: cardMiB - freeMiB}}}
		m.Cards = []hardware.Card{{ID: "0000:01:00.0", Name: "Card", Vendor: "nvidia", Kind: hardware.Dedicated, TotalMiB: cardMiB, FreeMiB: freeMiB}}
		return m
	}
	for _, c := range []struct {
		name               string
		m                  hardware.Machine
		need               api.Need
		code               string
		processor, shorter bool
	}{
		{"8 GB, 6.3 taken", pc(8192, 1890, 32768), api.Need{Need: "chat"}, "card.busy", true, false},
		{"the same with little memory", pc(8192, 1890, 2048), api.Need{Need: "chat"}, "card.busy", false, false},
		{"a card that is too small", pc(2048, 1900, 32768), api.Need{Need: "chat"}, "plan.empty", true, false},
		{"texts that are too long", pc(3600, 3500, 2048), api.Need{Need: "chat", Length: "huge"}, "plan.empty", false, true},
	} {
		a, _ := bare(t)
		a.offers, a.pc, a.readAt = offers, c.m, time.Now()
		a.probed, a.launcher = time.Now(), &launch.Launcher{}
		if a.runner, err = trial.New(a.store, trial.Deps{}); err != nil {
			t.Fatal(err)
		}
		if _, err := a.SetNeed(t.Context(), c.need); err != nil {
			t.Fatal(err)
		}
		p, err := a.Plan(t.Context())
		if err != nil || len(p.Models) != 0 || len(p.Problems) != 1 {
			t.Errorf("%s: %+v %v", c.name, p, err)
			continue
		}
		f := p.Problems[0]
		if f.Code != c.code || (f.Params["processor"] == true) != c.processor || (f.Params["shorter"] == true) != c.shorter {
			t.Errorf("%s: %+v", c.name, f)
		}
		if f.Code == "card.busy" {
			if fits := f.Params["fits_mib"].(int); f.Params["used_mib"] != 6302 || f.Params["total_mib"] != 8192 || fits < 4000 || fits > 6000 || f.Params["programs"].([]string)[0] != "llama-server" {
				t.Errorf("%s: %+v", c.name, f)
			}
		}
		if c.processor { // the offer works
			c.need.Processor = true
			a.SetNeed(t.Context(), c.need)
			if p, err := a.Plan(t.Context()); err != nil || len(p.Problems) != 0 || len(p.Models) == 0 || p.Models[0].Fit != "ram" {
				t.Errorf("%s, on the processor: %+v %v", c.name, p, err)
			}
		}
	}
}

// The amount that a shared Mac leaves to the other programs is the same in the plan, in the trial and in the launch.
func TestKeepIsTheSameEverywhere(t *testing.T) {
	offers, err := models.Load()
	if err != nil {
		t.Fatal(err)
	}
	m := hardware.Machine{OS: "darwin", CPU: "Apple M2 Max", RAMTotalMiB: 65536, RAMFreeMiB: 30000, DiskFreeMiB: 500000, Monitored: true,
		Cards: []hardware.Card{{ID: "apple", Kind: hardware.Unified, TotalMiB: 49152, FreeMiB: 30000}}}
	for asked, keep := range map[int]int{0: 8192, 12288: 12288} {
		a, _ := bare(t)
		a.offers, a.pc, a.readAt, a.probed, a.launcher = offers, m, time.Now(), time.Now(), &launch.Launcher{}
		deps := demo.Deps(0)
		deps.Machine = func(context.Context) hardware.Machine { return m }
		bench := deps.Bench.(*demo.Bench)
		var started []measure.Config
		bench.OnLoad = func(_ context.Context, c measure.Config) error { started = append(started, c); return nil }
		bench.Profiles = map[string]demo.Profile{}
		for _, o := range offers {
			bench.Profiles[o.ID] = demo.Profile{SizeMiB: o.WeightsMiB(), Read: 1000, Write: 40, Right: 0.9}
		}
		if a.runner, err = trial.New(a.store, deps); err != nil {
			t.Fatal(err)
		}
		if _, err := a.SetNeed(t.Context(), api.Need{Need: "chat", Shared: true, KeepMiB: asked, Formula: "express"}); err != nil {
			t.Fatal(err)
		}
		p, err := a.Plan(t.Context())
		if err != nil || len(p.Models) == 0 {
			t.Fatalf("%+v %v", p, err)
		}
		for _, x := range p.Models {
			if x.NeedMiB > m.RAMFreeMiB-keep {
				t.Errorf("%s needs %d MiB", x.Offer.ID, x.NeedMiB)
			}
		}
		if err := a.begin(p); err != nil {
			t.Fatal(err)
		}
		for end := time.Now().Add(time.Minute); a.runner.Run().State != "done"; time.Sleep(10 * time.Millisecond) {
			if run := a.runner.Run(); run.State != "running" || time.Now().After(end) {
				t.Fatalf("%+v", run)
			}
		}
		target := 49152 - (m.RAMFreeMiB - keep) // the engine sees the limit of the card only
		for _, c := range started {
			if c.KeepMiB != keep || c.FitMiB != target {
				t.Errorf("asked %d: started with %d and a target of %d, want %d and %d", asked, c.KeepMiB, c.FitMiB, keep, target)
			}
		}
		if text, err := a.Command(t.Context(), 0, "bash"); err != nil || !strings.Contains(text, "--fit-target "+strconv.Itoa(target)+" ") {
			t.Errorf("the launch: %s, %v", text, err)
		}
		if answer, err := a.Answer(t.Context(), 0); err != nil || answer.Need.KeepMiB != keep {
			t.Errorf("the answer: %+v, %v", answer.Need, err)
		}
		if text, _, err := a.Share(t.Context(), 0, "card", "en"); err != nil || !strings.Contains(text, "Left to the other programs: "+strconv.Itoa(keep)+" MiB") {
			t.Errorf("the card: %s, %v", text, err)
		}
		if k := keepOf(m, p.Need, offers); k.AdvisedMiB != 8192 || k.Choices[0].KeepMiB != 2048 || k.Choices[0].SizeMiB < k.Choices[len(k.Choices)-1].SizeMiB {
			t.Errorf("%+v", k)
		}
	}
}

// bare is an App with a store and a model of two bytes, that no network is asked for.
func bare(t *testing.T) (*App, models.Offer) {
	s, err := store.Open(filepath.Join(t.TempDir(), "omnitalon.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	o := models.Offer{ID: "x/q4", Name: "X", Repo: "someone/x", Revision: strings.Repeat("0", 40),
		Files: []models.File{{Path: "x.gguf", Size: 2, SHA256: strings.Repeat("0", 64), Role: "weights"}}}
	return &App{dir: t.TempDir(), store: s, offers: []models.Offer{o}, servers: map[string]string{}}, o
}

// The models go on an external disk that is not plugged in: the plan says so, and nothing is created in its place.
func TestDiskNotPluggedIn(t *testing.T) {
	folder := map[string]string{"linux": "/media/omnitalon no such disk/models", "darwin": "/Volumes/omnitalon no such disk/models"}[runtime.GOOS]
	if folder == "" {
		t.Skip("no name of a disk is free for sure")
	}
	a, o := bare(t)
	code := func(err error) string {
		if f := fault.Of(err); f != nil {
			return f.Code
		}
		return ""
	}
	if _, err := a.SetSettings(t.Context(), api.Settings{Folder: folder}); code(err) != "disk.gone" {
		t.Errorf("the setting: %v", err)
	}
	if err := a.store.SetSetting(keySettings, api.Settings{Folder: folder}); err != nil { // it was there that day
		t.Fatal(err)
	}
	if f, err := a.Folder(t.Context(), ""); err != nil || f.Path != folder || f.FreeMiB != -1 || f.Fault == nil {
		t.Errorf("%+v, %v", f, err)
	}
	if _, _, err := a.download(t.Context(), o, nil); code(err) != "disk.gone" {
		t.Errorf("the download: %v", err)
	}
	a.pc, a.readAt, a.probed, a.launcher = hardware.Machine{RAMTotalMiB: 32768, RAMFreeMiB: 30000, DiskFreeMiB: -1}, time.Now(), time.Now(), &launch.Launcher{}
	var err error
	if a.runner, err = trial.New(a.store, trial.Deps{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.SetNeed(t.Context(), api.Need{Need: "chat"}); err != nil {
		t.Fatal(err)
	}
	p, err := a.Plan(t.Context())
	if err != nil || !slices.ContainsFunc(p.Problems, func(f fault.Fault) bool { return f.Code == "disk.gone" }) {
		t.Errorf("the plan: %+v, %v", p, err)
	}
}

func TestOneWindowAtATime(t *testing.T) {
	a := &App{}
	a.picking.Store(true)
	if _, err := a.Pick(t.Context(), api.Ask{What: "folder"}); err == nil || fault.Of(err).Code != "pick.open" {
		t.Error(err)
	}
}

// Another program may use the same folder, with the same layout: what it put there is neither replaced nor deleted.
func TestFilesOfOthersAreLeftAlone(t *testing.T) {
	a, o := bare(t)
	dest := models.Dest(a.settings().Folder, o, o.Files[0])
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(dest, []byte("another revision"), 0o644)
	if _, _, err := a.download(t.Context(), o, func(int64, int64, int64) {}); err == nil || fault.Of(err).Params["reason"] != "exists" {
		t.Errorf("a file of another size: %v", err)
	}
	if b, _ := os.ReadFile(dest); string(b) != "another revision" {
		t.Errorf("the file was changed: %q", b)
	}

	os.WriteFile(dest, []byte("ab"), 0o644)
	a.found = []models.Found{{Offer: o, Paths: []string{dest}, Known: true, Ours: true}} // as Scan sees it
	paths, ours, err := a.download(t.Context(), o, nil)
	if err != nil || ours || !slices.Equal(paths, []string{dest}) {
		t.Errorf("the right file, already there: %v, ours %v, %v", paths, ours, err)
	}

	// A download of the program stopped, then another program fetched the same file: used, never counted as ours.
	sum := sha256.Sum256([]byte("ab"))
	o.Files[0].SHA256, a.found = hex.EncodeToString(sum[:]), nil
	a.store.SetSetting(keyDownloads, []string{dest, "elsewhere"})
	if _, ours, err := a.download(t.Context(), o, func(int64, int64, int64) {}); err != nil || ours {
		t.Errorf("the same file, fetched by another program: ours %v, %v", ours, err)
	}
	var begun []string
	if a.store.Setting(keyDownloads, &begun); !slices.Equal(begun, []string{"elsewhere"}) || a.mine([]string{dest}) {
		t.Errorf("after the download: begun %v, ours %v", begun, a.mine([]string{dest}))
	}

	if err := a.record(o, []string{dest}, true); err != nil {
		t.Fatal(err)
	}
	if _, ours, err = a.download(t.Context(), o, nil); err != nil || !ours {
		t.Errorf("a file that the program downloaded before: ours %v, %v", ours, err)
	}
}

// hub serves the files of a model of one or two files. on is called at each request, with the name of the file.
func hub(t *testing.T, on func(string), bodies ...string) (*App, models.Offer, []string) {
	a, o := bare(t)
	o.Files = nil
	served, dests := map[string]string{}, []string{}
	for i, body := range bodies {
		sum, name := sha256.Sum256([]byte(body)), strconv.Itoa(i)+".gguf"
		served[name] = body
		o.Files = append(o.Files, models.File{Path: name, Size: int64(len(body)), SHA256: hex.EncodeToString(sum[:]), Role: "weights"})
		dests = append(dests, models.Dest(a.settings().Folder, o, o.Files[i]))
		if err := os.MkdirAll(filepath.Dir(dests[i]), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	a.offers = []models.Offer{o}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := path.Base(r.URL.Path)
		if on != nil {
			on(name)
		}
		http.ServeContent(w, r, name, time.Time{}, strings.NewReader(served[name]))
	}))
	old := models.HubURL
	models.HubURL = server.URL
	t.Cleanup(func() { models.HubURL = old; server.Close() })
	return a, o, dests
}

func TestDownloadsKnowTheirOwner(t *testing.T) {
	quiet := func(int64, int64, int64) {}
	one, two := strings.Repeat("1", 5000), strings.Repeat("2", 4000)
	read := func(p string) string { b, _ := os.ReadFile(p); return string(b) }
	reason := func(err error) any {
		if err == nil {
			return nil
		}
		return fault.Of(err).Params["reason"]
	}
	var a *App
	var o models.Offer
	var d []string
	clean := func() {
		t.Helper()
		if _, err := (launch.Cleaner{Table: table{a.store}, Folder: a.settings().Folder}).Delete([]string{o.ID}); err != nil {
			t.Fatal(err)
		}
	}

	// Another program ends the same file during the download.
	a, o, d = hub(t, func(string) { os.WriteFile(d[0], []byte(one), 0o644) }, one)
	if _, _, err := a.download(t.Context(), o, quiet); reason(err) != "exists" || a.mine(d) {
		t.Errorf("a file that came: %v, ours %v", err, a.mine(d))
	}
	if clean(); read(d[0]) != one {
		t.Error("the clean-up deleted the file of another program")
	}

	// It brings the second file while the first one is fetched: used, not ours.
	a, o, d = hub(t, func(name string) {
		if name == "0.gguf" {
			os.WriteFile(d[1], []byte(two), 0o644)
		}
	}, one, two)
	if _, ours, err := a.download(t.Context(), o, quiet); err != nil || ours || !a.mine(d[:1]) || a.mine(d[1:]) {
		t.Errorf("one file of each: ours %v, %v", ours, err)
	}
	if clean(); read(d[0]) != "" || read(d[1]) != two {
		t.Error("the clean-up must delete our file only")
	}

	// A file of the right size and of other content, where a download had begun.
	a, o, d = hub(t, nil, one)
	other := strings.Repeat("u", len(one))
	a.store.SetSetting(keyDownloads, d)
	os.WriteFile(d[0], []byte(other), 0o644)
	if _, _, err := a.download(t.Context(), o, quiet); reason(err) != "exists" || read(d[0]) != other {
		t.Errorf("another content: %v, replaced %v", err, read(d[0]) != other)
	}

	// The program is killed during the second file: the first one is already in the table.
	a, o, d = hub(t, func(name string) {
		if name == "1.gguf" && !a.mine(d[:1]) {
			t.Error("the first file is not in the table while the second one is fetched")
		}
	}, one, two)
	if _, ours, err := a.download(t.Context(), o, quiet); err != nil || !ours {
		t.Errorf("both files: ours %v, %v", ours, err)
	}

	// Our file is damaged, then deleted by hand and brought back by another program.
	a, o, d = hub(t, nil, one)
	if _, _, err := a.download(t.Context(), o, quiet); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(d[0]+".part", []byte("of another program"), 0o644)
	os.Remove(d[0])
	a.forgetGone()
	os.WriteFile(d[0], []byte(one), 0o644)
	if _, ours, err := a.download(t.Context(), o, quiet); err != nil || ours {
		t.Errorf("brought back: ours %v, %v", ours, err)
	}
	if clean(); read(d[0]) != one || read(d[0]+".part") != "of another program" {
		t.Error("the clean-up deleted the files of another program")
	}

	// A new revision of the list takes the place of our old file, of another size.
	a, o, d = hub(t, nil, one)
	os.WriteFile(d[0], []byte("old"), 0o644)
	a.store.AddFile(store.File{Path: d[0], ModelID: o.ID, SHA256: "old", Size: 3})
	if _, ours, err := a.download(t.Context(), o, quiet); err != nil || !ours || read(d[0]) != one {
		t.Errorf("a new revision: ours %v, %v", ours, err)
	}
}

func TestUninstallRemovesOnlyWhatIsOurs(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(DatabasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ours, begun, user := write("models/r/a.gguf", "1234"), filepath.Join(dir, "models/r/b.gguf"), write("models/r/mine.gguf", "mine")
	write("models/r/b.gguf"+models.PartSuffix, "12")
	s.AddFile(store.File{Path: ours, ModelID: "a", Size: 4})
	other := write("models/r/c.gguf", "of another program") // where a download of ours had begun
	s.SetSetting(keyDownloads, []string{begun, other})
	s.Close()
	write("engine.log", "log")
	plan, err := UninstallPlan(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := plan.Apply(launch.DeleteModels)
	for path, there := range map[string]bool{ours: false, begun + models.PartSuffix: false, user: true, other: true, DatabasePath(dir): false, filepath.Join(dir, "engine.log"): false} {
		if _, err := os.Stat(path); (err == nil) != there {
			t.Errorf("%s: %v (%+v)", path, err, r)
		}
	}
}

// A database that cannot be read does not keep the rest of the program on the PC, and the folder of the models is named.
func TestUninstallWithADamagedDatabase(t *testing.T) {
	for _, damage := range []string{"text", "pages", "newer"} {
		dir := t.TempDir()
		s, err := store.Open(DatabasePath(dir))
		if err != nil {
			t.Fatal(err)
		}
		model := filepath.Join(dir, "models", "r", "a.gguf")
		os.MkdirAll(filepath.Dir(model), 0o755)
		os.WriteFile(model, []byte("1234"), 0o644)
		s.AddFile(store.File{Path: model, ModelID: "a", Size: 4})
		s.Close()
		b, _ := os.ReadFile(DatabasePath(dir))
		switch damage {
		case "text":
			b = []byte(strings.Repeat("not a database ", 100))
		case "pages":
			for i := 4096; i < len(b); i++ {
				b[i] = 'x'
			}
		case "newer":
			b[63] = 99 // user_version
		}
		os.WriteFile(DatabasePath(dir), b, 0o644)
		plan, err := UninstallPlan(dir)
		if err != nil {
			t.Fatalf("%s: %v", damage, err)
		}
		r := plan.Apply(launch.DeleteModels)
		if _, err := os.Stat(DatabasePath(dir)); err == nil {
			t.Errorf("%s: the database is still there", damage)
		}
		if _, err := os.Stat(model); err != nil || !slices.Contains(r.Kept, filepath.Join(dir, "models")) {
			t.Errorf("%s: the model %v, kept %v", damage, err, r.Kept)
		}
	}
}

func TestStartFault(t *testing.T) {
	log := func(lines ...string) error {
		return &llamacpp.StartError{Code: llamacpp.CodeStart, Reason: "the server stopped while starting", LogTail: lines}
	}
	for _, c := range []struct {
		err     error
		variant string
		want    string
	}{
		{log("ggml_vulkan: Device memory allocation failed: ErrorOutOfDeviceMemory"), "vulkan", "model.memory"},
		{log("ggml_backend_cpu_buffer_type_alloc_buffer: failed to allocate buffer of size 99"), "cpu", "model.ram"},
		{log("unknown model architecture"), "cpu", "engine.start"},
		{&llamacpp.StartError{Code: llamacpp.CodeStart, Reason: "no free port"}, "cpu", "internal"},
	} {
		if got := fault.Of(startFault(c.err, c.variant)).Code; got != c.want {
			t.Errorf("%v: %s, want %s", c.err, got, c.want)
		}
	}
}

// The demo is the real program, with its store and its trial: one trial from the need to the clean-up, through the functions
// that the pages call.
func TestDemoFromNeedToAnswer(t *testing.T) {
	d, err := OpenDemo("test", 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := d.Plan(ctx); fault.Of(err) == nil || fault.Of(err).Code != "need.missing" {
		t.Errorf("a plan without a need: %v", err)
	}
	if _, err := d.Answer(ctx, 0); fault.Of(err) == nil || fault.Of(err).Code != "trial.missing" {
		t.Errorf("an answer without a trial: %v", err)
	}
	_, err = d.SetNeed(ctx, api.Need{Need: "code", TestLang: "fr"})
	must(err)
	p, err := d.RemoveModel(ctx, "demo-cobalt-4b/q4_k_m")
	must(err)
	if !p.Models[2].Removed || p.Need.Formula != "full" {
		t.Errorf("%+v", p)
	}
	_, err = d.StartRun(ctx)
	must(err)
	for end := time.Now().Add(time.Minute); ; time.Sleep(20 * time.Millisecond) {
		run, _ := d.Run(ctx)
		if run.State == "done" {
			break
		}
		if run.State != "running" || time.Now().After(end) {
			t.Fatalf("%+v", run)
		}
	}
	a, err := d.Answer(ctx, 0)
	must(err)
	if len(a.Others) != 1 || a.Winner.Score <= 0 {
		t.Errorf("%+v", a)
	}
	for _, shell := range []string{"powershell", "cmd", "bash"} {
		if text, err := d.Command(ctx, 0, shell); err != nil || !strings.Contains(text, "--cors-origins") {
			t.Errorf("%s: %q, %v", shell, text, err)
		}
	}
	for _, to := range []string{"ollama", "lmstudio"} {
		if e, err := d.Export(ctx, a.TrialID, to); err != nil || e.Text == "" {
			t.Errorf("%s: %+v, %v", to, e, err)
		}
	}
	for _, kind := range []string{"card", "problem"} {
		text, url, err := d.Share(ctx, 0, kind, "fr")
		if err != nil || strings.Contains(text, d.dir) || !strings.HasPrefix(url, "https://github.com/") {
			t.Errorf("%s: %q, %v", kind, text, err)
		}
	}
	if text, err := d.Report(ctx); err != nil || !strings.Contains(text, "Demo card") || !strings.Contains(text, "answer: configuration") || strings.Contains(text, d.dir) {
		t.Errorf("the diagnostic file: %s, %v", text, err)
	}
	l, err := d.Launch(ctx, 0)
	must(err)
	if !l.Running || l.Model != a.Winner.Model {
		t.Errorf("%+v", l)
	}
	gone, err := d.Cleanup(ctx, []string{a.Losers[0].ID}, true)
	must(err)
	if a, err = d.Answer(ctx, 0); err != nil || len(gone) != 1 || len(a.Losers) != 0 {
		t.Errorf("cleaned %v, still %v, %v", gone, a.Losers, err)
	}
	must(d.Close())
	if _, err := os.Stat(d.dir); err == nil {
		t.Error("the folder of the demo is still there")
	}
}

// On a Mac the layers and the experts must all be on the card: what stays out would be in the same memory.
func TestOverflows(t *testing.T) {
	list, err := models.Load()
	if err != nil {
		t.Fatal(err)
	}
	at := func(experts bool) models.Offer {
		return list[slices.IndexFunc(list, func(o models.Offer) bool { return o.Experts == experts })]
	}
	dense, experts := at(false), at(true)
	for _, c := range []struct {
		kind   string
		o      models.Offer
		layers int
		placed float64 // share of the weights
		want   bool
	}{
		{hardware.Dedicated, dense, 33, 1, false}, {hardware.Dedicated, dense, 20, 0.6, true}, {hardware.Dedicated, experts, 20, 0.6, false}, {hardware.Dedicated, experts, 33, 0.5, false},
		{hardware.Unified, dense, 33, 1, false}, {hardware.Unified, dense, 20, 0.6, true}, {hardware.Unified, experts, 20, 0.6, true}, {hardware.Unified, experts, 33, 0.5, true}, {hardware.Unified, experts, 33, 0.97, false},
		{hardware.Shared, dense, 20, 0.6, false},
	} {
		a := &App{offers: list, pc: hardware.Machine{Cards: []hardware.Card{{Kind: c.kind, TotalMiB: 8192}}}}
		got := a.overflows(measure.Config{ModelID: c.o.ID}, llamacpp.Info{CardLayers: c.layers, TotalLayers: 33}, map[string]float64{"X0": c.placed * float64(c.o.WeightsMiB())})
		if got != c.want {
			t.Errorf("%s, %s, %d layers, %.0f %% of the weights: %v", c.kind, c.o.ID, c.layers, 100*c.placed, got)
		}
	}
}

// The estimate of a Mac stays under what its chip did in the published table (7B Q4_0, 3.56 GiB).
func TestApplePace(t *testing.T) {
	seven := models.Offer{Files: []models.File{{Size: 3822520893, Role: "weights"}}}
	for _, c := range []struct {
		chip        string
		cores       int
		write, read float64 // published
	}{{"Apple M1", 4, 14.15, 117.96}, {"Apple M3 Max", 10, 56.58, 567.59}, {"Apple M4 Max", 12, 83.06, 885.68}, {"Apple M2 Ultra", 16, 88.64, 1013.81}, {"Apple M9 Extreme", 20, 60, 600}} {
		m := hardware.Machine{CPU: c.chip, FastCores: c.cores, Cards: []hardware.Card{{Kind: hardware.Unified, TotalMiB: 10922}}}
		if p := paceOf(seven, "card", m); p.write > c.write || p.read > c.read || p.write < 5 {
			t.Errorf("%s: %+v", c.chip, p)
		}
	}
}
