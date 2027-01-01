package app

import (
	"context"
	"errors"
	"log"
	"math"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/choice"
	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/hardware"
	"github.com/Omniatek-fr/omnitalon/internal/measure"
	"github.com/Omniatek-fr/omnitalon/internal/models"
	"github.com/Omniatek-fr/omnitalon/internal/trial"
)

// changes are what the user changed in the plan.
type changes struct {
	Added []string        `json:"added"` // GGUF files of the user
	Keep  map[string]bool `json:"keep"`  // by model: put back (true) or removed (false) by hand
}

func (a *App) changes() changes {
	var c changes
	if _, err := a.store.Setting(keyChanges, &c); err != nil {
		log.Printf("changes of the plan: %v", err)
	}
	return c
}

// added describes the files of the user that are still there.
func (a *App) added(c changes) []models.Found {
	var out []models.Found
	for _, path := range c.Added {
		if f, err := models.Find(path); err == nil {
			out = append(out, f)
		}
	}
	return out
}

// A formula tries at most so many models. Express tries the second and the third only when those before do not suit.
var most = map[string]int{"express": 1, "full": 3, "night": 6}

const expressMost = 3

// ctxOf is the context of a need: the longest of what the use and the texts ask for.
func ctxOf(n api.Need) int {
	ctx := max(8192, map[string]int{"documents": 32768, "code": 32768, "tools": 16384, "reason": 16384}[n.Need])
	return max(ctx, map[string]int{"pages": 32768, "huge": 131072}[n.Length])
}

// Keep gives the amounts that a shared PC may leave to the other programs, each with the biggest model that still fits whole. The
// amounts above the advised one stop where nothing fits any more.
func (a *App) Keep(ctx context.Context, need api.Need) (api.Keep, error) {
	return keepOf(a.room(a.machine(ctx, pcAge), need), need, a.offers), nil
}

func keepOf(room hardware.Machine, need api.Need, offers []models.Offer) api.Keep {
	r := models.RangeOf(room)
	k := api.Keep{Where: "card", AdvisedMiB: r.Advised, Choices: []api.KeepChoice{}}
	if room.Best() == nil {
		k.Where = "ram"
	}
	room.DiskFreeMiB = -1
	for mib := r.Least; mib <= r.Most; mib += 1024 {
		if gib := mib >> 10; mib != r.Advised && (gib > 8 && gib%2 > 0 || gib > 16 && gib%4 > 0 || gib > 32 && gib%8 > 0) { // a short list on a big PC
			continue
		}
		x, runs := api.KeepChoice{KeepMiB: mib}, false
		for _, o := range offers {
			fit := models.Fits(room, o, ctxOf(need), mib).Code
			if o.MinBuild > engineBuild || fit == "no" {
				continue
			}
			runs = true
			if fit != "spill" && o.WeightsMiB() > x.SizeMiB {
				x.Model, x.SizeMiB = o.Name, o.WeightsMiB()
			}
		}
		if mib > r.Advised && !runs {
			break
		}
		k.Choices = append(k.Choices, x)
	}
	return k
}

// KeepRange gives every amount that the PC accepts, for the command line.
func (a *App) KeepRange(ctx context.Context) models.KeepRange {
	return models.RangeOf(a.machine(ctx, pcAge))
}

// room is the PC that the trial of a need will find.
func (a *App) room(m hardware.Machine, need api.Need) hardware.Machine {
	if a.Busy() { // a model of ours holds memory that the trial will have
		m.RAMFreeMiB = 0 // unknown for Fits
		m.Cards = slices.Clone(m.Cards)
		for i := range m.Cards {
			m.Cards[i].FreeMiB = -1
		}
	}
	if need.Processor {
		m.Cards = nil
	}
	return m
}

// complete fills the answers that the user did not give, except the use.
func complete(n api.Need, lang string) api.Need {
	fill := func(v *string, with string) {
		if *v == "" {
			*v = with
		}
	}
	if lang == "" {
		lang = "en"
	}
	fill(&n.Length, "messages")
	fill(&n.Priority, string(choice.Balanced))
	fill(&n.Formula, "full")
	fill(&n.TestLang, lang)
	return n
}

// Plan proposes the models of the list that run on this PC, best first, and those of the user.
func (a *App) Plan(ctx context.Context) (api.Plan, error) {
	need, err := a.need()
	if err != nil {
		return api.Plan{}, a.failed(err)
	}
	if need.Need == "" {
		return api.Plan{}, fault.New("need.missing", nil)
	}
	need = complete(need, a.settings().Lang)
	m := a.machine(ctx, pcAge)
	p := api.Plan{Need: need, Ctx: ctxOf(need), Models: []api.Planned{}, Room: api.Room{FreeMiB: m.DiskFreeMiB}, Problems: []fault.Fault{}}
	c := a.changes()
	files, err := a.files(c)
	if err != nil {
		return p, a.failed(err)
	}

	room, keep := a.room(m, need), trial.KeepMiB(need, m)
	room.DiskFreeMiB = -1 // the disk is looked at here: a file already there takes no room
	var list []models.Offer
	short := math.MaxInt // smallest room that a model left out would need
	for _, o := range a.offers {
		if left := a.toFetch(o, files); left > 0 && m.DiskFreeMiB >= 0 && left+models.DiskReserveMiB > m.DiskFreeMiB {
			if models.Fits(room, o, p.Ctx, keep).Code != "no" {
				short = min(short, left+models.DiskReserveMiB)
			}
			continue
		}
		list = append(list, o)
	}
	query := models.Query{Need: need.Need, Lang: need.TestLang, Ctx: p.Ctx, KeepMiB: keep, Build: engineBuild}
	picks := models.Pick(list, room, query)
	planned := func(o models.Offer, fit models.Fit, langOK bool) api.Planned {
		_, on := files[o.ID]
		return api.Planned{Offer: o, Fit: fit.Code, NeedMiB: fit.NeedMiB, OnDisk: on, DownloadS: -1, LangOK: langOK}
	}
	for _, x := range picks[:min(len(picks), max(3, most[need.Formula]))] {
		p.Models = append(p.Models, planned(x.Offer, x.Fit, x.LangOK))
	}
	for _, o := range list { // asked by its name, on the command line
		if c.Keep[o.ID] && !slices.ContainsFunc(p.Models, func(x api.Planned) bool { return x.Offer.ID == o.ID }) {
			if fit := models.Fits(room, o, p.Ctx, keep); fit.Code != "no" && o.MinBuild <= engineBuild {
				p.Models = append(p.Models, planned(o, fit, len(o.Languages) == 0 || slices.Contains(o.Languages, need.TestLang)))
			}
		}
	}
	for _, f := range a.added(c) {
		if slices.ContainsFunc(p.Models, func(x api.Planned) bool { return x.Offer.ID == f.Offer.ID }) {
			continue
		}
		fit := models.Fits(room, f.Offer, p.Ctx, keep)
		x := planned(f.Offer, fit, true)
		if fit.Code == "no" { // shown, so that the user finds it again, and never started
			x.Removed, x.Fit = true, "spill"
			if card := room.Best(); card == nil {
				x.Fit = "ram"
			} else if card.Kind == hardware.Unified {
				x.Fit = "card"
			}
		}
		p.Models = append(p.Models, x)
	}
	choose(p.Models, need.Formula, c.Keep)

	fetch := 0
	var first *models.Offer
	for i := range p.Models {
		if x := &p.Models[i]; !x.Removed && !x.Spare && !x.OnDisk {
			fetch += a.toFetch(x.Offer, files)
			if first == nil {
				first = &x.Offer
			}
		}
	}
	order := a.variants(room)
	if need.Processor {
		order = []string{string(engine.CPU)}
	}
	if len(order) > 0 {
		fetch += int(engine.ToDownload(a.dir, engine.Variant(order[0])) >> 20)
	}
	p.Room.NeedMiB = fetch
	bps, offline := a.network(ctx, first)
	for i := range p.Models {
		if x := &p.Models[i]; x.OnDisk {
			x.DownloadS = 0
		} else if bps > 0 {
			x.DownloadS = int(float64(a.toFetch(x.Offer, files)) * (1 << 20) / float64(bps))
		}
	}

	p.Formulas = estimates(need, p.Ctx, picks, p.Models, m)
	problem := func(code string, kv ...any) { p.Problems = append(p.Problems, *fault.New(code, nil, kv...)) }
	for _, f := range []*fault.Fault{engine.CheckGlibc(engine.CPU), engine.CheckMac()} {
		if f != nil {
			p.Problems = append(p.Problems, *f)
		}
	}
	kept := slices.ContainsFunc(p.Models, func(x api.Planned) bool { return !x.Removed })
	switch {
	case !kept && len(p.Models) == 0 && short < math.MaxInt:
		problem("disk.room", "need_mib", short, "free_mib", m.DiskFreeMiB)
	case !kept && len(p.Models) == 0:
		p.Problems = append(p.Problems, *nothing(list, room, query, need))
	case !kept:
		problem("plan.empty")
	case first != nil && gone(a.settings().Folder):
		problem("disk.gone")
	case fetch > 0 && m.DiskFreeMiB >= 0 && fetch+models.DiskReserveMiB > m.DiskFreeMiB:
		problem("disk.room", "need_mib", fetch+models.DiskReserveMiB, "free_mib", m.DiskFreeMiB)
	}
	if offline && first != nil {
		problem("net.offline")
	}
	return p, nil
}

// nothing says why no model of the list runs, and what would help: a card without the other programs, the processor, shorter
// texts. The two last ones are said only when a model then fits.
func nothing(list []models.Offer, room hardware.Machine, q models.Query, need api.Need) *fault.Fault {
	runs := func(m hardware.Machine, ctx int) bool {
		q := q
		q.Ctx = ctx
		return len(models.Pick(list, m, q)) > 0
	}
	f := fault.New("plan.empty", nil)
	if c := room.Best(); c != nil {
		if c.FreeMiB >= 0 && runs(freed(room), q.Ctx) {
			f = fault.New("card.busy", nil)
			held(f, room, q.Ctx, q.KeepMiB)
		}
		bare := room
		bare.Cards = nil
		if runs(bare, q.Ctx) {
			f.Params["processor"] = true
		}
	}
	need.Length = "messages"
	if ctx := ctxOf(need); ctx < q.Ctx && runs(room, ctx) {
		f.Params["shorter"] = true
	}
	return f
}

// freed is the PC once the other programs have left the cards.
func freed(m hardware.Machine) hardware.Machine {
	m.Cards = slices.Clone(m.Cards)
	for i := range m.Cards {
		m.Cards[i].FreeMiB = -1 // the package models then counts the total, less what a desktop takes
		if m.Cards[i].Kind == hardware.Unified {
			m.RAMFreeMiB = -1 // the same memory
		}
	}
	return m
}

// held says what the other programs hold on the best card, and what it could hold without them.
func held(f *fault.Fault, m hardware.Machine, ctx, keepMiB int) {
	c := m.Best()
	names := []string{}
	for _, p := range m.Programs {
		names = append(names, p.Name)
	}
	used, total := m.Held(*c)
	f.Params["card"], f.Params["used_mib"], f.Params["total_mib"], f.Params["programs"] = c.Name, used, total, names[:min(len(names), 3)]
	f.Params["fits_mib"], _ = models.FitsMiB(freed(m), ctx, keepMiB)
}

// choose marks what the formula leaves out. Express tries the first model, or those that the user picked; the next ones, up to
// three in all, are spares.
func choose(list []api.Planned, formula string, keep map[string]bool) {
	picked := 0
	for _, x := range list {
		if keep[x.Offer.ID] && !x.Removed {
			picked++
		}
	}
	taken, spares := picked, expressMost-max(picked, 1)
	for i := range list {
		x := &list[i]
		if x.Removed {
			continue
		}
		choice, said := keep[x.Offer.ID]
		switch {
		case said:
			x.Removed = !choice
		case formula != "express":
		case taken < most["express"]:
			taken++
		case spares > 0:
			x.Spare = true
			spares--
		default:
			x.Removed = true
		}
	}
}

// files gives the paths of every model that is already on this PC, by id.
func (a *App) files(c changes) (map[string][]string, error) {
	out := map[string][]string{}
	a.mu.Lock()
	for _, f := range a.found {
		out[f.Offer.ID] = f.Paths
	}
	a.mu.Unlock()
	owned, err := a.owned()
	if err != nil {
		return nil, err
	}
	for _, o := range a.offers {
		var paths []string
		for _, f := range o.Files {
			i := slices.IndexFunc(owned[o.ID], func(x storeFile) bool { return x.SHA256 == f.SHA256 })
			if i < 0 {
				break
			}
			paths = append(paths, owned[o.ID][i].Path)
		}
		if len(paths) == len(o.Files) {
			out[o.ID] = paths
		}
	}
	for _, f := range a.added(c) {
		if _, there := out[f.Offer.ID]; !there {
			out[f.Offer.ID] = f.Paths
		}
	}
	for id, paths := range out { // the last reading of the folder may be old
		if slices.ContainsFunc(paths, func(p string) bool { _, err := os.Stat(p); return err != nil }) {
			delete(out, id)
		}
	}
	return out, nil
}

// toFetch is what is left to download of a model, in MiB.
func (a *App) toFetch(o models.Offer, files map[string][]string) int {
	if _, there := files[o.ID]; there || o.Repo == "" {
		return 0
	}
	return int((models.Missing(a.settings().Folder, o) + 1<<20 - 1) >> 20)
}

// network gives the speed of the last download. When it is not known, or when nothing was heard for ten minutes, it is measured
// on the first model to fetch: about three seconds.
func (a *App) network(ctx context.Context, o *models.Offer) (bps int64, offline bool) {
	a.mu.Lock()
	bps, offline = a.bps, a.offline
	fresh := time.Since(a.probed) < 10*time.Minute && !offline
	a.mu.Unlock()
	if o == nil || fresh || a.testing() {
		return bps, offline
	}
	got, err := models.Probe(ctx, *o)
	if ctx.Err() != nil {
		return bps, false
	}
	offline = err != nil && fault.Of(err).Code == "net.offline"
	if err != nil {
		log.Printf("speed of the network: %v", err)
	}
	a.heard(got, offline)
	if got > 0 {
		bps = got
	}
	return bps, offline
}

// heard keeps what is known of the network.
func (a *App) heard(bps int64, offline bool) {
	a.mu.Lock()
	a.probed, a.offline = time.Now(), offline
	if bps > 0 {
		a.bps = bps
	}
	bps = a.bps
	a.mu.Unlock()
	if err := a.store.SetSetting(keySpeed, bps); err != nil {
		log.Printf("speed of the network: %v", err)
	}
}

func (a *App) AddModel(ctx context.Context, path string) (api.Plan, error) {
	f, err := models.Find(path)
	if err != nil {
		why := "unreadable"
		switch {
		case errors.Is(err, models.ErrTruncated):
			why = "truncated"
		case errors.Is(err, models.ErrNotLM):
			why = "text"
		case errors.Is(err, models.ErrNotGGUF):
			why = "model"
		}
		return api.Plan{}, fault.New("path.wrong", withoutPath(err), "why", why)
	}
	need, err := a.need()
	if err != nil {
		return api.Plan{}, a.failed(err)
	}
	if err := a.tooBig(ctx, f.Offer, need); err != nil {
		return api.Plan{}, err
	}
	c := a.changes()
	if !slices.Contains(c.Added, f.Paths[0]) {
		c.Added = append(c.Added, f.Paths[0])
	}
	return a.change(ctx, c, f.Offer.ID, true)
}

// tooBig refuses a model that this PC cannot hold: starting it could freeze the PC.
func (a *App) tooBig(ctx context.Context, o models.Offer, need api.Need) error {
	m := a.machine(ctx, pcAge)
	m.DiskFreeMiB = -1
	if need.Processor {
		m.Cards = nil
	}
	fit := models.Fits(m, o, ctxOf(need), trial.KeepMiB(need, m))
	if fit.Code != "no" {
		return nil
	}
	if m.Best() != nil {
		return fault.New("model.memory", nil, "need_mib", fit.NeedMiB)
	}
	return fault.New("model.ram", nil, "need_mib", fit.NeedMiB)
}

func (a *App) RemoveModel(ctx context.Context, id string) (api.Plan, error) {
	return a.change(ctx, a.changes(), id, false)
}

func (a *App) RestoreModel(ctx context.Context, id string) (api.Plan, error) {
	c := a.changes()
	mine := false
	for _, f := range a.added(c) {
		if f.Offer.ID == id {
			mine = true
			need, err := a.need()
			if err == nil {
				err = a.tooBig(ctx, f.Offer, need)
			}
			if err != nil {
				return api.Plan{}, err
			}
		}
	}
	if mine {
		return a.change(ctx, c, id, true)
	}
	delete(c.Keep, id) // the advice again
	if err := a.store.SetSetting(keyChanges, c); err != nil {
		return api.Plan{}, a.failed(err)
	}
	return a.Plan(ctx)
}

func (a *App) change(ctx context.Context, c changes, id string, keep bool) (api.Plan, error) {
	if c.Keep == nil {
		c.Keep = map[string]bool{}
	}
	c.Keep[id] = keep
	if err := a.store.SetSetting(keyChanges, c); err != nil {
		return api.Plan{}, a.failed(err)
	}
	return a.Plan(ctx)
}

// pace is what a model should do on this PC, before anything is measured.
type pace struct{ load, read, write float64 } // seconds, tokens per second

// appleBandwidth gives the published bandwidth of the memory of each Apple chip, in GB/s: apple.com, and the table of
// https://github.com/ggml-org/llama.cpp/discussions/4167. A chip sold with two bandwidths has the lower one.
var appleBandwidth = map[string]float64{
	"M1": 68, "M1 Pro": 200, "M1 Max": 400, "M1 Ultra": 800,
	"M2": 100, "M2 Pro": 200, "M2 Max": 400, "M2 Ultra": 800,
	"M3": 100, "M3 Pro": 150, "M3 Max": 300, "M3 Ultra": 800,
	"M4": 120, "M4 Pro": 273, "M4 Max": 410,
	"M5": 153, "M5 Pro": 307, "M5 Max": 460, "M5 Ultra": 1228,
	"M6": 153,
}

// applePace gives what a Mac really draws from its memory to write, in GiB/s, and the tokens it reads for one written. In the
// table above, a 7B Q4_0 (3.56 GiB) is written at about half of the bandwidth or more, except by the Ultra chips, which begin at
// 267 GiB/s. The chips read 6.5 tokens for one written at the least.
func applePace(m hardware.Machine) (bandwidth, reading float64) {
	name := strings.TrimPrefix(m.CPU, "Apple ")
	published, known := appleBandwidth[name]
	switch {
	case !known:
		published = 60 // under every chip of the table: too long an estimate is better than too short a one
	case m.FastCores >= 12 && name == "M3 Max": // the whole chip, with its 12 performance cores, has the higher one
		published = 400
	case m.FastCores >= 12 && name == "M4 Max":
		published = 546
	}
	return min(published/2, 260), 6.5
}

// paceOf divides the bandwidth of the memory by what the model reads for each word. The bandwidths are those of common PCs: an
// estimate, replaced by the measures as soon as the trial has some.
func paceOf(o models.Offer, fit string, m hardware.Machine) pace {
	gib := math.Max(float64(o.WeightsMiB())/1024, 0.1)
	active := gib
	if o.Experts {
		active = 0.3 + gib/5
	}
	bandwidth, reading, load := 200.0, 25.0, 4+gib*1.5 // GiB/s, tokens read for one written, seconds
	switch fit {
	case "spill":
		bandwidth, reading = 45, 12
	case "ram":
		bandwidth, reading = 25, 5
	case "card":
		if c := m.Best(); c != nil && c.Kind == hardware.Unified {
			bandwidth, reading = applePace(m)
		}
	}
	write := min(bandwidth/active, 150)
	return pace{load: load, read: write * reading, write: write}
}

// estimates gives the testing time of each formula, for the models it would try. picks: what the list offers, best first.
func estimates(need api.Need, ctx int, picks []models.Choice, shown []api.Planned, m hardware.Machine) []api.Estimate {
	e := choice.Exchanges[need.Need]
	type runner struct {
		pace
		think, switches bool // always thinks; can be asked to
	}
	speeds := func(p pace) float64 {
		return (3*256+2*64)/p.write + float64(4000+e.Read)/p.read
	}
	question := func(r runner) float64 {
		answer := 250.0
		if r.think {
			answer = 1200
		}
		return 500/r.read + answer/r.write
	}
	out := []api.Estimate{}
	for _, formula := range []string{"express", "full", "night"} {
		var rs []runner
		if formula == need.Formula { // what the user kept
			for _, x := range shown {
				if !x.Removed && !x.Spare {
					rs = append(rs, runner{paceOf(x.Offer, x.Fit, m), x.Offer.Thinking == "always", x.Offer.Thinking == "switchable"})
				}
			}
		} else {
			for _, x := range picks[:min(len(picks), most[formula])] {
				rs = append(rs, runner{paceOf(x.Offer, x.Fit.Code, m), x.Offer.Thinking == "always", x.Offer.Thinking == "switchable"})
			}
		}
		if len(rs) == 0 {
			out = append(out, api.Estimate{Formula: formula, TestS: -1})
			continue
		}
		total := 60.0 // the engine is proved first
		for _, r := range rs {
			total += r.load + speeds(r.pace) + 12*question(r)
		}
		if formula != "express" {
			last := rs[:min(2, len(rs))]
			if formula == "full" { // a model whose questions would outlast the formula is put aside, unless there is no other
				quick := slices.DeleteFunc(slices.Clone(rs), func(r runner) bool { return 60*question(r) > 3600 })
				if last = quick[:min(2, len(quick))]; len(last) == 0 {
					last = rs[:1]
				}
			}
			onePass := 0.0
			for _, r := range last {
				total -= 12 * question(r) // they count in the first pass
				onePass += 60*question(r) + r.load
				if ctx >= 32768 {
					total += float64(ctx) / r.read
				}
			}
			total += onePass
			for range 2 {
				if formula == "night" || total < 3600 {
					total += onePass
				}
			}
			if need.Need == measure.Reason && last[0].switches { // measured with its thoughts too
				r := last[0]
				r.think = true
				if one := question(r); formula == "night" {
					total += 3 * 60 * one
				} else if 60*one > 3600 {
					total += 12 * one // stopped after its first questions
				} else {
					total += 60 * one
				}
			}
			if formula == "night" {
				for _, window := range []int{32768, 131072} {
					if window > ctx {
						total += rs[0].load + float64(window)/rs[0].read
					}
				}
			}
		}
		total += 8 * (rs[0].load + 3*256/rs[0].write + float64(e.Read)/rs[0].read) // the settings
		out = append(out, api.Estimate{Formula: formula, TestS: int(total)})
	}
	return out
}

func compareFold(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }
