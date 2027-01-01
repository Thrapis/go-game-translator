package cp77loc

import (
	ctxpkg "context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/filewalk"
	"github.com/Thrapis/go-game-translator/internal/game/cyberpunk2077"
	"github.com/Thrapis/go-game-translator/internal/wolvenkit"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// portResult is the outcome of porting the strings of one resource onto the
// same resource of another language.
type portResult struct {
	// Tr maps template variant keys to the text to write (see wolvenkit.Splice).
	Tr map[string]string
	// Blank holds variant keys to empty: template text whose slot has no
	// counterpart in the source. The game shows the female text to a male V
	// when the male variant is empty, so a Czech male text with no distinct
	// source counterpart is removed rather than left or duplicated.
	Blank map[string]bool
	// OnlyTemplate are template entries whose id is missing from the source:
	// they keep their own text.
	OnlyTemplate []wolvenkit.Entry
	// OnlyFrom are source entries whose id is missing from the template: they
	// have nowhere to go.
	OnlyFrom []wolvenkit.Entry
	// Emptied are template variants with real text that were emptied because
	// the source has nothing usable for that slot (it is empty, a VO
	// placeholder or glitch text): strings missing from the source
	// localization.
	Emptied []portGap
}

// portGap is one variant of a template entry emptied, and why.
type portGap struct {
	Entry wolvenkit.Entry
	Male  bool
	Why   string
}

// portEntries matches the entries of from to those of tmpl by id. Each slot of
// a template entry mirrors the same slot of the source entry: it gets the source
// text of that variant, or is emptied when the source has none (the game then
// uses the female text for male V). Some ids have a male text and no female
// one, so a male text is never copied into the female slot. A source male text
// identical to the female one is not a distinct male text. An empty template
// male variant is filled when the source has a distinct male text. Template
// glitch effects are deliberate and are never overwritten, unless the source
// holds readable text around an effect of its own; a template VO
// placeholder is overwritten when the source has real text. Source text that is
// empty, a VO placeholder or glitch text is never copied: those strings are not
// translatable.
func portEntries(tmpl, from *wolvenkit.File) portResult {
	src := make(map[string]wolvenkit.Entry, len(from.Entries))
	for _, e := range from.Entries {
		if _, dup := src[e.ID]; !dup {
			src[e.ID] = e
		}
	}
	r := portResult{Tr: map[string]string{}, Blank: map[string]bool{}}
	have := make(map[string]bool, len(tmpl.Entries))
	for _, e := range tmpl.Entries {
		if have[e.ID] {
			continue
		}
		have[e.ID] = true
		s, ok := src[e.ID]
		if !ok {
			r.OnlyTemplate = append(r.OnlyTemplate, e)
			continue
		}
		// Each slot mirrors the same slot of the source. Some ids have a male
		// text and no female one, so the female slot is never filled from the
		// male text.
		//
		// A template slot with nothing to mirror is emptied. A VO placeholder
		// there is only a stub, so it is emptied only when the id has real text
		// in some other slot of the source.
		female, male := usable(s.Female), usable(s.Male)
		hasText := female != "" || male != ""
		leftover := func(text string) bool {
			return text != "" && (portable(text) || (hasText && !cyberpunk2077.IsGlitchText(text)))
		}
		canPort := func(target, source string) bool {
			return cyberpunk2077.HasGlitchRun(source) ||
				!cyberpunk2077.IsGlitchText(target) && !cyberpunk2077.HasGlitchRun(target)
		}
		if canPort(e.Female, female) {
			switch {
			case female != "":
				r.Tr[e.Key(false)] = female
			case leftover(e.Female):
				r.Blank[e.Key(false)] = true
				r.Emptied = append(r.Emptied, portGap{Entry: e, Why: unusableWhy(s.Female)})
			}
		}
		if e.HasMale && canPort(e.Male, male) {
			if male == s.Female {
				male = "" // not a distinct male text
			}
			switch {
			case male != "":
				r.Tr[e.Key(true)] = male
			case !leftover(e.Male):
				// Already empty (the female text serves male V), or not ours to change.
			default:
				r.Blank[e.Key(true)] = true
				if female == "" {
					why := unusableWhy(s.Male)
					if s.Male == "" {
						why = unusableWhy(s.Female)
					}
					r.Emptied = append(r.Emptied, portGap{Entry: e, Male: true, Why: why})
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, e := range from.Entries {
		if !have[e.ID] && !seen[e.ID] {
			seen[e.ID] = true
			r.OnlyFrom = append(r.OnlyFrom, e)
		}
	}
	return r
}

// portable reports whether a template text may be overwritten.
func portable(s string) bool {
	return !cyberpunk2077.IsVOPlaceholder(s) && !cyberpunk2077.IsGlitchText(s)
}

// usable returns s, or "" if it must not be copied into another language.
func usable(s string) string {
	if !portable(s) {
		return ""
	}
	return s
}

// unusableWhy names why usable rejected s.
func unusableWhy(s string) string {
	switch {
	case s == "":
		return "source empty"
	case cyberpunk2077.IsVOPlaceholder(s):
		return "source VO placeholder"
	default:
		return "source glitch text"
	}
}

func cmdPort(args []string) error {
	fl := flag.NewFlagSet("port", flag.ExitOnError)
	from := fl.String("from", "", "tree holding the translated resources, e.g. the be-json (required)")
	tmpl := fl.String("template", "", "original tree holding the target language folder, e.g. raw (required)")
	out := fl.String("out", "", "tree to write (required)")
	srcDir := fl.String("source-dir", "ru-ru", "language folder inside -from")
	dstDir := fl.String("target-dir", "cz-cz", "language folder inside -template to port into")
	report := fl.String("report", "", "CSV file listing ids on one side only and slots emptied because the source has no text for them")
	refs := fl.String("ref-dirs", "en-us,ua-ua", "language folders inside -template shown in the report as reference texts")
	required(fl, args, "from", "template", "out")
	return Port(PortOptions{
		From: *from, Template: *tmpl, Output: *out, SourceDir: *srcDir, TargetDir: *dstDir,
		Report: *report, ReferenceDirs: splitList(*refs),
	})
}

// PortOptions selects the source and destination language folders. Report is
// an optional CSV output with additional columns for ReferenceDirs.
type PortOptions struct {
	From, Template, Output, SourceDir, TargetDir, Report string
	ReferenceDirs                                        []string
}

// Port applies the translated source-language entries to another stock
// language slot, preserving the destination archive's structure.
func Port(opts PortOptions) error {
	return PortContext(ctxpkg.Background(), opts)
}

// PortContext is Port with optional progress reporting.
func PortContext(ctx ctxpkg.Context, opts PortOptions) error {
	if opts.From == "" || opts.Template == "" || opts.Output == "" || opts.SourceDir == "" || opts.TargetDir == "" {
		return fmt.Errorf("port requires input, template and output trees and two language folders")
	}
	refDirs := opts.ReferenceDirs
	srcDir, dstDir := opts.SourceDir, opts.TargetDir

	var files, replaced, blanked, kept, noSource, onlyT, onlyF, emptied int
	var rows [][]string
	done := map[string]bool{}
	match := func(rel string) bool {
		_, ok := swapSegment(rel, dstDir, srcDir)
		return ok
	}
	phase, err := filewalk.Process(ctx, opts.Template, progress.Convert, dstDir, match, func(rel string, phase *progress.Tracker) error {
		srcRel, _ := swapSegment(rel, dstDir, srcDir)
		b, err := os.ReadFile(filepath.Join(opts.Template, rel))
		if err != nil {
			return err
		}
		dst := filepath.Join(opts.Output, rel)
		if !strings.HasSuffix(rel, jsonExt) {
			return phase.Step(writeFile(dst, b))
		}
		done[srcRel] = true
		g, err := parseFile(filepath.Join(opts.From, srcRel))
		if errors.Is(err, fs.ErrNotExist) {
			noSource++
			rows = append(rows, []string{filepath.ToSlash(rel), "", "", "file only in " + dstDir})
			return phase.Step(writeFile(dst, b))
		}
		if err != nil {
			return err
		}
		f, err := wolvenkit.Parse(b)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		r := portEntries(f, g)
		nb, st, err := wolvenkit.SpliceBlanking(b, f, r.Tr, r.Blank)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		files++
		replaced += st.Replaced
		blanked += st.Blanked
		kept += st.Kept
		texts := []map[string]wolvenkit.Entry{byID(f), byID(g)}
		for _, d := range refDirs {
			var m map[string]wolvenkit.Entry
			if rr, ok := swapSegment(rel, dstDir, d); ok {
				if rf, err := parseFile(filepath.Join(opts.Template, rr)); err == nil {
					m = byID(rf)
				}
			}
			texts = append(texts, m)
		}
		row := func(id string, male bool, issue string) []string {
			variant := ""
			if male {
				variant = "male"
			}
			out := []string{filepath.ToSlash(rel), id, variant, issue}
			for _, m := range texts {
				e, ok := m[id]
				switch {
				case !ok:
					out = append(out, "")
				case male && e.Male != "":
					out = append(out, e.Male)
				default:
					out = append(out, e.Female)
				}
			}
			return out
		}
		for _, e := range r.OnlyTemplate {
			onlyT++
			rows = append(rows, row(e.ID, false, "only in "+dstDir))
		}
		for _, e := range r.OnlyFrom {
			onlyF++
			rows = append(rows, row(e.ID, false, "only in "+srcDir))
		}
		for _, gp := range r.Emptied {
			emptied++
			rows = append(rows, row(gp.Entry.ID, gp.Male, gp.Why))
		}
		return phase.Step(writeFile(dst, nb))
	})
	if err != nil {
		return err
	}

	// Source files that have no counterpart in the template language.
	var orphan int
	err = walkFiles(opts.From, func(rel string) error {
		if _, ok := swapSegment(rel, srcDir, srcDir); ok && strings.HasSuffix(rel, jsonExt) && !done[rel] {
			orphan++
			rows = append(rows, []string{filepath.ToSlash(rel), "", "", "file only in " + srcDir})
		}
		return nil
	})
	if err != nil {
		return err
	}

	if opts.Report != "" {
		header := append([]string{"file", "id", "variant", "issue", dstDir, srcDir}, refDirs...)
		if err := writeReport(opts.Report, header, rows); err != nil {
			return err
		}
	}
	fmt.Printf("ported %d files: %d strings replaced, %d %s variants emptied (no %s text for that slot), %d kept as %s\n", files, replaced, blanked, dstDir, srcDir, kept, dstDir)
	fmt.Printf("  ids only in %s: %d (keep their %s text); ids only in %s: %d (dropped)\n", dstDir, onlyT, dstDir, srcDir, onlyF)
	fmt.Printf("  files only in %s: %d (copied unchanged); files only in %s: %d -> %s\n", dstDir, noSource, srcDir, orphan, opts.Output)
	fmt.Printf("  of those, %s slots with text that %s has nothing for (empty, VO placeholder or glitch text): %d\n", dstDir, srcDir, emptied)
	phase.Finish()
	return nil
}

func byID(f *wolvenkit.File) map[string]wolvenkit.Entry {
	m := make(map[string]wolvenkit.Entry, len(f.Entries))
	for _, e := range f.Entries {
		if _, dup := m[e.ID]; !dup {
			m[e.ID] = e
		}
	}
	return m
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func writeReport(path string, header []string, rows [][]string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fh, err := os.Create(path)
	if err != nil {
		return err
	}
	w := csv.NewWriter(fh)
	_ = w.Write(header)
	_ = w.WriteAll(rows)
	w.Flush()
	if err := w.Error(); err != nil {
		fh.Close()
		return err
	}
	return fh.Close()
}
