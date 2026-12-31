// Command omnitalon tests language models on the user's own PC.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/engine"
	"github.com/Omniatek-fr/omnitalon/internal/engine/llamacpp"
	"github.com/Omniatek-fr/omnitalon/internal/engine/proto"
	"github.com/Omniatek-fr/omnitalon/internal/guard"
	"github.com/Omniatek-fr/omnitalon/internal/proof"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// version is set by tools/build.sh.
var version = "dev"

func main() {
	command := ""
	if len(os.Args) > 1 {
		command = os.Args[1]
	}
	switch command {
	case "", "launch":
		if leaveFinder() {
			return
		}
		args := os.Args[1:]
		if command != "" {
			args = args[1:]
		}
		os.Exit(runInterface(command, args))
	case "try":
		os.Exit(runTry(os.Args[2:]))
	case "stop":
		os.Exit(runStop(os.Args[2:]))
	case "uninstall":
		os.Exit(runUninstall(os.Args[2:]))
	case "version", "--version", "-v":
		fmt.Println("omnitalon", version)
	case "help", "--help", "-h", "-help", "/?":
		fmt.Print(helpText())
	case "sandbox-child": // started by the program itself
		os.Exit(sandbox.ChildMain(os.Stdin, os.Stdout))
	case guard.Command: // started by the program itself on macOS, to end the engine and the sandbox if it is killed
		os.Exit(guard.Main())
	case "proof":
		os.Exit(runProof(os.Args[2:]))
	case "diag":
		os.Exit(runDiag(os.Args[2:]))
	case "report":
		os.Exit(runReport(os.Args[2:]))
	case "bank-check": // for the authors of questions
		os.Exit(runBankCheck(os.Args[2:]))
	case "hold-sandbox": // used by the Windows trial to check that the child dies with the program
		os.Exit(holdSandbox(os.Args[2:]))
	case "hold-engine": // used by the Windows trial to check that the engine dies with the program
		os.Exit(holdEngine(os.Args[2:]))
	default:
		if strings.HasPrefix(command, "-") { // options of the interface
			os.Exit(runInterface("", os.Args[1:]))
		}
		fmt.Fprintln(os.Stderr, say("Commande inconnue : ", "Unknown command: ")+command)
		fmt.Fprint(os.Stderr, helpText())
		os.Exit(2)
	}
}

// holdEngine installs the pinned llama.cpp and the tiny model, starts the server, prints "PID <server>" and
// "URL <address>", then waits until it receives Ctrl-C or SIGTERM, or is killed. When it is killed, the server dies with it.
func holdEngine(args []string) int {
	fs := flag.NewFlagSet("hold-engine", flag.ContinueOnError)
	dir := fs.String("dir", "", "dossier d'installation")
	if err := fs.Parse(args); err != nil || *dir == "" {
		fmt.Fprintln(os.Stderr, "usage : omnitalon hold-engine --dir DOSSIER")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	server, model, err := engine.Install(ctx, *dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "installation du moteur :", err)
		return 1
	}
	job := proto.Job{ID: "hold-engine", Engine: proto.Engine{Kind: "llamacpp", ServerPath: server}, Model: proto.Model{Path: model},
		Settings: proto.Settings{Ctx: 128, Parallel: 1}}
	srv, err := llamacpp.Start(ctx, job, filepath.Join(engine.Root(*dir), "server.log"))
	if err != nil {
		fmt.Fprintln(os.Stderr, "démarrage du moteur :", err)
		return 1
	}
	fmt.Println("PID", srv.PID())
	fmt.Println("URL", srv.BaseURL)
	<-ctx.Done()
	if err := srv.Stop(); err != nil {
		fmt.Fprintln(os.Stderr, "arrêt du moteur :", err)
		return 1
	}
	return 0
}

// runProof does every check, prints one line each, and writes the report in JSON and Markdown.
func runProof(args []string) int {
	fs := flag.NewFlagSet("proof", flag.ContinueOnError)
	ref := fs.String("ref", "", "dossier du jeu de référence (non fourni) ; sans lui, les contrôles de notation sont sautés")
	work := fs.String("work", "", "dossier de travail, créé si besoin")
	out := fs.String("out", "", "rapport, nom en .json ; un fichier .md est écrit à côté")
	offline := fs.Bool("offline", false, "ne rien télécharger : le contrôle du moteur est sauté")
	strict := fs.Bool("strict", false, "un fichier neuf dans vos dossiers est un échec ; sinon il est seulement listé, car un autre programme a pu l'écrire")
	if err := fs.Parse(args); err != nil || *work == "" || *out == "" || fs.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage : omnitalon proof --work DOSSIER --out rapport.json [--ref DOSSIER] [--offline] [--strict]")
		return 2
	}
	absolute := func(p string) string {
		if p == "" {
			return ""
		}
		if abs, err := filepath.Abs(p); err == nil {
			return abs
		}
		return p
	}
	if err := proof.CheckOut(absolute(*out)); err != nil { // now, not after the checks
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report := proof.Run(ctx, proof.Options{RefDir: absolute(*ref), WorkDir: absolute(*work), Online: !*offline, Strict: *strict,
		Out: absolute(*out), Version: version, Progress: func(c proof.Check) { fmt.Println(c.Line()) }})
	if err := proof.Write(absolute(*out), report); err != nil {
		fmt.Fprintln(os.Stderr, "écriture du rapport :", err)
		return 1
	}
	return report.ExitCode()
}

// holdSandbox starts the child, gives it a question that never ends (10 minutes allowed), prints "PID <parent>" and
// "CHILD <child>", then waits. The Windows trial kills the parent and checks that the child is gone.
func holdSandbox(args []string) int {
	fs := flag.NewFlagSet("hold-sandbox", flag.ContinueOnError)
	dir := fs.String("dir", "", "dossier du cache compilé")
	if err := fs.Parse(args); err != nil || *dir == "" {
		fmt.Fprintln(os.Stderr, "usage : omnitalon hold-sandbox --dir DOSSIER")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	box := sandbox.Open(sandbox.Config{CacheDir: *dir})
	defer box.Close()
	if res := box.Python(ctx, "pass", "", 5*time.Minute); res.State != sandbox.Passed {
		fmt.Fprintf(os.Stderr, "préparation : état %s : %s\n", res.State, res.Log)
		return 1
	}
	go box.Python(ctx, "while True: pass", "", 10*time.Minute)
	time.Sleep(time.Second) // the loop is running
	fmt.Println("PID", os.Getpid())
	fmt.Println("CHILD", box.ChildPID())
	<-ctx.Done()
	return 0
}
