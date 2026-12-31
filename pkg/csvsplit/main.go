// Package csvsplit is an inspection helper: it breaks a combined TCOAAL
// dialogue.csv into one file per "Section,<Map>.json" block (each a clean
// ID,Source,English,Translation CSV) under a folder named after the input.
//
// The main translator reads the combined file directly and does not need this.
//
//	csvsplit -in "path/to/dialogue.csv" [-out path/to/dir]
package csvsplit

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/extract/tcoaalcsv"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// Split writes one CSV per section. If outDir is empty, the input path without
// its extension is used.
func Split(inPath, outDir string) error {
	return SplitContext(context.Background(), inPath, outDir)
}

// SplitContext is Split with optional progress reporting.
func SplitContext(ctx context.Context, inPath, outDir string) error {
	f, err := os.Open(inPath)
	if err != nil {
		return err
	}
	defer f.Close()

	doc, err := tcoaalcsv.ParseDoc(f)
	if err != nil {
		return err
	}

	if outDir == "" {
		outDir = strings.TrimSuffix(inPath, filepath.Ext(inPath))
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	sections := doc.Sections()
	phase := progress.Start(ctx, progress.Convert, "CSV sections", progress.Files, len(sections))
	for _, name := range sections {
		dst := filepath.Join(outDir, name+".csv")
		wf, err := os.Create(dst)
		if err != nil {
			return err
		}
		err = tcoaalcsv.WriteRecords(wf, doc.SectionRecords(name))
		wf.Close()
		if err != nil {
			return fmt.Errorf("write %s: %w", dst, err)
		}
		phase.Advance()
	}
	phase.Finish()
	fmt.Printf("wrote %d section files to %s\n", len(sections), outDir)
	return nil
}
