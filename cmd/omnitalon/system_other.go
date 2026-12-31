//go:build !windows && !darwin

package main

import (
	"cmp"
	"fmt"
	"os"
)

func french() bool {
	return isFrench(cmp.Or(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG")))
}

func tellError(text string) { fmt.Fprintln(os.Stderr, text) }
