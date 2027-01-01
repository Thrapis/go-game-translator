package cp77loc

import (
	"bytes"
	ctxpkg "context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/extract/crowdincsv"
	"github.com/Thrapis/go-game-translator/internal/filewalk"
	"github.com/Thrapis/go-game-translator/internal/game/cyberpunk2077"
	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// carryStats counts what happened to the units of one XLIFF file (or, summed,
// of the whole tree) when moving to a new version of the source text.
type carryStats struct {
	Same        int // source unchanged, translation carried over
	SamePending int // source unchanged, but it had no translation before
	Broken      int // source unchanged, but the translation lost its markup: translate again
	Changed     int // source text differs from the previous version
	Added       int // id not in the previous version
	Removed     int // previous id that no longer exists
}

func (s *carryStats) add(o carryStats) {
	s.Same += o.Same
	s.SamePending += o.SamePending
	s.Broken += o.Broken
	s.Changed += o.Changed
	s.Added += o.Added
	s.Removed += o.Removed
}

// carry returns src with the translations of prev copied onto every unit whose
// source text is unchanged, keeping the previous state (translated, ...). A
// unit whose source changed gets its old target flagged needs-adaptation when
// keepChanged is set, and none otherwise. need lists, in order, the ids that
// still have no target and so need a fresh translation. The source side is
// always taken from src.
func carry(src, prev []xliff.Unit, keepChanged bool) (out []xliff.Unit, need []string, st carryStats) {
	old := make(map[string]*xliff.Unit, len(prev))
	for i := range prev {
		old[prev[i].ID] = &prev[i]
	}
	seen := make(map[string]bool, len(src))
	out = make([]xliff.Unit, len(src))
	for i, u := range src {
		seen[u.ID] = true
		u.Target, u.State = nil, ""
		p := old[u.ID]
		switch {
		case p == nil:
			st.Added++
		case xliff.Plain(p.Source) != xliff.Plain(u.Source):
			st.Changed++
			if keepChanged && p.Target != nil {
				u.Target, u.State = p.Target, "needs-adaptation"
			}
		case p.Target == nil:
			st.SamePending++
		default:
			u.Target, u.State = p.Target, p.State
			if !sameCodes(p.Source, u.Source) {
				u.Target = retag(p.Target, u.Source)
			}
			if sameCodes(u.Source, u.Target) {
				st.Same++
			} else {
				st.Broken++
				u.Target, u.State = nil, ""
			}
		}
		if u.Target == nil {
			need = append(need, u.ID)
		}
		out[i] = u
	}
	for _, p := range prev {
		if !seen[p.ID] {
			st.Removed++
		}
	}
	return out, need, st
}

// retag re-splits a target into text and codes the way the analyzer now splits
// source markup, for a translation made when some markup was still plain text.
// It returns tgt unchanged when the codes still do not match src.
func retag(tgt, src []xliff.Piece) []xliff.Piece {
	if tgt == nil {
		return nil
	}
	if t := toXLIFF(cyberpunk2077.Pieces(xliff.Plain(tgt))); sameCodes(src, t) {
		return t
	}
	return tgt
}

// applyFill gives every unit that has no target the machine translation in tr,
// marked needs-review-translation, and returns how many it filled.
func applyFill(units []xliff.Unit, tr map[string]string) int {
	n := 0
	for i := range units {
		u := &units[i]
		if text := tr[u.ID]; u.Target == nil && text != "" {
			u.Target = toXLIFF(cyberpunk2077.Pieces(text))
			u.State = "needs-review-translation"
			n++
		}
	}
	return n
}

func cmdUpdate(args []string) error {
	fl := flag.NewFlagSet("update", flag.ExitOnError)
	in := fl.String("in", "", "WolvenKit JSON tree holding the new source text (required)")
	prev := fl.String("prev", "", "XLIFF tree of the previous version whose translations to carry over (required)")
	out := fl.String("out", "", "XLIFF tree to write (required)")
	srcDir := fl.String("source-dir", defaultSourceLocale, "language folder of the source text")
	srcLang := fl.String("source-lang", "", "source language code (defaults to the stock folder's XLIFF tag)")
	tgtLang := fl.String("target-lang", "be", "target language code")
	changed := fl.String("changed", "drop", "units whose source changed: drop the old translation, or keep it as needs-adaptation")
	delta := fl.String("delta", "", "CSV tree to write the units that still need a translation into")
	fill := fl.String("fill", "", "CSV tree of machine translations (from the -delta run) for units still without one")
	extra := fl.String("extra-from", "", "language folder (e.g. cz-cz) whose real text makes VO-placeholder-only source strings units too")
	required(fl, args, "in", "prev", "out")
	if *changed != "drop" && *changed != "keep" {
		return fmt.Errorf("update: -changed must be drop or keep, got %q", *changed)
	}
	return Update(UpdateOptions{
		Input: *in, Previous: *prev, Output: *out, SourceDir: *srcDir, SourceLang: *srcLang,
		TargetLang: *tgtLang, KeepChanged: *changed == "keep", Delta: *delta, Fill: *fill, ExtraFrom: *extra,
	})
}

// UpdateOptions selects the old and new localization trees. Delta and Fill
// optionally write pending units and read machine-translated CSV, respectively.
type UpdateOptions struct {
	Input, Previous, Output, SourceDir, SourceLang, TargetLang, Delta, Fill, ExtraFrom string
	KeepChanged                                                                        bool
}

// Update carries translations into a fresh XLIFF tree.
func Update(opts UpdateOptions) error {
	return UpdateContext(ctxpkg.Background(), opts)
}

// UpdateContext is Update with optional progress reporting.
func UpdateContext(ctx ctxpkg.Context, opts UpdateOptions) error {
	if opts.Input == "" || opts.Previous == "" || opts.Output == "" || opts.SourceDir == "" {
		return fmt.Errorf("update requires input, previous and output directories and a source language folder")
	}
	if opts.SourceLang == "" {
		opts.SourceLang = stockLocales[opts.SourceDir].language
	}
	var files, units, need, filled, dropped, rejected int
	var st carryStats
	var sk skipped
	done := map[string]bool{}
	phase, err := filewalk.Process(ctx, opts.Input, progress.XLIFF, opts.TargetLang, sourceResources(opts.SourceDir), func(rel string, phase *progress.Tracker) error {
		f, err := parseFile(filepath.Join(opts.Input, rel))
		if err != nil {
			return err
		}
		ex, err := extrasFor(opts.Input, rel, opts.SourceDir, opts.ExtraFrom, f)
		if err != nil {
			return err
		}
		rows, _ := exportRowsWith(f, &sk, ex)
		byID := make(map[string]crowdincsv.Row, len(rows))
		var src []xliff.Unit
		for _, r := range rows {
			ps := cyberpunk2077.Pieces(r.Source)
			if _, isExtra := ex[r.ID]; opts.SourceDir == defaultSourceLocale && !isExtra && !cyberpunk2077.HasCyrillicText(ps) {
				continue
			}
			byID[r.ID] = r
			src = append(src, xliff.Unit{ID: r.ID, Note: r.Context, Source: toXLIFF(ps)})
		}
		if len(src) == 0 {
			phase.Advance()
			return nil
		}

		base := baseRel(rel)
		done[base] = true
		old, bad, err := readXLIFFUnits(filepath.Join(opts.Previous, base+".xlf"))
		if err != nil {
			return err
		}
		rejected += bad
		us, ids, s := carry(src, old, opts.KeepChanged)
		st.add(s)
		if opts.Fill != "" {
			tr, err := loadCSVIfExists(filepath.Join(opts.Fill, base+".csv"))
			if err != nil {
				return err
			}
			filled += applyFill(us, tr)
		}

		if opts.Delta != "" {
			var rest []crowdincsv.Row
			for _, u := range us {
				if u.Target == nil {
					rest = append(rest, byID[u.ID])
				}
			}
			if len(rest) > 0 {
				var buf bytes.Buffer
				if err := crowdincsv.Write(&buf, rest); err != nil {
					return err
				}
				if err := writeFile(filepath.Join(opts.Delta, base+".csv"), buf.Bytes()); err != nil {
					return err
				}
			}
		}
		need += len(ids)

		x := &xliff.File{Original: filepath.ToSlash(csvRel(rel)), SourceLang: opts.SourceLang, TargetLang: opts.TargetLang, Units: us}
		var buf bytes.Buffer
		lost, err := xliff.Write(&buf, x)
		if err != nil {
			return err
		}
		if len(lost) > 0 {
			fmt.Fprintf(os.Stderr, "warn: %s: %d translations have tags that do not match the source, written without target: %v\n", rel, len(lost), lost)
			dropped += len(lost)
		}
		files++
		units += len(us)
		return phase.Step(writeFile(filepath.Join(opts.Output, base+".xlf"), buf.Bytes()))
	})
	if err != nil {
		return err
	}
	phase.Finish()

	// Files of the previous version with no counterpart in the new source.
	var goneFiles, goneUnits int
	matchRemoved := func(rel string) bool {
		base := strings.TrimSuffix(rel, ".xlf")
		return base != rel && !done[base]
	}
	removed, err := filewalk.Process(ctx, opts.Previous, progress.Verify, "removed XLIFF files", matchRemoved, func(rel string, phase *progress.Tracker) error {
		us, _, err := readXLIFFUnits(filepath.Join(opts.Previous, rel))
		if err != nil {
			return err
		}
		goneFiles++
		goneUnits += len(us)
		phase.Advance()
		return nil
	})
	if err != nil {
		return err
	}
	removed.Finish()

	fmt.Printf("wrote %d units into %d files -> %s\n", units, files, opts.Output)
	fmt.Printf("  carried over: %d translations (%d rejected for broken tags in %s)\n", st.Same, rejected, opts.Previous)
	fmt.Printf("  source changed: %d, new: %d, were untranslated: %d, translation lost its markup: %d\n", st.Changed, st.Added, st.SamePending, st.Broken)
	fmt.Printf("  removed: %d units, plus %d units in %d files that no longer exist\n", st.Removed, goneUnits, goneFiles)
	fmt.Printf("  still without a translation: %d (machine translations filled in: %d, dropped for tag mismatch: %d)\n", need-filled, filled, dropped)
	return nil
}

// readXLIFFUnits reads the units of an XLIFF file, or nil if it does not exist.
// bad counts units whose target was rejected for broken tags.
func readXLIFFUnits(path string) (us []xliff.Unit, bad int, err error) {
	fh, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer fh.Close()
	f, problems, err := xliff.Read(fh)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %w", path, err)
	}
	return f.Units, len(problems), nil
}

// loadCSVIfExists is loadCSV that treats a missing file as no translations.
func loadCSVIfExists(path string) (map[string]string, error) {
	if !exists(path) {
		return nil, nil
	}
	return loadCSV(path)
}
