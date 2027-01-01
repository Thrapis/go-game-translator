package cp77loc

import (
	ctxpkg "context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

// SteamTextOptions selects base and Phantom Liberty text archives. Empty
// Locales selects all supported locales. OpenDepot defaults to anonymous
// access; pass a Steam Guard session's Open method to use an authorized login.
type SteamTextOptions struct {
	Locales                             []string
	BaseManifestID, ExpansionManifestID uint64
	OpenDepot                           steamdepot.OpenFunc
}

// SteamTextFile describes a selected archive in a pinned Steam manifest.
type SteamTextFile struct {
	steamdepot.FileInfo
	DepotID    uint32
	ManifestID uint64
}

// SteamText is a pinned, text-only selection across the two Steam depots.
type SteamText struct {
	files      []SteamTextFile
	selections []steamdepot.Selection
}

// InspectSteamText selects archives using manifest metadata only.
func InspectSteamText(ctx ctxpkg.Context, opts SteamTextOptions) (*SteamText, error) {
	locales := opts.Locales
	if len(locales) == 0 {
		locales = slices.Sorted(maps.Keys(stockLocales))
	}
	archives, err := selectedArchives(locales)
	if err != nil {
		return nil, err
	}
	open := opts.OpenDepot
	if open == nil {
		client := &http.Client{Timeout: 45 * time.Second}
		open = func(ctx ctxpkg.Context, app, depot uint32, manifest uint64) (*steamdepot.Depot, error) {
			return steamdepot.OpenAnonymous(ctx, client, app, depot, manifest)
		}
	}
	text := &SteamText{}
	for _, spec := range []struct {
		part       string
		app, depot uint32
		manifest   uint64
	}{
		{"base", 1091500, 1091501, opts.BaseManifestID},
		{"ep1", 2138330, 2138330, opts.ExpansionManifestID},
	} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		depot, err := open(ctx, spec.app, spec.depot, spec.manifest)
		if err != nil {
			return nil, fmt.Errorf("open Cyberpunk %s text depot: %w", spec.part, err)
		}
		selection := steamdepot.Selection{Depot: depot}
		for _, archive := range archives {
			if archive.part != spec.part {
				continue
			}
			file, err := depot.FileInfo(archive.path())
			if err != nil {
				return nil, fmt.Errorf("select Cyberpunk %s text for %s from depot %d, manifest %d: %w",
					spec.part, archive.lang, spec.depot, depot.ManifestID(), err)
			}
			selection.Paths = append(selection.Paths, file.Path)
			text.files = append(text.files, SteamTextFile{file, spec.depot, depot.ManifestID()})
		}
		text.selections = append(text.selections, selection)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return text, nil
}

// Files returns a copy in stable path order. No content is fetched.
func (s *SteamText) Files() []SteamTextFile {
	files := slices.Clone(s.files)
	slices.SortFunc(files, func(a, b SteamTextFile) int { return strings.Compare(a.Path, b.Path) })
	return files
}

// Download downloads and verifies the selected archives into a new directory
// under parent, preserving game-relative paths for Extract. The caller owns it.
func (s *SteamText) Download(ctx ctxpkg.Context, parent string) (string, error) {
	return steamdepot.DownloadSelected(ctx, parent, s.selections)
}

func selectedArchives(locales []string) ([]localizationArchive, error) {
	if len(locales) == 0 {
		return localizationArchives(extractionLanguages)
	}
	for _, locale := range locales {
		if strings.Contains(locale, ",") || strings.TrimSpace(locale) == "" {
			return nil, fmt.Errorf("invalid Cyberpunk locale %q", locale)
		}
	}
	ordered := slices.Clone(locales)
	for i := range ordered {
		ordered[i] = strings.TrimSpace(ordered[i])
	}
	slices.Sort(ordered)
	return localizationArchives(strings.Join(ordered, ","))
}
