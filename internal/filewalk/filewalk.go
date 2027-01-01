// Package filewalk visits files in lexical order, optionally planning a
// progress total from their paths before opening any file contents.
package filewalk

import (
	"context"
	"io/fs"
	"path/filepath"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// Walk visits non-directory paths relative to root.
func Walk(root string, visit func(rel string) error) error {
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		return visit(rel)
	})
}

// Process visits matching files. Without an observer it streams paths; with
// an observer it snapshots the matching paths for a fixed total. The caller
// advances the tracker after each successful file and finishes it after any
// final checks. A nil match selects all files.
func Process(ctx context.Context, root string, phase progress.Phase, detail string, match func(string) bool, visit func(string, *progress.Tracker) error) (progress.Tracker, error) {
	var tracker progress.Tracker
	if err := ctx.Err(); err != nil {
		return tracker, err
	}
	if !progress.Observed(ctx) {
		err := Walk(root, func(rel string) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if match != nil && !match(rel) {
				return nil
			}
			return visit(rel, &tracker)
		})
		if err != nil {
			return tracker, err
		}
		return tracker, ctx.Err()
	}

	var paths []string
	err := Walk(root, func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if match == nil || match(rel) {
			paths = append(paths, rel)
		}
		return nil
	})
	if err != nil {
		return tracker, err
	}
	if len(paths) == 0 {
		return tracker, ctx.Err()
	}
	tracker = progress.Start(ctx, phase, detail, progress.Files, len(paths))
	for _, rel := range paths {
		if err := ctx.Err(); err != nil {
			return tracker, err
		}
		if err := visit(rel, &tracker); err != nil {
			return tracker, err
		}
	}
	return tracker, ctx.Err()
}
