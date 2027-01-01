package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/api"
	"github.com/Omniatek-fr/omnitalon/internal/app"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/report"
	"github.com/Omniatek-fr/omnitalon/internal/words"
)

func tryHelp() string {
	return say(`omnitalon try --need chat|documents|code|tools|reason [options]
Un essai dans le terminal. Ctrl-C le met en pause, la même commande le reprend. Le résultat s'ouvre aussi dans l'interface.

  --length messages|pages|huge       longueur des textes (messages)
  --priority fast|balanced|quality   ce qui compte le plus (balanced)
  --formula express|full|night       express : un modèle, ou les suivants s'il ne convient pas (défaut)
  --shared [--keep GO]               le PC sert à autre chose pendant l'essai : GO entiers de mémoire laissés aux autres
                                     programmes (sans --keep : 2 Go de la carte, un huitième de la mémoire d'un Mac, un
                                     quart de celle d'un PC sans carte)
  --lang fr|en                       langue des questions
  --model ID ou FICHIER.gguf         seulement ce modèle ; peut être répété
  --json FICHIER                     écrit la réponse et ses mesures
  --new                              abandonne l'essai ouvert et en commence un autre
  --data DOSSIER                     garde tout dans ce dossier
  --questions-only --model M --lang L --json FICHIER [--need N] [--ctx N] [--think]
                                     pour les auteurs de questions : pose à un modèle toutes les questions, une fois
`, `omnitalon try --need chat|documents|code|tools|reason [options]
A trial in the terminal. Ctrl-C pauses it, the same command resumes it. The result opens in the interface too.

  --length messages|pages|huge       length of the texts (messages)
  --priority fast|balanced|quality   what matters most (balanced)
  --formula express|full|night       express: one model, or the next ones if it does not suit (default)
  --shared [--keep GB]               the PC is used for something else meanwhile: whole GB of memory left to the other
                                     programs (without --keep: 2 GB of the card, an eighth of the memory of a Mac, a
                                     quarter of the one of a PC without a card)
  --lang fr|en                       language of the questions
  --model ID or FILE.gguf            only this model; may be repeated
  --json FILE                        writes the answer and its measures
  --new                              gives up the open trial and starts another one
  --data FOLDER                      keeps everything in this folder
  --questions-only --model M --lang L --json FILE [--need N] [--ctx N] [--think]
                                     for the authors of questions: asks a model every question, once
`)
}

func runTry(args []string) int {
	fs := flag.NewFlagSet("try", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var need api.Need
	var only []string
	fs.StringVar(&need.Need, "need", "", "")
	fs.StringVar(&need.Length, "length", "messages", "")
	fs.StringVar(&need.Priority, "priority", "balanced", "")
	fs.StringVar(&need.Formula, "formula", "express", "")
	fs.StringVar(&need.TestLang, "lang", say("fr", "en"), "")
	fs.BoolVar(&need.Shared, "shared", false, "")
	keep := fs.Int("keep", 0, "")
	fs.Func("model", "", func(s string) error { only = append(only, s); return nil })
	result := fs.String("json", "", "")
	fresh := fs.Bool("new", false, "")
	data := fs.String("data", "", "")
	calibrate := fs.Bool("questions-only", false, "")
	ctxTokens := fs.Int("ctx", 32768, "")
	think := fs.Bool("think", false, "")
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(tryHelp())
		return 0
	}
	known := func(value string, words ...string) bool { return slices.Contains(words, value) }
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "keep" })
	need.KeepMiB = *keep << 10
	wrong := err != nil || given && (!need.Shared || *keep < 1 || *keep > 1<<20) || fs.NArg() > 0 || !known(need.Length, "messages", "pages", "huge") || !known(need.Priority, "fast", "balanced", "quality") ||
		!known(need.Formula, "express", "full", "night") || !known(need.TestLang, "fr", "en") ||
		!known(need.Need, "chat", "documents", "code", "tools", "reason") && !(*calibrate && need.Need == "") ||
		*calibrate && (len(only) != 1 || *result == "" || *ctxTokens < 4096)
	if wrong {
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
		fmt.Fprint(os.Stderr, tryHelp())
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := dataFolder(*data)
	if err != nil {
		return fail(err)
	}
	lock, _, err := instance.Acquire(ctx, dir)
	if err != nil {
		return fail(err)
	}
	if lock == nil {
		tellError(say("Omnitalon est déjà ouvert : arrête-le d'abord avec « omnitalon stop ».", "Omnitalon is already open: stop it first with \"omnitalon stop\"."))
		return 1
	}
	defer lock.Release()
	report.LogTo(dir, version, append([]string{"try"}, args...), true)
	a, err := app.Open(dir, version)
	if err != nil {
		return failReport(err)
	}
	defer log.Print("the program ends")
	defer a.Close()
	tell := func(text string) { fmt.Println(time.Now().Format("15:04:05"), text) }

	if *calibrate {
		c, err := a.Calibrate(ctx, only[0], need.Need, need.TestLang, *ctxTokens, *think, *result, func(text string) { log.Print(text); tell(text) })
		if err != nil {
			if ctx.Err() != nil {
				fmt.Println(say("Arrêté. La même commande reprend où elle en était.", "Stopped. The same command goes on from there."))
				return 1
			}
			return fail(err)
		}
		right := map[string][2]int{}
		for _, q := range c.Questions {
			n := right[q.Level]
			if n[1]++; q.State == "passed" {
				n[0]++
			}
			right[q.Level] = n
		}
		for _, level := range []string{"easy", "medium", "hard"} {
			fmt.Printf("%-7s %d/%d\n", level, right[level][0], right[level][1])
		}
		return 0
	}
	return follow(ctx, a, need, only, *fresh, *result, tell)
}

// follow starts or resumes the trial, and tells its progress until it ends.
func follow(ctx context.Context, a *app.App, need api.Need, only []string, fresh bool, result string, tell func(string)) int {
	run, err := a.Run(ctx)
	if err != nil {
		return fail(err)
	}
	if run.State == "paused" && fresh {
		if run, err = a.AbandonRun(ctx); err != nil {
			return fail(err)
		}
	}
	w := texts()
	watcher := &teller{tell: tell, name: a.ModelName, end: make(chan api.Run, 1)}
	if run.State == "paused" {
		if need.Shared && need.KeepMiB == 0 {
			need.KeepMiB = run.Need.KeepMiB // not asked: the one that the trial has
		}
		if run.Need != need {
			tellError(say("Un autre essai est en pause. Reprends-le avec les mêmes options, ou ajoute --new pour l'abandonner.", "Another trial is paused. Resume it with its own options, or add --new to give it up."))
			return 1
		}
		tell(say("Reprise de l'essai", "Resuming the trial"))
		defer a.Subscribe(watcher)()
		_, err = a.ResumeRun(ctx)
	} else {
		if r := a.KeepRange(ctx); need.KeepMiB > 0 && (need.KeepMiB < r.Least || need.KeepMiB > r.Most) {
			tellError(say(fmt.Sprintf("Ici, --keep va de %d à %d.", r.Least>>10, r.Most>>10), fmt.Sprintf("Here, --keep goes from %d to %d.", r.Least>>10, r.Most>>10)))
			return 1
		}
		if _, err := a.SetNeed(ctx, need); err != nil {
			return fail(err)
		}
		if len(only) > 0 {
			if err := a.Only(only); err != nil {
				return fail(err)
			}
		}
		plan, err := a.Plan(ctx)
		if err != nil {
			return fail(err)
		}
		if need.Shared {
			k, err := a.Keep(ctx, need)
			if err != nil {
				return fail(err)
			}
			tell(w.T("need.keep."+k.Where, words.Params{"x": w.Size(cmp.Or(need.KeepMiB, k.AdvisedMiB))}))
		}
		for _, m := range plan.Models {
			if m.Removed {
				continue
			}
			line := []string{strings.TrimSpace(m.Offer.Name + " " + m.Offer.Quant), w.Size(int(m.Offer.DownloadBytes() >> 20)), w.T("plan.fit."+m.Fit, nil)}
			if m.Spare {
				line = append(line, w.T("plan.spare.d", nil))
			}
			tell(strings.Join(line, ", "))
			if !m.Offer.License.Free {
				tell("  " + w.T("plan.licence", words.Params{"x": m.Offer.License.URL}))
			}
		}
		for _, e := range plan.Formulas {
			if e.Formula == need.Formula && e.TestS > 0 {
				tell(say("Essais : ", "Trials: ") + w.T("common.about", words.Params{"x": w.Dur(float64(e.TestS))}))
			}
		}
		defer a.Subscribe(watcher)()
		if _, err = a.StartRun(ctx); err != nil {
			return fail(err)
		}
	}
	if err != nil {
		return fail(err)
	}
	var last api.Run
	select {
	case last = <-watcher.end:
	case <-ctx.Done():
		a.StopRun(context.Background())
		fmt.Println(say("En pause. La même commande reprend l'essai.", "Paused. The same command resumes the trial."))
		return 1
	}
	if last.State != "done" {
		if last.Fault == nil {
			last.Fault = fault.New("internal", errors.New("the trial was stopped"))
		}
		return failReport(last.Fault)
	}
	answer, err := a.Answer(ctx, last.ID)
	if err != nil {
		return fail(err)
	}
	fmt.Print("\n", conclusion(w, answer))
	if result != "" {
		details, err := a.Details(ctx, last.ID)
		if err != nil {
			return fail(err)
		}
		b, err := json.MarshalIndent(details, "", "  ")
		if err == nil {
			err = os.WriteFile(result, append(b, '\n'), 0o644)
		}
		if err != nil {
			return fail(err)
		}
	}
	return 0
}

// conclusion writes the answer as its screen does.
func conclusion(w *words.Words, a api.Answer) string {
	best := a.Winner
	lines := []string{w.T("answer.title", words.Params{"need": w.T("need.for."+a.Need.Need, nil), "model": strings.TrimSpace(best.Name + " " + best.Quant)}),
		w.T("answer.where."+best.Where, words.Params{"engine": a.Engine})}
	for _, n := range a.Notes {
		if n.Code == "quality.poor" { // before the figures, which would look like a recommendation
			lines = append(lines, "! "+w.Fault(&n))
		}
	}
	if a.Below {
		lines = append(lines, w.T("answer.below", words.Params{"x": w.Pct(a.Threshold)}))
	}
	if a.AllSlow {
		lines = append(lines, w.T("answer.allSlow", nil))
	}
	tps := func(x float64) string { return w.T("unit.tps", words.Params{"x": w.Num(x, 1)}) }
	measured := func(name, value string) { lines = append(lines, "  "+w.T(name, nil)+say(" : ", ": ")+value) }
	measured("answer.speed", w.T("answer.speed.v", words.Params{"x": w.Dur(best.TimeS)}))
	measured("details.read", tps(best.ReadTPS))
	measured("details.write", tps(best.WriteTPS))
	measured("details.first", w.Dur(best.TTFTS))
	switch {
	case best.Score >= 0:
		measured("answer.quality", w.Pct(best.Score)+", "+w.T("answer.quality.hint", words.Params{"a": w.Pct(best.Lo), "b": w.Pct(best.Hi), "n": best.Asked}))
	case best.First != nil:
		p := words.Params{"right": best.First.Right, "asked": best.First.Asked}
		measured("answer.quality", w.T("answer.first", p)+", "+w.T("answer.first.hint", p))
	default:
		measured("answer.quality", w.T("answer.quality.none.hint", nil))
	}
	measured("details.cond.settings", w.Settings(best.Settings))
	if a.Need.Shared {
		measured("need.keep", w.Size(a.Need.KeepMiB))
	}
	gain := w.T("answer.gain.untried", nil)
	if a.GainPct > 0 {
		gain = w.T("answer.gain", words.Params{"x": w.Pct(a.GainPct / 100)})
	} else if a.Tuned {
		gain = w.T("answer.gain.none", nil)
	}
	measured("details.gain", gain)
	for _, r := range a.Others {
		if r.Out != nil {
			lines = append(lines, r.Name+say(" : ", ": ")+w.Fault(r.Out))
		}
	}
	for _, n := range a.Notes {
		if n.Code != "quality.poor" {
			lines = append(lines, w.Fault(&n))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}

// teller writes a line for each change worth reading.
type teller struct {
	tell func(string)
	name func(id string) string
	end  chan api.Run // the last state

	mu       sync.Mutex
	line     string
	download time.Time
}

func (t *teller) SendRun(r api.Run) {
	t.mu.Lock()
	defer t.mu.Unlock()
	switch r.State {
	case "running":
		w := texts()
		name := w.T("live.engine", nil)
		if r.Model != "" {
			name = t.name(r.Model)
		}
		line := w.T("run.title."+r.Phase, words.Params{"x": name})
		if r.Phase == "tune" {
			line += ", " + w.Settings(r.Setting)
		}
		if r.Total > 0 && !slices.Contains([]string{"engine", "download", "done"}, r.Phase) {
			line += ", " + w.T("run.stepOf", words.Params{"a": min(r.Done+1, r.Total), "b": r.Total})
		}
		if line == t.line {
			return
		}
		t.line = line
		if r.LeftS >= 0 && r.Phase != "done" {
			line += ", " + w.T("run.left", words.Params{"x": w.T("common.about", words.Params{"x": w.Dur(max(60, float64(r.LeftS)))})})
		}
		t.tell(line)
	case "done", "failed", "paused":
		select {
		case t.end <- r:
		default:
		}
	}
}

func (t *teller) SendLive(l api.Live) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if d := l.Download; d != nil && time.Since(t.download) > 5*time.Second {
		t.download = time.Now()
		w := texts()
		line := "  " + w.T("live.download", words.Params{"a": w.Size(int(d.Done >> 20)), "b": w.Size(int(d.Total >> 20))})
		if d.BPS > 0 {
			line += ", " + w.Num(d.BPS/1e6, 0) + say(" Mo/s", " MB/s")
		}
		t.tell(line)
	}
}

func (t *teller) SendNotice(f fault.Fault) { t.tell(texts().Fault(&f)) }
