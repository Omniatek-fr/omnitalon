// Command demo serves the interface with invented data, to work on it and to test it in a browser: no engine, no download.
//
//	go run ./tools/demo [-scene fresh|done|nocard] [-step 700ms]
//
// Each address it prints opens one page: once used, it prints the next one.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/Omniatek-fr/omnitalon/internal/server"
	"github.com/Omniatek-fr/omnitalon/internal/server/servertest"
)

func main() {
	scene := flag.String("scene", servertest.Fresh, "fresh, done or nocard")
	step := flag.Duration("step", 700*time.Millisecond, "time of one step of the trial")
	flag.Parse()
	core := servertest.New(*scene)
	core.Step = *step

	srv, err := server.New(core, 0, func(address, token string) error {
		_, err := fmt.Printf("http://%s/#t=%s\n", address, token)
		return err
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := srv.Run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
