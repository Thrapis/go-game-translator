package tcoaalxliff

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/extract"
	"github.com/Thrapis/go-game-translator/internal/extract/tcoaaltxt"
	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// Compile writes reviewed XLIFF into the dialogue TXT format using the stock
// source as the template.
func Compile(sourcePath, dir, out string) error {
	return CompileContext(context.Background(), sourcePath, dir, out)
}

// CompileContext is Compile with optional progress reporting.
func CompileContext(ctx context.Context, sourcePath, dir, out string) error {
	return CompileWithIdentity(ctx, sourcePath, out, dir, out)
}

// CompileWithIdentity builds dialogue TXT using identity for the mod's
// language, credits and font settings. Output need not already exist.
func CompileWithIdentity(ctx context.Context, sourcePath, identityPath, dir, out string) error {
	if sourcePath == "" || identityPath == "" || dir == "" || out == "" {
		return fmt.Errorf("compile requires source and identity TXT files, an XLIFF directory and an output path")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	source, err := os.Open(sourcePath)
	if err != nil {
		return err
	}
	defer source.Close()
	format, err := extract.Get("tcoaal-txt")
	if err != nil {
		return err
	}
	lines, settings, err := format.Extract(source, "")
	if err != nil {
		return err
	}
	entries := settings.Extra.(*tcoaaltxt.Doc).Entries()
	mod, err := load(identityPath)
	if err != nil {
		return err
	}
	identity := make(map[string]string)
	for _, entry := range mod.Entries() {
		if skipped[entry.Section] {
			identity[entry.Tag] = entry.Value
		}
	}
	for _, entry := range entries {
		if value, ok := identity[entry.Tag]; skipped[entry.Section] && ok {
			lines[entry.Index].Value = value
		}
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.xlf"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no .xlf files in %s", dir)
	}
	seen := make(map[int]bool)
	count := 0
	phase := progress.Start(ctx, progress.Convert, "dialogue", progress.Files, len(files))
	for _, path := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := applyXLIFF(path, entries, lines, seen)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		count += n
		phase.Advance()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.Finish()
	publish := progress.Start(ctx, progress.Publish, "dialogue", progress.Files, 1)
	stage, err := os.CreateTemp(filepath.Dir(out), ".dialogue-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(stage.Name())
	err = format.Compose(stage, lines, settings, "")
	closeErr := stage.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := publish.Step(os.Rename(stage.Name(), out)); err != nil {
		return err
	}
	publish.Finish()
	fmt.Printf("applied %d Belarusian targets -> %s\n", count, out)
	return nil
}

func applyXLIFF(path string, entries []tcoaaltxt.Entry, lines []extract.DataLine, seen map[int]bool) (int, error) {
	input, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer input.Close()
	f, problems, err := xliff.Read(input)
	if err != nil {
		return 0, err
	}
	if len(problems) != 0 {
		return 0, fmt.Errorf("invalid placeholders: %v", problems[0])
	}
	if f.SourceLang != "en" || f.TargetLang != "be" || filepath.Base(path) != fileName(f.Original) {
		return 0, fmt.Errorf("expected an English–Belarusian XLIFF file matching its section name")
	}
	count := 0
	for _, unit := range f.Units {
		i, err := strconv.Atoi(unit.ID)
		if err != nil || i < 0 || i >= len(entries) || seen[i] || skipped[f.Original] ||
			entries[i].Section != f.Original || entries[i].Value != xliff.Plain(unit.Source) {
			return 0, fmt.Errorf("unit %q is duplicated or does not match the English dialogue template", unit.ID)
		}
		seen[i] = true
		value := xliff.Plain(unit.Target)
		if strings.TrimSpace(value) == "" {
			continue
		}
		if strings.ContainsAny(value, "\r\n") {
			return 0, fmt.Errorf("unit %q contains a line break; each unit occupies one TXT row", unit.ID)
		}
		lines[i].Value = value
		count++
	}
	return count, nil
}
