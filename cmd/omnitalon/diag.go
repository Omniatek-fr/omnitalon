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
	"syscall"

	"github.com/Omniatek-fr/omnitalon/internal/app"
	"github.com/Omniatek-fr/omnitalon/internal/instance"
	"github.com/Omniatek-fr/omnitalon/internal/report"
	"github.com/Omniatek-fr/omnitalon/internal/share"
)

// runDiag writes what the program can read of the cards, for a user to send back. The names of the user and of the PC, the
// personal folder, serial numbers and the names of the user's programs are masked.
func runDiag(args []string) int {
	flags := flag.NewFlagSet("diag", flag.ContinueOnError)
	out := flags.String("out", "", say("fichier à écrire ; sans lui, le texte s'affiche", "file to write; without it, the text is shown"))
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprintln(os.Stderr, "usage: omnitalon diag [--out FILE]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := instance.DataDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	mask := share.Here()
	mask.Data = dir
	text := mask.Mask(report.Diag(ctx, dir, version))
	if *out == "" {
		fmt.Print(text)
		return 0
	}
	if err := os.WriteFile(*out, []byte(text), 0o600); err != nil {
		fmt.Fprintln(os.Stderr, say("écriture du diagnostic :", "writing the report:"), err)
		return 1
	}
	fmt.Println(say("Diagnostic écrit :", "Report written:"), *out)
	return 0
}

// runReport writes the diagnostic file. It takes no lock: it works while the interface is open, and when it does not open.
func runReport(args []string) int {
	flags := flag.NewFlagSet("report", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	out := flags.String("out", "", "")
	data := flags.String("data", "", "")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Print(helpText())
			return 0
		}
		tellError(say("usage : omnitalon report [--out FICHIER] [--data DOSSIER]", "usage: omnitalon report [--out FILE] [--data FOLDER]"))
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := dataFolder(*data)
	if err != nil {
		return fail(err)
	}
	log.SetOutput(io.Discard) // what goes wrong is in the file
	fmt.Println(say("Lecture du PC et des journaux, une minute au plus…", "Reading the PC and the logs, a minute at most…"))
	text := app.Report(ctx, dir, version)
	if ctx.Err() != nil {
		return 1
	}
	path := *out
	if path == "" {
		path, err = report.Save(text)
	} else if err = report.Write(path, text); err == nil {
		if whole, err := filepath.Abs(path); err == nil {
			path = whole
		}
	}
	if err != nil {
		tellError(say("Le fichier de diagnostic ne peut pas être écrit : ", "The diagnostic file cannot be written: ") + err.Error())
		return 1
	}
	fmt.Println(say("Fichier de diagnostic écrit. Relis-le, puis envoie-le à la personne qui t'a proposé Omnitalon :",
		"Diagnostic file written. Read it, then send it to the person who told you about Omnitalon:"))
	fmt.Println(path)
	return 0
}
