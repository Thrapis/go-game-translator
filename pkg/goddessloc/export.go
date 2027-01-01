// Package goddessloc exports and rebuilds Drunken Goddess Reflux text assets.
package goddessloc

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

var formatArgument = regexp.MustCompile(`\{[0-9]+\}`)

// Main runs the standalone goddessloc CLI and may exit the process.
func Main() {
	if len(os.Args) > 1 && os.Args[1] == "compile" {
		if err := compileCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	in := flag.String("in", "", "directory of extracted Zen text assets")
	out := flag.String("out", "", "new output directory with one subfolder per language pair")
	prev := flag.String("prev", "", "previous English–Belarusian XLIFF")
	flag.Parse()
	if *in == "" || *out == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := ExportXLIFF(*in, *out, *prev); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// ExportXLIFF exports extracted Zen text assets. Pass a previous en–be XLIFF
// path to carry forward translations whose source is unchanged.
func ExportXLIFF(in, out, previous string) error {
	return ExportXLIFFContext(context.Background(), in, out, previous)
}

// ExportXLIFFContext is ExportXLIFF with optional progress reporting.
func ExportXLIFFContext(ctx context.Context, in, out, previous string) error {
	if in == "" || out == "" {
		return fmt.Errorf("XLIFF export requires an input directory and a new output directory")
	}
	return exportTables(ctx, in, out, previous)
}

func exportTables(ctx context.Context, in, out, prev string) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	prior := make(map[string]xliff.Unit)
	if prev != "" {
		data, err := os.ReadFile(prev)
		if err != nil {
			return err
		}
		doc, problems, err := xliff.Read(bytes.NewReader(data))
		if err != nil {
			return err
		}
		if len(problems) != 0 || doc.SourceLang != "en" || doc.TargetLang != "be" {
			return fmt.Errorf("%s: expected a valid en–be XLIFF", prev)
		}
		for _, unit := range doc.Units {
			if _, duplicate := prior[unit.ID]; duplicate {
				return fmt.Errorf("%s: duplicate ID %q", prev, unit.ID)
			}
			prior[unit.ID] = unit
		}
	}
	files, err := filepath.Glob(filepath.Join(in, textPrefix+"*.uasset"))
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return fmt.Errorf("no text assets found in %s", in)
	}
	docs := []xliff.File{
		{SourceLang: "en", TargetLang: "be"},
		{SourceLang: "en", TargetLang: "ja"},
		{SourceLang: "en", TargetLang: "ru"},
		{SourceLang: "en", TargetLang: "pl"},
	}
	for i := range docs {
		docs[i].Original = "Drunken Goddess Reflux"
		docs[i].LooseTargetCodes = docs[i].TargetLang != "be"
	}
	convert := progress.Start(ctx, progress.Convert, "text tables", progress.Files, len(files))
	for _, path := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		table, err := readTable(data)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		asset := strings.TrimSuffix(filepath.Base(path), ".uasset")
		for i := range docs {
			if err := addUnits(&docs[i], table, asset, prior); err != nil {
				return fmt.Errorf("%s: %w", path, err)
			}
		}
		convert.Advance()
	}
	convert.Finish()
	phase := progress.Start(ctx, progress.XLIFF, "", progress.Files, len(docs))
	encoded := make([]bytes.Buffer, len(docs))
	for i := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := xliff.Write(&encoded[i], &docs[i]); err != nil {
			return err
		}
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(out))
		}
	}()
	for i, doc := range docs {
		if err := ctx.Err(); err != nil {
			return err
		}
		pair := "en-" + doc.TargetLang
		dir := filepath.Join(out, pair)
		if err := os.Mkdir(dir, 0755); err != nil {
			return err
		}
		name := filepath.Join(pair, "localization.xlf")
		if err := os.WriteFile(filepath.Join(out, name), encoded[i].Bytes(), 0644); err != nil {
			return err
		}
		fmt.Printf("%s: %d units\n", name, len(doc.Units))
		phase.Advance()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.Finish()
	return nil
}

func addUnits(doc *xliff.File, table textTable, asset string, prior map[string]xliff.Unit) error {
	source := slices.Index(table.languages, doc.SourceLang)
	target := slices.Index(table.languages, doc.TargetLang)
	if source < 0 || (target < 0 && doc.TargetLang != "be") {
		return fmt.Errorf("required language missing for %s–%s", doc.SourceLang, doc.TargetLang)
	}
	seen := make(map[string]bool)
	for _, row := range table.rows {
		if seen[row.key] {
			return fmt.Errorf("duplicate text key %q", row.key)
		}
		seen[row.key] = true
		id := asset + "/" + row.key
		text := row.texts[source]
		if text == "" || preserveSystemText(asset, row.key) {
			continue
		}
		unit := xliff.Unit{ID: id, Note: row.key, Source: textPieces(text)}
		if doc.TargetLang == "be" {
			if id == "DA_LocalizeTextData_UI/SYS_05BTN_LNG_000" {
				unit.Note = "Original English language name, preserved in the mod. Edit SYS_05BTN_LNG_BE for the Belarusian language name."
			}
			if old, ok := prior[id]; ok && xliff.Plain(old.Source) == text {
				unit.Target, unit.State = old.Target, old.State
				if old.Target != nil {
					unit.Target = textPieces(xliff.Plain(old.Target))
				}
			}
		} else if row.texts[target] != "" {
			unit.Target = textPieces(row.texts[target])
			unit.State = "final"
		}
		doc.Units = append(doc.Units, unit)
	}
	if doc.TargetLang == "be" && asset == "DA_LocalizeTextData_UI" {
		if seen[belarusianLabelKey] {
			return fmt.Errorf("Belarusian language label key already exists")
		}
		unit := xliff.Unit{
			ID:     asset + "/" + belarusianLabelKey,
			Note:   "Mod language name, shown in the language picker regardless of the active language.",
			Source: textPieces(belarusianLabelSource),
			Target: textPieces(belarusianLabelDefault),
			State:  "translated",
		}
		if old, ok := prior[unit.ID]; ok && xliff.Plain(old.Source) == belarusianLabelSource && xliff.Plain(old.Target) != "" {
			unit.Target, unit.State = textPieces(xliff.Plain(old.Target)), old.State
		}
		doc.Units = append(doc.Units, unit)
	}
	return nil
}

func preserveSystemText(asset, key string) bool {
	if asset != "DA_LocalizeTextData_System" {
		return false
	}
	switch key {
	case "SYS_COPYRIGHT", "SYS_WINDOW_TITLE_010", "SYS_WINDOW_TITLE_020",
		"SYS_VERSION_000", "SYS_VERSION_DEMO_000", "SYS_VERSION_DEMO_010":
		return true
	}
	return false
}

func textPieces(text string) []xliff.Piece {
	var pieces []xliff.Piece
	end := 0
	for _, match := range formatArgument.FindAllStringIndex(text, -1) {
		if end < match[0] {
			pieces = append(pieces, xliff.Piece{Text: text[end:match[0]]})
		}
		pieces = append(pieces, xliff.Piece{Text: text[match[0]:match[1]], Code: true})
		end = match[1]
	}
	if end < len(text) || len(pieces) == 0 {
		pieces = append(pieces, xliff.Piece{Text: text[end:]})
	}
	return pieces
}
