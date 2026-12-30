package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Omniatek-fr/omnitalon/internal/bank"
	"github.com/Omniatek-fr/omnitalon/internal/sandbox"
)

// runBankCheck is for the authors of questions (docs/bank.md). It prints one line per problem.
func runBankCheck(args []string) int {
	var files []string
	fs := flag.NewFlagSet("bank-check", flag.ContinueOnError)
	fs.Func("file", "check this file of questions, and nothing else; may be repeated", func(path string) error {
		files = append(files, path)
		return nil
	})
	counts := fs.Bool("counts", false, "check only the numbers of questions, the lists of the triage and the levels")
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 || *counts && len(files) > 0 {
		fmt.Fprintln(os.Stderr, "usage: omnitalon bank-check [--file internal/bank/data/code-01.toml]... | --counts")
		return 2
	}
	if *counts {
		problems, err := bank.CheckCounts()
		return tellProblems(problems, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config := sandbox.Config{}
	if dir, err := os.UserCacheDir(); err == nil { // without it, each run compiles Python again
		config.CacheDir = filepath.Join(dir, "omnitalon-bank-check")
	}
	box := sandbox.Open(config)
	defer box.Close()
	var report bank.Report
	var err error
	if len(files) > 0 {
		report, err = bank.CheckFiles(ctx, box, files)
	} else {
		report, err = bank.Check(ctx, box)
	}
	code := tellProblems(report.Problems, err)
	fmt.Fprintf(os.Stderr, "%d questions, %d answers scored, %d problems\n", report.Questions, report.Answers, len(report.Problems))
	return code
}

func tellProblems(problems []bank.Problem, err error) int {
	for _, p := range problems {
		fmt.Println(p)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "bank-check:", err)
		return 1
	}
	return min(len(problems), 1)
}
