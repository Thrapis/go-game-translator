// Package gametranslator runs the configured, markup-aware translation pipeline.
package gametranslator

import (
	"context"
	"log/slog"

	"github.com/Thrapis/go-game-translator/internal/app"
	lingvanexsrv "github.com/Thrapis/go-game-translator/internal/backend/lingvanex"
	"github.com/Thrapis/go-game-translator/internal/config"
	_ "github.com/Thrapis/go-game-translator/internal/plugins" // register games, formats and backends
)

// Job is a translation job configured by YAML.
type Job struct{ cfg *config.Config }

// Load reads the same YAML config accepted by the standalone command.
func Load(path string) (*Job, error) {
	cfg, err := config.Load(path)
	if err != nil {
		return nil, err
	}
	return &Job{cfg: cfg}, nil
}

// LogLevel returns the configured log level for callers that set up a logger.
func (j *Job) LogLevel() string { return j.cfg.LogLevel }

// RunError identifies the stage that failed and wraps the underlying error.
type RunError struct {
	Stage string
	Err   error
}

func (e *RunError) Error() string { return e.Stage + ": " + e.Err.Error() }
func (e *RunError) Unwrap() error { return e.Err }

// Run translates the configured files and handles any configured local
// backend process for this job. Pass nil to discard logs.
func (j *Job) Run(ctx context.Context, log *slog.Logger) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	server := lingvanexsrv.New(j.cfg.Lingvanex, log)
	if err := server.Start(ctx); err != nil {
		return &RunError{Stage: "startup failed", Err: err}
	}
	defer func() {
		if err := server.Stop(); err != nil {
			log.Error("lingvanex stop failed", "error", err)
		}
	}()
	application, err := app.New(j.cfg, log)
	if err != nil {
		return &RunError{Stage: "configuration error", Err: err}
	}
	if err := application.Run(ctx); err != nil {
		return &RunError{Stage: "run failed", Err: err}
	}
	return nil
}
