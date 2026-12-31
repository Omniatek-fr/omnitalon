package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/app"
	"github.com/Omniatek-fr/omnitalon/internal/fault"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/launch"
	"github.com/Omniatek-fr/omnitalon/internal/report"
	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/trial/demo"
)

// program is what the interface serves: the real one, or the demo.
type program interface {
	server.Core
	Busy() bool
	Close() error
}

// dataFolder is the one asked, or the usual one.
func dataFolder(asked string) (string, error) {
	if asked == "" {
		return instance.DataDir()
	}
	return filepath.Abs(asked)
}

// explain is the text of an error for the terminal: the sentence of the interface, and the detail when there is only that.
func explain(err error) string {
	f := fault.Of(err)
	switch f.Code {
	case "instance.running":
		return say("Omnitalon tourne déjà, peut-être un essai dans un autre terminal. Attends sa fin ou arrête-le, puis réessaie.", "Omnitalon is already running, maybe a trial in another terminal. Wait for its end or stop it, then try again.")
	case "internal":
		return texts().Fault(f) + "\n" + say("Détail : ", "Detail: ") + err.Error()
	}
	return texts().Fault(f)
}

func fail(err error) int {
	tellError(explain(err))
	log.Print(err)
	return 1
}

// failReport is fail where no page can give the diagnostic file.
func failReport(err error) int {
	tellError(explain(err) + "\n" + say("Pour aider à corriger : « omnitalon report » écrit un fichier de diagnostic à envoyer.", "To help fix it: \"omnitalon report\" writes a diagnostic file to send."))
	log.Print(err)
	return 1
}

// runInterface serves the interface until the user stops it, or until nothing has used it for ten minutes. command is "launch"
// to launch the model of a trial at once: this is what the shortcuts of the desktop do.
func runInterface(command string, args []string) int {
	fs := flag.NewFlagSet("omnitalon", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	isDemo := fs.Bool("demo", false, "")
	port := fs.Int("port", 0, "")
	quiet := fs.Bool("no-browser", false, "")
	data := fs.String("data", "", "")
	trialID := int64(-1)
	if command == "launch" {
		fs.Int64Var(&trialID, "trial", -1, "")
	}
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(helpText())
		return 0
	}
	if err != nil || fs.NArg() > 0 || *port < 0 || *port > 65535 || command == "launch" && (trialID < 0 || *isDemo) {
		tellError(helpText())
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	page := ""
	if command == "launch" {
		page = "&p=/answer"
		if trialID > 0 {
			page += "?id=" + strconv.FormatInt(trialID, 10)
		}
	}
	show := func(s instance.State) {
		url := s.URL() + page
		if !*quiet {
			if err := instance.OpenBrowser(url); err == nil {
				fmt.Println(say("Omnitalon est ouvert dans le navigateur. Ctrl-C l'arrête.", "Omnitalon is open in the browser. Ctrl-C stops it."))
				return
			}
		}
		fmt.Println(say("Ouvre cette adresse dans le navigateur de ce PC :", "Open this address in the browser of this PC:"))
		fmt.Println(url)
	}

	var core program
	publish := func(address, token string) error { return nil }
	var state instance.State
	if *isDemo {
		d, err := app.OpenDemo(version, demo.Pace)
		if err != nil {
			return fail(err)
		}
		core = d
		report.LogTo(d.Dir(), version, args, false)
	} else {
		dir, err := dataFolder(*data)
		if err != nil {
			return fail(err)
		}
		lock, running, err := instance.Acquire(ctx, dir)
		if err != nil {
			return fail(err)
		}
		if lock == nil {
			if command == "launch" {
				if running, err = instance.Launch(ctx, dir, trialID); err != nil {
					log.Print(err) // the page tells why
				}
			}
			show(running)
			return 0
		}
		defer lock.Release() // the very last thing
		report.LogTo(dir, version, append([]string{command}, args...), true)
		if core, err = app.Open(dir, version); err != nil {
			return failReport(err)
		}
		publish = func(address, token string) error { return lock.Publish(instance.State{Address: address, Token: token}) }
	}
	defer func() {
		log.Print("the program ends")
		if err := core.Close(); err != nil {
			log.Printf("end: %v", err)
		}
	}()

	srv, err := server.New(core, *port, func(address, token string) error {
		if err := publish(address, token); err != nil {
			return err
		}
		state = instance.State{Address: address, Token: token} // read below, before any page can ask for the next one
		return nil
	})
	if err != nil {
		return failReport(err)
	}
	first := state
	if command == "launch" {
		go core.Launch(ctx, trialID) // the page tells why it fails, and the log too
	}
	show(first)
	alive, end := context.WithCancel(ctx)
	defer end()
	go func() {
		if instance.WaitIdle(alive, func() bool { return srv.Open() || core.Busy() }) {
			log.Print("nothing used the program for ten minutes")
			end()
		}
	}()
	if err := srv.Run(alive); err != nil {
		return fail(err)
	}
	return 0
}

func runStop(args []string) int {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	data := fs.String("data", "", "folder of the program")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return 2
	}
	dir, err := dataFolder(*data)
	if err != nil {
		return fail(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second) // the engine may take 20 s to end
	defer cancel()
	if err := instance.Stop(ctx, dir); err != nil {
		return fail(err)
	}
	return 0
}

// runUninstall removes what the program created. A program that runs is stopped first.
func runUninstall(args []string) int {
	data := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "--data" && i+1 < len(args) {
			i++
			data = args[i]
			continue
		}
		rest = append(rest, args[i])
	}
	dir, err := dataFolder(data)
	if err != nil {
		return fail(err)
	}
	var lock *instance.Lock
	code := launch.Uninstall(rest, os.Stdout, func() (launch.Plan, error) {
		if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
			return launch.Plan{Data: dir, Folder: filepath.Join(dir, "models")}, nil
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := instance.Stop(ctx, dir); err != nil {
			return launch.Plan{}, err
		}
		if lock, _, err = instance.Acquire(ctx, dir); err != nil {
			return launch.Plan{}, err
		}
		if lock == nil {
			return launch.Plan{}, fault.New("instance.running", nil)
		}
		if err := instance.PurgeCaches(dir, ""); err != nil {
			return launch.Plan{}, err
		}
		return app.UninstallPlan(dir)
	})
	if lock != nil {
		lock.Release()
		for _, name := range []string{"cache", "models", "instance.lock", ""} { // folders go only when they are empty
			os.Remove(filepath.Join(dir, name))
		}
	}
	return code
}
