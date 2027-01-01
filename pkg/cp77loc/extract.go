package cp77loc

import (
	"bytes"
	ctxpkg "context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/wolvenkit"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const extractionLanguages = "cz-cz,en-us,ru-ru,pl-pl,ua-ua"

var stockLocales = map[string]struct{ language, suffix string }{
	"cz-cz": {"cs", "cs"}, "en-us": {"en", "en"}, "ru-ru": {"ru", "ru"},
	"pl-pl": {"pl", "pl"}, "ua-ua": {"uk", "ua"},
}

type localizationArchive struct {
	part, lang, suffix string
}

func (a localizationArchive) path() string {
	folder := "content"
	if a.part == "ep1" {
		folder = "ep1"
	}
	return path.Join("archive/pc", folder, "lang_"+a.suffix+"_text.archive")
}

func (a localizationArchive) localizationDir() string {
	return path.Join(a.part, "localization", a.lang)
}

func localizationArchives(languages string) ([]localizationArchive, error) {
	selection := strings.Split(languages, ",")
	seen := make(map[string]bool)
	for i, lang := range selection {
		lang = strings.TrimSpace(lang)
		if stockLocales[lang].suffix == "" || seen[lang] {
			return nil, fmt.Errorf("unknown or repeated localization language %q", lang)
		}
		selection[i], seen[lang] = lang, true
	}
	archives := make([]localizationArchive, 0, 2*len(selection))
	for _, part := range []string{"base", "ep1"} {
		for _, lang := range selection {
			archives = append(archives, localizationArchive{part: part, lang: lang, suffix: stockLocales[lang].suffix})
		}
	}
	return archives, nil
}

func cmdExtract(args []string) error {
	flags := flag.NewFlagSet("extract", flag.ContinueOnError)
	in := flags.String("in", "", "directory containing the archive/pc tree (required)")
	out := flags.String("out", "", "new WolvenKit JSON directory (required)")
	languages := flags.String("languages", extractionLanguages, "comma-separated localization language codes")
	wolvenkitCLI := flags.String("wolvenkit", "WolvenKit.CLI", "WolvenKit CLI executable")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *in == "" || *out == "" || flags.NArg() != 0 {
		return errors.New("extract requires -in and -out")
	}
	ctx, stop := signal.NotifyContext(ctxpkg.Background(), os.Interrupt)
	defer stop()
	return Extract(ctx, *in, *out, *languages, *wolvenkitCLI)
}

// Extract uncooks the selected localization archives using WolvenKit.CLI.
// Empty languages and executable values use the command's defaults.
func Extract(ctx ctxpkg.Context, in, out, languages, executable string) error {
	if in == "" || out == "" {
		return errors.New("extraction requires input and output directories")
	}
	if languages == "" {
		languages = extractionLanguages
	}
	if executable == "" {
		executable = "WolvenKit.CLI"
	}
	archives, err := localizationArchives(languages)
	if err != nil {
		return err
	}
	cli, err := exec.LookPath(executable)
	if err != nil {
		return fmt.Errorf("find WolvenKit CLI (use -wolvenkit to supply its path): %w", err)
	}
	return extractLocalization(ctx, in, out, archives, func(ctx ctxpkg.Context, in, out string, archive localizationArchive) error {
		pattern := `(?i)^` + strings.ReplaceAll(archive.localizationDir(), "/", `[/\\]`) + `[/\\].*\.json$|^[0-9]+(?:\.|$)`
		// WolvenKit only includes .json resources in batch uncook with --unbundle.
		command := exec.CommandContext(ctx, cli, "uncook", in, "--outpath", out, "--unbundle", "--serialize", "--regex", pattern)
		command.Stdout, command.Stderr = os.Stdout, os.Stderr
		return command.Run()
	})
}

func extractLocalization(ctx ctxpkg.Context, in, out string, archives []localizationArchive,
	uncook func(ctxpkg.Context, string, string, localizationArchive) error,
) (err error) {
	for _, archive := range archives {
		name := filepath.Join(in, filepath.FromSlash(archive.path()))
		info, err := os.Stat(name)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("expected a regular archive file: %s", name)
		}
	}
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return fmt.Errorf("create new export directory: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(out))
		}
	}()
	phase := progress.Start(ctx, progress.Extract, "", progress.Files, len(archives))
	for _, archive := range archives {
		name := filepath.Join(in, filepath.FromSlash(archive.path()))
		stage, err := os.MkdirTemp(out, ".wolvenkit-")
		if err != nil {
			return err
		}
		if err := uncook(ctx, name, stage, archive); err != nil {
			return fmt.Errorf("uncook %s: %w", archive.path(), err)
		}
		relative := filepath.FromSlash(archive.localizationDir())
		count, err := copyLocalizationExports(filepath.Join(stage, relative), filepath.Join(out, relative))
		if err != nil {
			return fmt.Errorf("validate %s export: %w", archive.path(), err)
		}
		resolved, unresolved, err := copyHashedExports(stage, filepath.Join(out, relative), archive)
		if err != nil {
			return fmt.Errorf("validate %s hash-named export: %w", archive.path(), err)
		}
		if err := os.RemoveAll(stage); err != nil {
			return err
		}
		fmt.Printf("%s: %d named resources (%d paths recovered from the subtitle index), %d unresolved paths\n",
			archive.localizationDir(), count+resolved, resolved, unresolved)
		phase.Advance()
	}
	phase.Finish()
	return nil
}

// WolvenKit writes resources it can't name at the root, using their path hash.
// Recover paths from the same archive's subtitle index where possible.
func copyHashedExports(stage, out string, archive localizationArchive) (resolved, unresolved int, err error) {
	entries, err := os.ReadDir(stage)
	if err != nil {
		return 0, 0, err
	}
	var paths map[uint64]string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".json") {
			continue
		}
		if !strings.HasSuffix(name, jsonExt) {
			if _, err := os.Stat(filepath.Join(stage, name+".json")); err != nil {
				return 0, 0, fmt.Errorf("missing serialization for %s: %w", name, err)
			}
			continue
		}
		hash, err := strconv.ParseUint(strings.TrimSuffix(name, jsonExt), 10, 64)
		if err != nil {
			return 0, 0, fmt.Errorf("unexpected resource at archive root: %s", name)
		}
		if paths == nil {
			paths, err = subtitleIndexPaths(out, archive)
			if err != nil {
				return 0, 0, err
			}
		}
		data, err := os.ReadFile(filepath.Join(stage, name))
		if err != nil {
			return 0, 0, err
		}
		if _, err := wolvenkit.Parse(data); err != nil {
			return 0, 0, fmt.Errorf("%s: %w", name, err)
		}
		if rel := paths[hash]; rel != "" {
			destination := filepath.Join(out, rel)
			_, err := os.Lstat(destination)
			if errors.Is(err, os.ErrNotExist) {
				if err := writeFile(destination, data); err != nil {
					return 0, 0, err
				}
				resolved++
				continue
			}
			if err != nil {
				return 0, 0, err
			}
		}
		if err := writeFile(filepath.Join(out, "_unresolved", name), data); err != nil {
			return 0, 0, err
		}
		unresolved++
	}
	return resolved, unresolved, nil
}

func subtitleIndexPaths(out string, archive localizationArchive) (map[uint64]string, error) {
	paths := make(map[uint64]string)
	index := filepath.Join(out, "subtitles", "subtitles"+jsonExt)
	data, err := os.ReadFile(index)
	if errors.Is(err, os.ErrNotExist) {
		return paths, nil
	}
	if err != nil {
		return nil, err
	}
	var document struct {
		Data struct {
			RootChunk struct {
				Root struct {
					Data struct {
						Entries []struct {
							SubtitleFile struct {
								DepotPath struct {
									Storage string          `json:"$storage"`
									Value   json.RawMessage `json:"$value"`
								}
							}
						}
					}
				}
			}
		}
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF")), &document); err != nil {
		return nil, fmt.Errorf("read subtitle index %s: %w", index, err)
	}

	prefix := archive.localizationDir() + "/"
	for _, entry := range document.Data.RootChunk.Root.Data.Entries {
		depot := entry.SubtitleFile.DepotPath
		if depot.Storage != "string" {
			continue
		}
		var name string
		if err := json.Unmarshal(depot.Value, &name); err != nil {
			return nil, fmt.Errorf("read depot path in %s: %w", index, err)
		}
		name = strings.ToLower(strings.ReplaceAll(name, `\`, "/"))
		rel, ok := strings.CutPrefix(name, prefix)
		if !ok || !strings.HasPrefix(rel, "subtitles/") || !strings.HasSuffix(rel, ".json") {
			continue
		}
		local, err := filepath.Localize(rel + ".json")
		if err != nil {
			continue
		}
		hasher := fnv.New64a()
		_, _ = hasher.Write([]byte(strings.ReplaceAll(name, "/", `\`)))
		hash := hasher.Sum64()
		if previous, found := paths[hash]; found && previous != local {
			// An empty value marks an ambiguous hash, even if it recurs.
			paths[hash] = ""
		} else {
			paths[hash] = local
		}
	}
	return paths, nil
}

func copyLocalizationExports(root, out string) (int, error) {
	var count int
	hasText := false
	err := walkFiles(root, func(rel string) error {
		if !strings.HasSuffix(rel, ".json") {
			return nil
		}
		name := filepath.Join(root, rel)
		if !strings.HasSuffix(rel, jsonExt) {
			if _, err := os.Stat(name + ".json"); err != nil {
				return fmt.Errorf("missing serialization for %s: %w", rel, err)
			}
			return nil
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		file, err := wolvenkit.Parse(data)
		if err != nil {
			return fmt.Errorf("%s: %w", rel, err)
		}
		for _, entry := range file.Entries {
			hasText = hasText || entry.Female != "" || entry.Male != ""
		}
		if err := writeFile(filepath.Join(out, rel), data); err != nil {
			return err
		}
		count++
		return nil
	})
	if err != nil {
		return 0, err
	}
	if !hasText {
		return 0, fmt.Errorf("no localization text exported in %s", root)
	}
	return count, nil
}
