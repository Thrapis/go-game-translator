package main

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

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
	"github.com/Thrapis/go-game-translator/internal/steamdepot/terminalqr"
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
	if err := requireNewOutput(*out); err != nil {
		return err
	}
	if *languages == "" {
		*languages = "en,ru,uk,pl"
		if *tracking {
			*languages = "en"
		}
	}
	requested := strings.Split(*languages, ",")
	for i, lang := range requested {
		lang = strings.TrimSpace(lang)
		if _, ok := gameLang[lang]; !ok {
			return fmt.Errorf("unknown project language %q", lang)
		}
		if *tracking && lang != "en" {
			return errors.New("SteamTracking only provides English; use the Steam depot or -in for reference languages")
		}
		requested[i] = lang
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var artwork func() error
	if *input != "" {
		if *vpk != "" {
			artwork = func() error {
				open := func(name string) (io.ReaderAt, error) {
					return os.Open(name)
				}
				if err := extractArtwork(ctx, *out, *vpk, "en", open); err != nil {
					return err
				}
				for _, lang := range requested {
					if !hasLocalizedArtwork(lang) {
						continue
					}
					index := filepath.Join(filepath.Dir(filepath.Dir(*vpk)), "citadel_"+gameLang[lang], filepath.Base(*vpk))
					if _, err := os.Stat(index); errors.Is(err, fs.ErrNotExist) {
						fmt.Fprintf(os.Stderr, "warn: %s artwork archive not installed: %s\n", lang, index)
						continue
					} else if err != nil {
						return err
					}
					if err := extractArtwork(ctx, *out, index, lang, open); err != nil {
						return fmt.Errorf("extract %s artwork: %w", lang, err)
					}
				}
				return nil
			}
		}
		count, err := extractLocal(ctx, *input, *out, requested, artwork)
		if err != nil {
			return err
		}
		fmt.Printf("extracted %d localization files from %s -> %s\n", count, *input, *out)
		return nil
	}

	client := &http.Client{Timeout: 45 * time.Second}
	var available []steamdepot.File
	var source string
	var download func(context.Context, string, []string) (string, error)
	if *tracking {
		snapshot, err := openTrackingSnapshot(ctx, client)
		if err != nil {
			return err
		}
		available, source, download = snapshot.files, "SteamTracking commit "+snapshot.commit, snapshot.download
	} else {
		openDepot := func(depotID uint32, manifestID uint64) (*steamdepot.Depot, error) {
			return steamdepot.OpenAnonymous(ctx, client, deadlockAppID, depotID, manifestID)
		}
		if *qr {
			login, err := steamdepot.NewQRLogin(client, func(challenge string) error {
				return terminalqr.Show(os.Stderr, challenge)
			}, *remember)
			if err != nil {
				return err
			}
			defer login.Close()
			openDepot = func(depotID uint32, manifestID uint64) (*steamdepot.Depot, error) {
				return login.Open(ctx, deadlockAppID, depotID, manifestID)
			}
		}
		depot, err := openDepot(deadlockDepotID, *manifest)
		if err != nil {
			if !*qr {
				return fmt.Errorf("open Deadlock's Steam depot: %w (use -qr with an account that has Deadlock access)", err)
			}
			return fmt.Errorf("open Deadlock's Steam depot: %w", err)
		}
		available, source, download = depot.Files(), fmt.Sprintf("Steam manifest %d", depot.ManifestID()), depot.Download
		artwork = func() error {
			if err := extractArtwork(ctx, *out, deadlockVPK, "en", func(name string) (io.ReaderAt, error) {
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
				if err := extractArtwork(ctx, *out, index, lang, func(name string) (io.ReaderAt, error) {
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
		return err
	}
	if *qr {
		fmt.Fprintf(os.Stderr, "Signed in. Downloading %d localization files from %s…\n", len(files), source)
	}
	if err := exportLocalization(ctx, *out, "temp", files, download, artwork); err != nil {
		return err
	}
	fmt.Printf("extracted %d localization files from %s -> %s\n", len(files), source, *out)
	return nil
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
	var available []steamdepot.File
	err = fs.WalkDir(tree, ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			available = append(available, steamdepot.File{Path: localizationPrefix + path})
		}
		return err
	})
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
	}
	if artwork != nil {
		return artwork()
	}
	return nil
}
