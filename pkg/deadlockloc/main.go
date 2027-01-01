// Package deadlockloc works on a Deadlock localization project: the game's
// resource/localization text files copied into one folder per language,
//
//	<project>/en/citadel_main/citadel_main_english.txt
//	<project>/ru/citadel_main/citadel_main_russian.txt
//	<project>/en/citadel_vdata/accolades/accolades_english.txt
//	...
//
// and turns them into XLIFF 1.2 for a CAT tool:
//
//	deadlockloc xliff -in E:\Localization\Deadlock -source en -target be -out <dir>
//	deadlockloc xliff -in E:\Localization\Deadlock -source en -target ru -out <dir>
//	deadlockloc pack -in E:\Localization\Deadlock -out <pak_dir.vpk>
//	deadlockloc extract -qr -out <new-project-folder>
//
// One .xlf per file group (citadel_main.xlf, accolades.xlf, ...). The unit id
// is the token key, the note is the key too. If the target language has files
// in the project, its strings become targets in state "final" (an official
// reference; tags that do not match the source are kept); otherwise the file
// holds untranslated units only. Units follow the source file's order; keys
// only the target has are left out.
//
// Engine markup is locked as <ph> tags: Panorama/HTML tags (<span ...>, <br>,
// <Panel ...>), {s:Var}-style placeholders, %s1 and %name% parameters, line
// breaks, and the head of an ICU plural ("{n, plural, "). The plural arms
// (one{...} other{...}) stay text, so a translator can add few{} and many{}.
// VO stage directions such as <laughs> are text. Values are unescaped
// (\" -> ") for the translator. closecaption_*.txt is a test file and is
// skipped.
package deadlockloc

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/filewalk"
	"github.com/Thrapis/go-game-translator/internal/valvekv"
	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// gameLang maps a project folder / XLIFF language code to the suffix of the
// game's file names.
var gameLang = map[string]string{
	"en": "english", "ru": "russian", "uk": "ukrainian", "pl": "polish", "be": "belarusian",
	"cs": "czech", "de": "german", "fr": "french", "it": "italian", "es": "spanish",
	"pt-BR": "brazilian", "es-419": "latam", "tr": "turkish", "th": "thai", "id": "indonesian",
	"ja": "japanese", "ko": "koreana", "zh-CN": "schinese", "zh-TW": "tchinese",
}

// Main runs the standalone deadlockloc CLI and may exit the process.
func Main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "xliff":
		err = runXLIFF(os.Args[2:])
	case "pack":
		err = runPack(os.Args[2:])
	case "extract":
		err = runExtract(os.Args[2:])
	case "update":
		err = runUpdate(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage:")
	fmt.Fprintln(os.Stderr, "  deadlockloc xliff -in <project> -source en -target be -out <dir>")
	fmt.Fprintln(os.Stderr, "  deadlockloc pack -in <project> -out <pak_dir.vpk> [-xliff <dir>] [-images <dir>]")
	fmt.Fprintln(os.Stderr, "  deadlockloc extract -out <new-project-folder> [-languages en,ru,uk,pl] [-qr] [-manifest <id>]")
	fmt.Fprintln(os.Stderr, "  deadlockloc extract -out <new-project-folder> [-tracking | -in <localization-dir> [-vpk <pak01_dir.vpk>]]")
	fmt.Fprintln(os.Stderr, "  deadlockloc update -in <new-project-folder> -prev <old-en-be-out> [-out <new-en-be-out>]")
}

func runXLIFF(args []string) error {
	fl := flag.NewFlagSet("xliff", flag.ExitOnError)
	in := fl.String("in", "", "project folder holding one sub-folder per language (required)")
	source := fl.String("source", "en", "source language folder")
	target := fl.String("target", "", "target language folder (required); a missing folder gives untranslated units")
	out := fl.String("out", "", "folder to write the .xlf files into (required)")
	fl.Parse(args)
	if *in == "" || *target == "" || *out == "" {
		fl.Usage()
		os.Exit(2)
	}
	result, err := ExportXLIFF(context.Background(), *in, *source, *target, *out)
	if err != nil {
		return err
	}
	for _, w := range result.Warnings {
		fmt.Fprintln(os.Stderr, "warn:", w)
	}
	fmt.Printf("wrote %d units (%d with a %s target) into %d files -> %s\n", result.Units, result.Targets, *target, result.Files, *out)
	return nil
}

// XLIFFResult describes the exported localization and any missing references.
type XLIFFResult struct {
	Files, Units, Targets int
	Warnings              []string
}

// ExportXLIFF writes one XLIFF file per game text group. A missing target
// language directory produces untranslated units.
func ExportXLIFF(ctx context.Context, project, source, target, out string) (XLIFFResult, error) {
	if project == "" || source == "" || target == "" || out == "" {
		return XLIFFResult{}, errors.New("XLIFF export requires a project, source language, target language and output directory")
	}
	if err := ctx.Err(); err != nil {
		return XLIFFResult{}, err
	}
	files, st, err := buildFilesContext(ctx, project, source, target)
	if err != nil {
		return XLIFFResult{}, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return XLIFFResult{}, err
	}
	phase := progress.Start(ctx, progress.XLIFF, target, progress.Files, len(files))
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return XLIFFResult{}, err
		}
		var buf bytes.Buffer
		if _, err := xliff.Write(&buf, f.x); err != nil {
			return XLIFFResult{}, err
		}
		if err := os.WriteFile(filepath.Join(out, f.name+".xlf"), buf.Bytes(), 0o644); err != nil {
			return XLIFFResult{}, err
		}
		phase.Advance()
	}
	phase.Finish()
	return XLIFFResult{Files: len(files), Units: st.units, Targets: st.targets, Warnings: st.warnings}, nil
}

type outFile struct {
	name string // file group, e.g. "citadel_main"
	x    *xliff.File
}

type stats struct {
	units, targets, missingGroups int
	warnings                      []string
}

// localizationRoot supports grouped text and older projects with top-level languages.
func localizationRoot(project string) string {
	grouped := filepath.Join(project, "text")
	if _, err := os.Stat(grouped); errors.Is(err, fs.ErrNotExist) {
		return project
	}
	return grouped
}

// buildFiles pairs every <source>/**/<group>_<lang>.txt with the target
// language's file of the same group, sorted by group name.
func buildFiles(root, source, target string) ([]outFile, stats, error) {
	return buildFilesContext(context.Background(), root, source, target)
}

func buildFilesContext(ctx context.Context, root, source, target string) ([]outFile, stats, error) {
	var st stats
	srcLang, ok := gameLang[source]
	if !ok {
		return nil, st, fmt.Errorf("unknown language %q", source)
	}
	tgtLang, ok := gameLang[target]
	if !ok {
		return nil, st, fmt.Errorf("unknown language %q", target)
	}
	textRoot := localizationRoot(root)
	srcRoot := filepath.Join(textRoot, source)
	tgtRoot := filepath.Join(textRoot, target)
	_, err := os.Stat(tgtRoot)
	reference := err == nil
	suffix := "_" + srcLang + ".txt"

	var out []outFile
	groups := make(map[string]string)
	match := func(rel string) bool {
		base := filepath.Base(rel)
		return strings.HasSuffix(base, suffix) && !strings.HasPrefix(base, "closecaption_")
	}
	phase, err := filewalk.Process(ctx, srcRoot, progress.Convert, target, match, func(path string, phase *progress.Tracker) error {
		base := filepath.Base(path)
		name := strings.TrimSuffix(base, suffix)
		group := strings.ToLower(name)
		if previous, ok := groups[group]; ok {
			return fmt.Errorf("%s and %s would produce the same XLIFF group", previous, path)
		}
		groups[group] = path
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := filepath.Dir(path)
		src, err := load(filepath.Join(srcRoot, path))
		if err != nil {
			return err
		}
		var tgt map[string]string
		if reference {
			tp := filepath.Join(tgtRoot, rel, name+"_"+tgtLang+".txt")
			tf, err := load(tp)
			switch {
			case errors.Is(err, fs.ErrNotExist):
				st.missingGroups++
				st.warnings = append(st.warnings, fmt.Sprintf("%s: no %s file, units left without target", name, target))
			case err != nil:
				return err
			default:
				tgt = tokens(tf)
			}
		}
		x := &xliff.File{
			Original:         filepath.ToSlash(filepath.Join(rel, name+"_"+srcLang+".txt")),
			SourceLang:       source,
			TargetLang:       target,
			LooseTargetCodes: reference,
		}
		seen := map[string]bool{}
		for _, pr := range src.Pairs {
			if isHeader(pr) {
				continue
			}
			text := valvekv.Unescape(pr.Value)
			if strings.TrimSpace(text) == "" {
				continue
			}
			if k := strings.ToLower(pr.Key); seen[k] {
				st.warnings = append(st.warnings, fmt.Sprintf("%s:%d: duplicate key %q, first one kept", name, pr.Line, pr.Key))
				continue
			} else {
				seen[k] = true
			}
			u := xliff.Unit{ID: pr.Key, Note: pr.Key, Source: pieces(text)}
			if tv, ok := tgt[strings.ToLower(pr.Key)]; ok && strings.TrimSpace(tv) != "" {
				u.Target, u.State = pieces(tv), "final"
				st.targets++
			}
			x.Units = append(x.Units, u)
		}
		st.units += len(x.Units)
		out = append(out, outFile{name: name, x: x})
		phase.Advance()
		return nil
	})
	if err != nil {
		return nil, st, err
	}
	phase.Finish()
	sort.Slice(out, func(i, j int) bool { return out[i].name < out[j].name })
	return out, st, nil
}

func load(path string) (*valvekv.File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := valvekv.Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

// isHeader reports the "Language" entry of a "lang" document.
func isHeader(p valvekv.Pair) bool {
	return p.Path == "lang" && strings.EqualFold(p.Key, "Language")
}

// tokens maps lower-cased key -> unescaped value (Valve tokens are case-insensitive).
func tokens(f *valvekv.File) map[string]string {
	m := map[string]string{}
	for _, p := range f.Pairs {
		if isHeader(p) {
			continue
		}
		if k := strings.ToLower(p.Key); m[k] == "" {
			m[k] = valvekv.Unescape(p.Value)
		}
	}
	return m
}

// htmlTags are the element names the game's strings use as markup; anything
// else in angle brackets (<laughs>, <in Spanish>) is readable text.
var htmlTags = map[string]bool{
	"span": true, "br": true, "li": true, "ul": true, "ol": true, "i": true, "b": true, "u": true,
	"a": true, "p": true, "div": true, "img": true, "font": true, "em": true, "strong": true,
	"sup": true, "sub": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"panel": true, "label": true, "image": true, "child": true,
}

var (
	tagRe = regexp.MustCompile(`</?([A-Za-z][A-Za-z0-9]*)(?:\s[^<>]*)?/?>`)
	// {s:Var}, {g:a:b}, {%param1%}, {d:minutes}: no whitespace inside.
	// {name, plural|select|selectordinal, : the ICU selector head.
	// %s1, %partner%: printf-style and named parameters.
	codeRe = regexp.MustCompile(`\{\s*[A-Za-z_][A-Za-z0-9_]*\s*,\s*(?:plural|selectordinal|select)\s*,\s*|\{[^{}\s]+\}|%s[0-9]+|%[A-Za-z_][A-Za-z0-9_]*%|\n`)
	// armRe matches text ending in an ICU plural category, right before "{".
	armRe = regexp.MustCompile(`(?:^|[\s}])(?:zero|one|two|few|many|other|=[0-9]+)\s*$`)
)

// pieces splits an unescaped value into text and locked codes.
func pieces(s string) []xliff.Piece {
	type span struct{ a, b int }
	var spans []span
	for _, m := range tagRe.FindAllStringSubmatchIndex(s, -1) {
		if htmlTags[strings.ToLower(s[m[2]:m[3]])] {
			spans = append(spans, span{m[0], m[1]})
		}
	}
	for _, m := range codeRe.FindAllStringIndex(s, -1) {
		if s[m[0]] == '{' && armRe.MatchString(s[:m[0]]) {
			continue // one{kill}: a plural arm, translatable
		}
		inside := false
		for _, t := range spans {
			if m[0] < t.b && m[1] > t.a {
				inside = true
				break
			}
		}
		if !inside {
			spans = append(spans, span{m[0], m[1]})
		}
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].a < spans[j].a })
	var out []xliff.Piece
	last := 0
	for _, sp := range spans {
		if sp.a > last {
			out = append(out, xliff.Piece{Text: s[last:sp.a]})
		}
		out = append(out, xliff.Piece{Text: s[sp.a:sp.b], Code: true})
		last = sp.b
	}
	if last < len(s) {
		out = append(out, xliff.Piece{Text: s[last:]})
	}
	return out
}
