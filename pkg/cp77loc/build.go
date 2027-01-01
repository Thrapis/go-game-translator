package cp77loc

import (
	ctxpkg "context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/filewalk"
	"github.com/Thrapis/go-game-translator/internal/wolvenkit"
	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// BuildOptions selects a pinned WolvenKit JSON tree, a filtered translation
// XLIFF tree laid out like the output of Update, and the WolvenKit CLI.
// SourceLocale defaults to "ru-ru".
// DestinationLocale is the stock locale directory to replace.
// Output is the path of a new archive; an existing file is never replaced.
type BuildOptions struct {
	Raw, XLIFF, WolvenKit, DestinationLocale, Output string
	SourceLocale                                     string
}

// BuildResult reports the archive path, the counts of supplied targets found
// or missing in the destination locale, and the number of packed CR2W resources.
type BuildResult struct {
	Archive                      string
	Included, Missing, Resources int
}

// Build imports the supplied translations and builds an archive for the
// selected destination locale.
// The caller selects the source revision and filters the targets before
// calling Build. Both input trees are read-only.
func Build(ctx ctxpkg.Context, opts BuildOptions) (BuildResult, error) {
	if opts.WolvenKit == "" {
		return BuildResult{}, errors.New("build requires the WolvenKit CLI path")
	}
	cli, err := exec.LookPath(opts.WolvenKit)
	if err != nil {
		return BuildResult{}, fmt.Errorf("find WolvenKit CLI: %w", err)
	}
	return build(ctx, opts, func(ctx ctxpkg.Context, args ...string) error {
		out, err := exec.CommandContext(ctx, cli, args...).CombinedOutput()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	})
}

func build(ctx ctxpkg.Context, opts BuildOptions, run func(ctxpkg.Context, ...string) error) (BuildResult, error) {
	if opts.Raw == "" || opts.XLIFF == "" || opts.Output == "" {
		return BuildResult{}, errors.New("build requires raw JSON, filtered XLIFF and an archive path")
	}
	source, err := sourceTextLocale(opts.SourceLocale)
	if err != nil {
		return BuildResult{}, err
	}
	locale := opts.DestinationLocale
	if !filepath.IsLocal(locale) || !fs.ValidPath(locale) ||
		strings.ContainsAny(locale, `/\:`+"\x00") || strings.TrimRight(locale, " .") != locale {
		return BuildResult{}, fmt.Errorf("invalid destination locale %q: expected a locale directory name", locale)
	}
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	output, err := filepath.Abs(opts.Output)
	if err != nil {
		return BuildResult{}, err
	}
	if _, err := os.Lstat(output); err == nil {
		return BuildResult{}, fmt.Errorf("%s: %w", output, fs.ErrExist)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return BuildResult{}, err
	}
	dir, err := os.MkdirTemp("", "cyberpunk-build-")
	if err != nil {
		return BuildResult{}, err
	}
	defer os.RemoveAll(dir)

	translated := filepath.Join(dir, "translated")
	if err := ImportContext(ctx, opts.Raw, opts.XLIFF, translated); err != nil {
		return BuildResult{}, fmt.Errorf("import Cyberpunk translations: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	ported := translated
	if source != locale {
		ported = filepath.Join(dir, "ported")
		if err := PortContext(ctx, PortOptions{
			From: translated, Template: opts.Raw, Output: ported, SourceDir: source, TargetDir: locale,
		}); err != nil {
			return BuildResult{}, fmt.Errorf("port Cyberpunk translations from %s into %s: %w", source, locale, err)
		}
	}
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	matchDestination := func(rel string) bool { return localizationPath(rel, locale) && isJSONResource(rel) }
	if err := verifyResources(ctx, ported, matchDestination); err != nil {
		return BuildResult{}, fmt.Errorf("verify %s localization resources: %w", locale, err)
	}
	included, missing, err := countBuildTargets(ctx, opts.XLIFF, ported, source, locale)
	if err != nil {
		return BuildResult{}, err
	}
	if included == 0 {
		return BuildResult{}, fmt.Errorf("no supplied translations fit the %s localization slot (%d missing)", locale, missing)
	}

	archive, count, err := packCyberpunk(ctx, run, dir, ported, locale)
	if err != nil {
		return BuildResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return BuildResult{}, err
	}
	publish := progress.Start(ctx, progress.Publish, locale, progress.Files, 1)
	if err := publish.Step(publishArchive(archive, output)); err != nil {
		return BuildResult{}, err
	}
	publish.Finish()
	return BuildResult{Archive: output, Included: included, Missing: missing, Resources: count}, nil
}

func localizationPath(rel, lang string) bool {
	name := filepath.ToSlash(rel)
	return strings.HasPrefix(name, "base/localization/"+lang+"/") ||
		strings.HasPrefix(name, "ep1/localization/"+lang+"/")
}

func countBuildTargets(ctx ctxpkg.Context, translations, ported, source, locale string) (included, missing int, err error) {
	match := func(rel string) bool {
		return strings.HasSuffix(rel, ".xlf") || strings.HasSuffix(rel, ".csv")
	}
	phase, err := filewalk.Process(ctx, translations, progress.Verify, "XLIFF targets", match, func(rel string, phase *progress.Tracker) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".csv") {
			return fmt.Errorf("%s: the build translation tree must contain XLIFF, not CSV", rel)
		}
		units, rejected, err := readXLIFFUnits(filepath.Join(translations, rel))
		if err != nil {
			return err
		}
		missing += rejected
		if !slices.ContainsFunc(units, func(unit xliff.Unit) bool { return unit.Target != nil }) {
			phase.Advance()
			return nil
		}
		got := map[string]string{}
		if localizationPath(rel, source) {
			name, _ := swapSegment(rel, source, locale)
			resource := strings.TrimSuffix(name, ".xlf") + jsonExt
			// Import maps onscreens_final to onscreens, so the duplicate has
			// no independently supplied targets.
			if !isFinal(resource) {
				file, err := parseFile(filepath.Join(ported, resource))
				if err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				if file != nil {
					rows, _ := exportRows(file, &skipped{})
					for _, row := range rows {
						got[row.ID] = row.Source
					}
				}
			}
		}
		for _, unit := range units {
			target := xliff.Plain(unit.Target)
			if target == "" {
				continue
			}
			text, found := got[unit.ID]
			if !found && strings.HasSuffix(unit.ID, wolvenkit.MaleSuffix) {
				text = got[strings.TrimSuffix(unit.ID, wolvenkit.MaleSuffix)]
			}
			// Match the original CSV comparison's newline normalization.
			if strings.ReplaceAll(text, "\r\n", "\n") == strings.ReplaceAll(target, "\r\n", "\n") {
				included++
			} else {
				missing++
			}
		}
		phase.Advance()
		return nil
	})
	if err == nil {
		phase.Finish()
	}
	return included, missing, err
}

func packCyberpunk(ctx ctxpkg.Context, run func(ctxpkg.Context, ...string) error, work, ported, locale string) (string, int, error) {
	cook := filepath.Join(work, "cook")
	resources := filepath.Join(work, "localized_text")
	var inputs []string
	err := walkFiles(ported, func(rel string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !localizationPath(rel, locale) || !strings.HasSuffix(rel, jsonExt) {
			return nil
		}
		inputs = append(inputs, rel)
		return moveBuildResource(ported, cook, rel)
	})
	if err != nil {
		return "", 0, err
	}
	if len(inputs) == 0 {
		return "", 0, errors.New("no Cyberpunk resources to pack")
	}
	// --outpath flattens the tree. Cook in place, then pack from a separate
	// resource root containing only the newly compiled CR2W files.
	convert := progress.Start(ctx, progress.Convert, "CR2W", "", 0)
	if err := run(ctx, "convert", "deserialize", cook, "--pattern", "*.json.json", "--verbosity", "Quiet"); err != nil {
		return "", 0, fmt.Errorf("WolvenKit deserialize: %w", err)
	}
	convert.Finish()
	verify := progress.Start(ctx, progress.Verify, "CR2W", progress.Files, len(inputs))
	for _, input := range inputs {
		if err := ctx.Err(); err != nil {
			return "", 0, err
		}
		compiled := strings.TrimSuffix(input, ".json")
		if err := checkCR2W(filepath.Join(cook, compiled)); err != nil {
			return "", 0, fmt.Errorf("WolvenKit did not compile %s: %w", input, err)
		}
		if err := moveBuildResource(cook, resources, compiled); err != nil {
			return "", 0, err
		}
		verify.Advance()
	}
	verify.Finish()
	pack := progress.Start(ctx, progress.Package, locale, "", 0)
	if err := run(ctx, "pack", resources, "-o", work, "--verbosity", "Quiet"); err != nil {
		return "", 0, fmt.Errorf("WolvenKit pack: %w", err)
	}
	archive := resources + ".archive"
	info, err := os.Stat(archive)
	if err != nil {
		return "", 0, fmt.Errorf("WolvenKit did not create %s: %w", filepath.Base(archive), err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return "", 0, fmt.Errorf("WolvenKit did not create a nonempty archive at %s", archive)
	}
	pack.Finish()
	return archive, len(inputs), nil
}

func moveBuildResource(from, to, rel string) error {
	dst := filepath.Join(to, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.Rename(filepath.Join(from, rel), dst)
}

func checkCR2W(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	var magic [4]byte
	_, err = io.ReadFull(f, magic[:])
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	if string(magic[:]) != "CR2W" {
		return errors.New("invalid CR2W header")
	}
	return nil
}

func publishArchive(archive, output string) error {
	src, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer src.Close()
	if err := os.MkdirAll(filepath.Dir(output), 0o755); err != nil {
		return err
	}
	dst, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	if err := errors.Join(err, dst.Close()); err != nil {
		return errors.Join(err, os.Remove(output))
	}
	return nil
}
