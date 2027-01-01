package deadlockloc

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Thrapis/go-game-translator/internal/steamdepot/terminalqr"
	"github.com/Thrapis/go-game-translator/pkg/progress"
	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

const (
	deadlockAppID          = 1422450
	deadlockDepotID        = 1422456
	deadlockArtworkDepotID = 1422451
	localizationPrefix     = "game/citadel/resource/localization/"
)

type localizationFile struct {
	source string
	target string
}

func runExtract(args []string) error {
	flags := flag.NewFlagSet("extract", flag.ContinueOnError)
	out := flags.String("out", "", "new project directory (required)")
	languages := flags.String("languages", "", "comma-separated project language codes (default: en,ru,uk,pl; tracking: en)")
	manifest := flags.Uint64("manifest", 0, "Steam manifest ID (default: current public manifest)")
	qr := flags.Bool("qr", false, "sign in to Steam using a QR code")
	remember := flags.Bool("remember", false, "reuse or save a Steam Guard login in Windows Credential Manager (requires -qr)")
	tracking := flags.Bool("tracking", false, "fetch the latest English snapshot from SteamTracking on GitHub")
	input := flags.String("in", "", "local copy of Deadlock's resource/localization directory")
	vpk := flags.String("vpk", "", "local pak01_dir.vpk index and adjacent numbered archives (with -in)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *remember && (!*qr || *tracking || *input != "") {
		return errors.New("extract -remember requires Steam QR sign-in (-qr)")
	}
	if *out == "" || flags.NArg() != 0 || (*tracking && (*manifest != 0 || *qr)) ||
		(*input != "" && (*tracking || *manifest != 0 || *qr)) || (*vpk != "" && *input == "") {
		flags.Usage()
		return errors.New("extract requires -out; -vpk requires -in and -qr/-manifest apply only to Steam downloads")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	opts := ExtractOptions{
		Output: *out, InstalledLocalization: *input, InstalledVPK: *vpk,
		Tracking: *tracking, ManifestID: *manifest, Remember: *remember,
		StagingParent: "temp", Progress: os.Stderr,
	}
	if *languages != "" {
		opts.Languages = strings.Split(*languages, ",")
	}
	if *qr {
		opts.ShowQR = func(challenge string) error { return terminalqr.Show(os.Stderr, challenge) }
	}
	result, err := Extract(ctx, opts)
	if err != nil {
		return err
	}
	fmt.Printf("extracted %d localization files from %s -> %s\n", result.Files, result.Source, opts.Output)
	return nil
}

// ExtractOptions selects installed files, the Steam depot, or the English-only
// SteamTracking snapshot. For Steam, ShowQR displays the Steam Guard challenge;
// when absent, access is anonymous. Progress is optional.
type ExtractOptions struct {
	Output, InstalledLocalization, InstalledVPK, StagingParent string
	Languages                                                  []string
	ManifestID                                                 uint64
	Tracking, Remember                                         bool
	ShowQR                                                     func(challenge string) error
	Progress                                                   io.Writer
}

// ExtractResult identifies the source and number of extracted text files.
type ExtractResult struct {
	Source string
	Files  int
}

// Extract stages localization and available artwork in a new project folder.
func Extract(ctx context.Context, opts ExtractOptions) (ExtractResult, error) {
	if opts.Output == "" || (opts.Tracking && (opts.ManifestID != 0 || opts.ShowQR != nil)) ||
		(opts.InstalledLocalization != "" && (opts.Tracking || opts.ManifestID != 0 || opts.ShowQR != nil)) ||
		(opts.InstalledVPK != "" && opts.InstalledLocalization == "") || (opts.Remember && opts.ShowQR == nil) {
		return ExtractResult{}, errors.New("invalid Deadlock extraction options")
	}
	if err := ctx.Err(); err != nil {
		return ExtractResult{}, err
	}
	if err := requireNewOutput(opts.Output); err != nil {
		return ExtractResult{}, err
	}
	if opts.StagingParent == "" {
		opts.StagingParent = os.TempDir()
	}
	if opts.Progress == nil {
		opts.Progress = io.Discard
	}
	requested, err := extractionLanguages(opts.Languages, opts.Tracking)
	if err != nil {
		return ExtractResult{}, err
	}

	var artwork func() error
	if opts.InstalledLocalization != "" {
		if opts.InstalledVPK != "" {
			artwork = func() error {
				open := func(name string) (io.ReaderAt, error) {
					return os.Open(name)
				}
				if err := extractArtwork(ctx, opts.Output, opts.InstalledVPK, "en", open); err != nil {
					return err
				}
				for _, lang := range requested {
					if !hasLocalizedArtwork(lang) {
						continue
					}
					index := filepath.Join(filepath.Dir(filepath.Dir(opts.InstalledVPK)), "citadel_"+gameLang[lang], filepath.Base(opts.InstalledVPK))
					if _, err := os.Stat(index); errors.Is(err, fs.ErrNotExist) {
						fmt.Fprintf(opts.Progress, "warn: %s artwork archive not installed: %s\n", lang, index)
						continue
					} else if err != nil {
						return err
					}
					if err := extractArtwork(ctx, opts.Output, index, lang, open); err != nil {
						return fmt.Errorf("extract %s artwork: %w", lang, err)
					}
				}
				return nil
			}
		}
		count, err := extractLocal(ctx, opts.InstalledLocalization, opts.Output, requested, artwork)
		if err != nil {
			return ExtractResult{}, err
		}
		return ExtractResult{Source: opts.InstalledLocalization, Files: count}, nil
	}

	client := &http.Client{Timeout: 45 * time.Second}
	var available []steamdepot.File
	var source string
	var download func(context.Context, string, []string) (string, error)
	if opts.Tracking {
		snapshot, err := openTrackingSnapshot(ctx, client)
		if err != nil {
			return ExtractResult{}, err
		}
		available, source, download = snapshot.files, "SteamTracking commit "+snapshot.commit, snapshot.download
	} else {
		openDepot := func(depotID uint32, manifestID uint64) (*steamdepot.Depot, error) {
			return steamdepot.OpenAnonymous(ctx, client, deadlockAppID, depotID, manifestID)
		}
		if opts.ShowQR != nil {
			login, err := steamdepot.NewQRLogin(client, opts.ShowQR, opts.Remember)
			if err != nil {
				return ExtractResult{}, err
			}
			defer login.Close()
			openDepot = func(depotID uint32, manifestID uint64) (*steamdepot.Depot, error) {
				return login.Open(ctx, deadlockAppID, depotID, manifestID)
			}
		}
		depot, err := openDepot(deadlockDepotID, opts.ManifestID)
		if err != nil {
			if opts.ShowQR == nil {
				return ExtractResult{}, fmt.Errorf("open Deadlock's Steam depot: %w (use Steam Guard QR sign-in with an account that has Deadlock access)", err)
			}
			return ExtractResult{}, fmt.Errorf("open Deadlock's Steam depot: %w", err)
		}
		available, source, download = depot.Files(), fmt.Sprintf("Steam manifest %d", depot.ManifestID()), depot.Download
		artwork = func() error {
			if err := extractArtwork(ctx, opts.Output, deadlockVPK, "en", func(name string) (io.ReaderAt, error) {
				return depot.OpenFile(ctx, name)
			}); err != nil {
				return err
			}
			var localized *steamdepot.Depot
			for _, lang := range requested {
				if !hasLocalizedArtwork(lang) {
					continue
				}
				if localized == nil {
					var err error
					localized, err = openDepot(deadlockArtworkDepotID, 0)
					if err != nil {
						return fmt.Errorf("open Deadlock's localized artwork depot: %w", err)
					}
				}
				index := "game/citadel_" + gameLang[lang] + "/pak01_dir.vpk"
				if err := extractArtwork(ctx, opts.Output, index, lang, func(name string) (io.ReaderAt, error) {
					return localized.OpenFile(ctx, name)
				}); err != nil {
					return fmt.Errorf("extract %s artwork: %w", lang, err)
				}
			}
			return nil
		}
	}
	files, err := selectLocalization(available, requested)
	if err != nil {
		return ExtractResult{}, err
	}
	if opts.ShowQR != nil {
		fmt.Fprintf(opts.Progress, "Signed in. Downloading %d localization files from %s…\n", len(files), source)
	}
	if err := exportLocalization(ctx, opts.Output, opts.StagingParent, files, download, artwork); err != nil {
		return ExtractResult{}, err
	}
	return ExtractResult{Source: source, Files: len(files)}, nil
}

func extractionLanguages(languages []string, tracking bool) ([]string, error) {
	if len(languages) == 0 {
		languages = []string{"en", "ru", "uk", "pl"}
		if tracking {
			languages = []string{"en"}
		}
	}
	requested := make([]string, 0, len(languages))
	seen := make(map[string]bool)
	for _, lang := range languages {
		lang = strings.TrimSpace(lang)
		if _, ok := gameLang[lang]; !ok {
			return nil, fmt.Errorf("unknown project language %q", lang)
		}
		if tracking && lang != "en" {
			return nil, errors.New("SteamTracking only provides English; use the Steam depot or -in for reference languages")
		}
		if !seen[lang] {
			seen[lang] = true
			requested = append(requested, lang)
		}
	}
	return requested, nil
}

func hasLocalizedArtwork(lang string) bool {
	return lang == "ru" || lang == "uk" || lang == "pl"
}

func extractLocal(ctx context.Context, input, out string, languages []string, artwork func() error) (int, error) {
	root, err := os.OpenRoot(input)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	tree := root.FS()
	available, err := localTextEntries(ctx, tree, ".")
	if err != nil {
		return 0, err
	}
	files, err := selectLocalization(available, languages)
	if err != nil {
		return 0, err
	}
	for i := range files {
		files[i].source = strings.TrimPrefix(files[i].source, localizationPrefix)
	}
	return len(files), writeLocalization(ctx, out, tree, files, artwork)
}

func localTextEntries(ctx context.Context, tree fs.FS, dir string) ([]steamdepot.File, error) {
	var available []steamdepot.File
	err := fs.WalkDir(tree, dir, func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.Type().IsRegular() {
			rel := strings.TrimPrefix(name, dir+"/")
			available = append(available, steamdepot.File{Path: localizationPrefix + rel})
		}
		return nil
	})
	return available, err
}

func validateGroups(files []localizationFile) error {
	groups := make(map[string]string)
	for _, file := range files {
		lang, _, _ := strings.Cut(file.target, "/")
		base := path.Base(file.target)
		group := strings.ToLower(lang + "/" + strings.TrimSuffix(base, "_"+gameLang[lang]+".txt"))
		if previous, ok := groups[group]; ok {
			return fmt.Errorf("%s and %s would produce the same XLIFF group", previous, file.target)
		}
		groups[group] = file.target
	}
	return nil
}

func selectLocalization(available []steamdepot.File, languages []string) ([]localizationFile, error) {
	suffixes := make(map[string]string, len(languages))
	for _, lang := range languages {
		suffixes["_"+gameLang[lang]+".txt"] = lang
	}
	found := make(map[string]bool, len(suffixes))
	targets := make(map[string]bool)
	var files []localizationFile
	for _, file := range available {
		rel, ok := strings.CutPrefix(file.Path, localizationPrefix)
		base := path.Base(rel)
		if !ok || strings.HasPrefix(base, "closecaption_") {
			continue
		}
		suffixAt := strings.LastIndexByte(base, '_')
		if suffixAt < 0 {
			continue
		}
		lang, ok := suffixes[base[suffixAt:]]
		if !ok {
			continue
		}
		if !fs.ValidPath(rel) || strings.ContainsAny(rel, "\\:\x00") {
			return nil, fmt.Errorf("invalid localization path %q", file.Path)
		}
		for _, part := range strings.Split(rel, "/") {
			if strings.TrimRight(part, " .") != part {
				return nil, fmt.Errorf("invalid localization path %q", file.Path)
			}
		}
		target := lang + "/" + rel
		if _, err := filepath.Localize(target); err != nil {
			return nil, fmt.Errorf("invalid localization path %q: %w", file.Path, err)
		}
		key := strings.ToLower(target)
		if targets[key] {
			return nil, fmt.Errorf("duplicate localization path %q", target)
		}
		targets[key], found[lang] = true, true
		files = append(files, localizationFile{file.Path, target})
	}
	for _, lang := range languages {
		if !found[lang] {
			return nil, fmt.Errorf("no Deadlock localization files for %s", lang)
		}
	}
	return files, nil
}

func requireNewOutput(out string) error {
	if _, err := os.Lstat(out); err == nil {
		return fmt.Errorf("output %s already exists; choose a new project directory", out)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func exportLocalization(ctx context.Context, out, temp string, files []localizationFile,
	download func(context.Context, string, []string) (string, error), artwork func() error,
) (err error) {
	if err := os.MkdirAll(temp, 0700); err != nil {
		return err
	}
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.source
	}
	stage, err := download(ctx, temp, paths)
	if err != nil {
		return err
	}
	defer func() {
		if cleanupErr := os.RemoveAll(stage); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("clean up depot staging directory: %w", cleanupErr))
		}
	}()
	return writeLocalization(ctx, out, os.DirFS(stage), files, artwork)
}

func writeLocalization(ctx context.Context, out string, input fs.FS, files []localizationFile, artwork func() error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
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
	phase := progress.Start(ctx, progress.Extract, "text", progress.Files, len(files))
	for _, file := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := fs.ReadFile(input, file.source)
		if err != nil {
			return err
		}
		target := filepath.Join(out, filepath.FromSlash(file.target))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0644); err != nil {
			return err
		}
		phase.Advance()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.Finish()
	if artwork != nil {
		return artwork()
	}
	return nil
}
