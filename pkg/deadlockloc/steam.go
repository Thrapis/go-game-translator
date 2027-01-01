package deadlockloc

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

// SteamTextOptions selects Deadlock's text manifest and project languages.
// Empty Languages selects English, Russian, Ukrainian and Polish.
// OpenDepot defaults to anonymous access.
type SteamTextOptions struct {
	Languages  []string
	ManifestID uint64
	OpenDepot  steamdepot.OpenFunc
}

// SteamTextFile describes a depot file and its path in the staged language tree.
type SteamTextFile struct {
	steamdepot.FileInfo
	RelativePath string
}

// SteamText is a pinned selection from Deadlock's text depot.
type SteamText struct {
	depot    *steamdepot.Depot
	selected []localizationFile
	files    []SteamTextFile
}

// InspectSteamText reads only the text manifest. It does not open an artwork
// depot or download localization file contents.
func InspectSteamText(ctx context.Context, opts SteamTextOptions) (*SteamText, error) {
	languages, err := extractionLanguages(opts.Languages, false)
	if err != nil {
		return nil, err
	}
	open := opts.OpenDepot
	if open == nil {
		client := &http.Client{Timeout: 45 * time.Second}
		open = func(ctx context.Context, app, depot uint32, manifest uint64) (*steamdepot.Depot, error) {
			return steamdepot.OpenAnonymous(ctx, client, app, depot, manifest)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	depot, err := open(ctx, deadlockAppID, deadlockDepotID, opts.ManifestID)
	if err != nil {
		return nil, fmt.Errorf("open Deadlock text depot: %w", err)
	}
	selected, err := selectLocalization(depot.Files(), languages)
	if err != nil {
		return nil, err
	}
	if err := validateGroups(selected); err != nil {
		return nil, err
	}
	files := make([]SteamTextFile, 0, len(selected))
	for _, file := range selected {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		info, err := depot.FileInfo(file.source)
		if err != nil {
			return nil, err
		}
		files = append(files, SteamTextFile{info, file.target})
	}
	return &SteamText{depot: depot, selected: selected, files: files}, nil
}

// ManifestID identifies the pinned text manifest.
func (s *SteamText) ManifestID() uint64 { return s.depot.ManifestID() }

// Files returns a copy in stable depot path order. No content is fetched.
func (s *SteamText) Files() []SteamTextFile { return append([]SteamTextFile(nil), s.files...) }

// Download verifies and stages selected text into a new language tree at out.
// Temporary depot files are placed under stagingParent (output parent if empty).
func (s *SteamText) Download(ctx context.Context, out, stagingParent string) error {
	if out == "" {
		return errors.New("Deadlock text download requires an output directory")
	}
	if err := requireNewOutput(out); err != nil {
		return err
	}
	if stagingParent == "" {
		stagingParent = filepath.Dir(out)
	}
	return exportLocalization(ctx, out, stagingParent, s.selected, func(ctx context.Context, parent string, paths []string) (string, error) {
		return steamdepot.DownloadSelected(ctx, parent, []steamdepot.Selection{{Depot: s.depot, Paths: paths}})
	}, nil)
}

// StageText copies selected languages from a grouped text tree (with or without
// a text/ directory) to a new language tree. Paths are relative to out and use
// slash separators. For ungrouped installed resource/localization, use Extract.
func StageText(ctx context.Context, input, out string, languages []string) ([]string, error) {
	if input == "" || out == "" {
		return nil, errors.New("Deadlock text staging requires input and output directories")
	}
	if err := requireNewOutput(out); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(localizationRoot(input))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	selected, err := discoverText(ctx, root.FS(), languages)
	if err != nil {
		return nil, err
	}
	if err := writeLocalization(ctx, out, root.FS(), selected, nil); err != nil {
		return nil, err
	}
	return textPaths(selected), nil
}

// DiscoverText lists the same grouped localization files selected by StageText
// without opening their contents, relative to the language tree.
func DiscoverText(ctx context.Context, input string, languages []string) ([]string, error) {
	if input == "" {
		return nil, errors.New("Deadlock text discovery requires an input directory")
	}
	root, err := os.OpenRoot(localizationRoot(input))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	selected, err := discoverText(ctx, root.FS(), languages)
	if err != nil {
		return nil, err
	}
	return textPaths(selected), nil
}

func discoverText(ctx context.Context, tree fs.FS, languages []string) ([]localizationFile, error) {
	languages, err := extractionLanguages(languages, false)
	if err != nil {
		return nil, err
	}
	var selected []localizationFile
	for _, lang := range languages {
		files, err := localTextEntries(ctx, tree, lang)
		if err != nil {
			return nil, err
		}
		chosen, err := selectLocalization(files, []string{lang})
		if err != nil {
			return nil, err
		}
		for _, file := range chosen {
			selected = append(selected, localizationFile{source: file.target, target: file.target})
		}
	}
	if err := validateGroups(selected); err != nil {
		return nil, err
	}
	return selected, nil
}

func textPaths(selected []localizationFile) []string {
	paths := make([]string, 0, len(selected))
	for _, file := range selected {
		paths = append(paths, file.target)
	}
	return paths
}
