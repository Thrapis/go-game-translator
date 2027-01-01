// Command gametranslator machine-translates a game's localization files. All
// behaviour comes from a YAML config file:
//
//	gametranslator -config path/to/config.yaml
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/Thrapis/go-game-translator/pkg/gametranslator"
)

func main() { os.Exit(run()) }

func run() int {
	cfgPath := flag.String("config", "", "path to the YAML config file (required)")
	flag.Parse()

	if *cfgPath == "" {
		fmt.Fprintln(os.Stderr, "usage: gametranslator -config <path>")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	job, err := gametranslator.Load(*cfgPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	log := newLogger(job.LogLevel())
	if err := job.Run(ctx, log); err != nil {
		var failure *gametranslator.RunError
		if errors.As(err, &failure) && failure.Stage == "run failed" && errors.Is(err, context.Canceled) {
			log.Warn("interrupted; partial output left on disk")
			return 130
		}
		if failure != nil {
			log.Error(failure.Stage, "error", failure.Err)
		} else {
			log.Error("run failed", "error", err)
		}
		return 1
	}

	log.Info("done")
	return 0
}
