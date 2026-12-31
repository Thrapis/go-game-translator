package deadlockloc

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func runUpdate(args []string) (err error) {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	in := flags.String("in", "", "new Deadlock project directory (required)")
	prev := flags.String("prev", "", "previous en-be-out XLIFF directory (required)")
	out := flags.String("out", "", "new XLIFF directory (default: <in>/xliff/en-be-out)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("update requires -in and -prev")
	}
	return Update(*in, *prev, *out)
}

// Update carries translations from a previous XLIFF tree to the current
// project. An empty out path selects project/xliff/en-be-out.
func Update(in, prev, out string) error {
	return UpdateContext(context.Background(), in, prev, out)
}

// UpdateContext is Update with optional progress reporting.
func UpdateContext(ctx context.Context, in, prev, out string) (err error) {
	if in == "" || prev == "" {
		return errors.New("update requires a project and previous XLIFF directory")
	}
	if out == "" {
		out = filepath.Join(in, "xliff", "en-be-out")
	}
	if err := requireNewOutput(out); err != nil {
		return err
	}
	prior, err := os.ReadDir(prev)
	if err != nil {
		return err
	}
	previous := make(map[string]*xliff.File)
	var invalid int
	for _, entry := range prior {
		ext := strings.ToLower(filepath.Ext(entry.Name()))
		if !entry.Type().IsRegular() || (ext != ".xlf" && ext != ".xliff") {
			continue
		}
		name := filepath.Join(prev, entry.Name())
		file, problems, err := readXLIFF(name)
		if err != nil {
			return err
		}
		key := xliffOriginal(file.Original)
		if key == "" || file.SourceLang != "en" || file.TargetLang != "be" || len(file.Units) == 0 {
			return fmt.Errorf("%s does not contain an English-to-Belarusian XLIFF", name)
		}
		if previous[key] != nil {
			return fmt.Errorf("duplicate XLIFF original %q in %s", file.Original, prev)
		}
		previous[key] = file
		invalid += len(problems)
	}
	if len(previous) == 0 {
		return fmt.Errorf("no previous .xlf files in %s", prev)
	}
	files, stats, err := buildFilesContext(ctx, in, "en", "be")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no English localization groups in %s", in)
	}
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(out))
		}
	}()
	var carried int
	written := make(map[string]bool, len(files))
	phase := progress.Start(ctx, progress.XLIFF, "be", progress.Files, len(files))
	for _, file := range files {
		key := strings.ToLower(file.name)
		if written[key] {
			return fmt.Errorf("duplicate XLIFF output name %q", file.name)
		}
		written[key] = true
		file.x.LooseTargetCodes = false
		for i := range file.x.Units {
			file.x.Units[i].Target, file.x.Units[i].State = nil, ""
		}
		if old := previous[xliffOriginal(file.x.Original)]; old != nil {
			carried += carryDeadlockTranslations(file.x.Units, old.Units)
		}
		var data bytes.Buffer
		if _, err := xliff.Write(&data, file.x); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(out, file.name+".xlf"), data.Bytes(), 0644); err != nil {
			return err
		}
		phase.Advance()
	}
	phase.Finish()
	if invalid != 0 {
		fmt.Fprintf(os.Stderr, "warn: %d previous targets had invalid inline markup and could not be carried\n", invalid)
	}
	fmt.Printf("wrote %d updated XLIFF files: %d carried, %d untranslated -> %s\n", len(files), carried, stats.units-carried, out)
	return nil
}

func xliffOriginal(name string) string {
	return strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
}

func carryDeadlockTranslations(current, previous []xliff.Unit) int {
	old := make(map[string]xliff.Unit, len(previous))
	for _, unit := range previous {
		key := strings.ToLower(unit.ID)
		// Ambiguous duplicate IDs must not decide a target.
		if _, exists := old[key]; exists {
			old[key] = xliff.Unit{}
		} else {
			old[key] = unit
		}
	}
	carried := 0
	for i := range current {
		unit := &current[i]
		prior := old[strings.ToLower(unit.ID)]
		if strings.TrimSpace(xliff.Plain(prior.Target)) != "" && slices.Equal(unit.Source, prior.Source) {
			unit.Target, unit.State = prior.Target, prior.State
			carried++
		}
	}
	return carried
}
