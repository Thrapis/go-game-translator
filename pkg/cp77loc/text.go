package cp77loc

import (
	ctxpkg "context"
	"crypto/sha1"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// TextLocales returns the stock folders needed for the Russian-source
// Belarusian workflow: source, caller-selected destination and references.
// Reference codes are XLIFF language codes (for example uk or en).
func TextLocales(destination string, references []string) ([]string, error) {
	if stockLocales[destination].suffix == "" || destination == buildSource {
		return nil, fmt.Errorf("unsupported Cyberpunk destination locale %q", destination)
	}
	locales := []string{buildSource, destination}
	seen := map[string]bool{}
	for _, lang := range references {
		locale := referenceLocale(lang)
		if locale == "" || locale == buildSource || seen[lang] {
			return nil, fmt.Errorf("invalid Cyberpunk reference language %q", lang)
		}
		seen[lang] = true
		if locale != destination {
			locales = append(locales, locale)
		}
	}
	slices.Sort(locales)
	return locales, nil
}

func referenceLocale(lang string) string {
	for locale, spec := range stockLocales {
		if spec.language == lang {
			return locale
		}
	}
	return ""
}

// ExportTextXLIFF writes source-only XLIFF under out/be and requested official
// references under out/<language>, with the same resource paths and IDs. The
// caller supplies the destination locale used to recover missing subtitle text.
// Out must be a new directory.
func ExportTextXLIFF(ctx ctxpkg.Context, raw, out, destination string, references []string) error {
	if raw == "" || out == "" {
		return errors.New("Cyberpunk XLIFF export requires input and output directories")
	}
	locales, err := TextLocales(destination, references)
	if err != nil {
		return err
	}
	if _, err := rawTextPaths(ctx, raw, locales); err != nil {
		return err
	}
	return newTextDirectory(out, func() error {
		source := func(rel string) bool { return localizationPath(rel, buildSource) && isSourceResource(rel) }
		for _, lang := range append([]string{"be"}, references...) {
			if err := exportStockXLIFF(ctx, ReferenceOptions{
				Input: raw, Output: filepath.Join(out, lang), SourceDir: buildSource,
				SourceLang: "ru", ReferenceDir: referenceLocale(lang), TargetLang: lang, ExtraFrom: destination,
			}, source); err != nil {
				return err
			}
		}
		return ctx.Err()
	})
}

// StagedFile describes a copied file. Path is slash-separated and relative to
// the output root; Fingerprint is the lowercase SHA-1 of the copied bytes.
type StagedFile struct {
	Path, Fingerprint string
	Size              int64
}

// StageInstalledArchives copies only selected game-relative text archives to a
// new directory. Its fingerprints are comparable with Steam manifest hashes.
func StageInstalledArchives(ctx ctxpkg.Context, installed, out string, locales []string) ([]StagedFile, error) {
	archives, err := selectedArchives(locales)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, archive := range archives {
		paths = append(paths, archive.path())
	}
	return stageTextFiles(ctx, installed, out, paths)
}

// StageRawText copies only selected WolvenKit JSON resources to a new directory.
func StageRawText(ctx ctxpkg.Context, raw, out string, locales []string) ([]StagedFile, error) {
	paths, err := rawTextPaths(ctx, raw, locales)
	if err != nil {
		return nil, err
	}
	return stageTextFiles(ctx, raw, out, paths)
}

func rawTextPaths(ctx ctxpkg.Context, raw string, locales []string) ([]string, error) {
	if raw == "" {
		return nil, errors.New("Cyberpunk raw text staging requires an input directory")
	}
	archives, err := selectedArchives(locales)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(raw)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var paths []string
	for _, archive := range archives {
		start := len(paths)
		dir := archive.localizationDir()
		err := fs.WalkDir(root.FS(), dir, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if !entry.IsDir() && isJSONResource(name) {
				if !entry.Type().IsRegular() {
					return fmt.Errorf("not a regular localization file: %s", name)
				}
				paths = append(paths, name)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		if len(paths) == start {
			return nil, fmt.Errorf("no Cyberpunk text in %s", dir)
		}
	}
	return paths, nil
}

func stageTextFiles(ctx ctxpkg.Context, input, out string, paths []string) ([]StagedFile, error) {
	if input == "" || out == "" {
		return nil, errors.New("Cyberpunk staging requires input and output directories")
	}
	root, err := os.OpenRoot(input)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	slices.Sort(paths)
	files := make([]StagedFile, 0, len(paths))
	err = newTextDirectory(out, func() error {
		phase := progress.Start(ctx, progress.Extract, "stage text files", progress.Files, len(paths))
		for _, name := range paths {
			if err := ctx.Err(); err != nil {
				return err
			}
			file, err := copyTextFile(ctx, root, out, name)
			if err != nil {
				return fmt.Errorf("stage %s: %w", name, err)
			}
			files = append(files, file)
			phase.Advance()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		phase.Finish()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return files, nil
}

func copyTextFile(ctx ctxpkg.Context, root *os.Root, out, name string) (StagedFile, error) {
	rel, err := filepath.Localize(name)
	if err != nil {
		return StagedFile{}, err
	}
	info, err := root.Stat(rel)
	if err != nil {
		return StagedFile{}, err
	}
	if !info.Mode().IsRegular() {
		return StagedFile{}, fmt.Errorf("expected a regular file")
	}
	src, err := root.Open(rel)
	if err != nil {
		return StagedFile{}, err
	}
	defer src.Close()
	dstName := filepath.Join(out, rel)
	if err := os.MkdirAll(filepath.Dir(dstName), 0755); err != nil {
		return StagedFile{}, err
	}
	dst, err := os.OpenFile(dstName, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return StagedFile{}, err
	}
	hash := sha1.New() // Match the Steam manifest fingerprint format.
	n, err := io.Copy(io.MultiWriter(dst, hash), textReader{ctx, src})
	if err := errors.Join(err, dst.Close()); err != nil {
		return StagedFile{}, err
	}
	return StagedFile{Path: name, Fingerprint: fmt.Sprintf("%x", hash.Sum(nil)), Size: n}, nil
}

type textReader struct {
	ctx ctxpkg.Context
	io.Reader
}

func (r textReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(b)
}

func newTextDirectory(out string, work func() error) error {
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	if err := work(); err != nil {
		return errors.Join(err, os.RemoveAll(out))
	}
	return nil
}
