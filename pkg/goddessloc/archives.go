package goddessloc

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
	"github.com/Thrapis/go-game-translator/pkg/unrealloc"
)

const (
	goddessAppID   = 4150720
	goddessDepotID = 4150721
	paksDir        = "PUKEY_GODDESS_SHOT_TRICK/Content/Paks"
	stockStem      = paksDir + "/PUKEY_GODDESS_SHOT_TRICK-Windows"
	textPrefix     = "DA_LocalizeTextData_"
	configEntry    = "PUKEY_GODDESS_SHOT_TRICK/Config/DefaultGame.ini"
)

// Archives identifies an IoStore pair and its companion Pak. ExtractText only
// needs the TOC and Container; Build also needs the Pak for its stock config.
type Archives struct {
	TOC, Container, Pak string
}

// DiscoverArchives finds the stock archives under a game install or a directory
// returned by SteamText.Download, without loading their contents.
func DiscoverArchives(game string) (Archives, error) {
	if game == "" {
		return Archives{}, errors.New("Goddess archive discovery requires a game directory")
	}
	stem := filepath.Join(game, filepath.FromSlash(stockStem))
	archives := Archives{stem + ".utoc", stem + ".ucas", stem + ".pak"}
	for _, name := range []string{archives.TOC, archives.Container, archives.Pak} {
		info, err := os.Stat(name)
		if err != nil {
			return Archives{}, err
		}
		if !info.Mode().IsRegular() {
			return Archives{}, fmt.Errorf("expected a regular Goddess archive: %s", name)
		}
	}
	return archives, nil
}

// SteamTextOptions pins the Windows manifest when ManifestID is nonzero.
// OpenDepot defaults to anonymous access.
type SteamTextOptions struct {
	ManifestID uint64
	OpenDepot  steamdepot.OpenFunc
}

// SteamText is a pinned selection of the stock archives required by the text
// workflow. Steam stores text in the shared game container, not a text depot.
type SteamText struct {
	depot *steamdepot.Depot
	files []steamdepot.FileInfo
}

// InspectSteamText reads the manifest metadata without fetching archive content.
func InspectSteamText(ctx context.Context, opts SteamTextOptions) (*SteamText, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	open := opts.OpenDepot
	if open == nil {
		client := &http.Client{Timeout: 45 * time.Second}
		open = func(ctx context.Context, app, depot uint32, manifest uint64) (*steamdepot.Depot, error) {
			return steamdepot.OpenAnonymous(ctx, client, app, depot, manifest)
		}
	}
	depot, err := open(ctx, goddessAppID, goddessDepotID, opts.ManifestID)
	if err != nil {
		return nil, fmt.Errorf("open Goddess Windows depot: %w", err)
	}
	text := &SteamText{depot: depot}
	for _, ext := range []string{".pak", ".ucas", ".utoc"} {
		file, err := depot.FileInfo(stockStem + ext)
		if err != nil {
			return nil, err
		}
		text.files = append(text.files, file)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return text, nil
}

// ManifestID identifies the pinned Windows manifest.
func (s *SteamText) ManifestID() uint64 { return s.depot.ManifestID() }

// Files returns a copy in stable depot path order. No content is fetched.
func (s *SteamText) Files() []steamdepot.FileInfo { return slices.Clone(s.files) }

// Download verifies and stages selected archives below parent. The caller owns
// the returned directory, which can be passed to DiscoverArchives.
func (s *SteamText) Download(ctx context.Context, parent string) (string, error) {
	var paths []string
	for _, file := range s.files {
		paths = append(paths, file.Path)
	}
	return steamdepot.DownloadSelected(ctx, parent, []steamdepot.Selection{{Depot: s.depot, Paths: paths}})
}

// ExtractText stages the stock localization tables from an IoStore pair in a
// new directory. That directory can be passed to ExportXLIFFContext.
func ExtractText(ctx context.Context, archives Archives, out string) error {
	if archives.TOC == "" || archives.Container == "" || out == "" {
		return errors.New("Goddess text extraction requires a TOC, container and output directory")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return unrealloc.ExtractPrefixContext(ctx, archives.TOC, archives.Container, textPrefix, out)
}

// BuildOptions selects pinned stock archives, filtered English–Belarusian
// XLIFF and a new output directory for the standalone text overlay.
type BuildOptions struct {
	Archives      Archives
	XLIFF, Output string
}

// Build produces the standalone Belarusian language overlay in the game's
// install layout. It returns paths to the three overlay files.
func Build(ctx context.Context, opts BuildOptions) (result Archives, err error) {
	stock := opts.Archives
	if opts.Output == "" || opts.XLIFF == "" || stock.TOC == "" || stock.Container == "" || stock.Pak == "" {
		return Archives{}, errors.New("Goddess build requires stock archives, XLIFF and an output directory")
	}
	if err := ctx.Err(); err != nil {
		return Archives{}, err
	}
	if err := os.MkdirAll(filepath.Dir(opts.Output), 0755); err != nil {
		return Archives{}, err
	}
	if err := os.Mkdir(opts.Output, 0755); err != nil {
		return Archives{}, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(opts.Output))
		}
	}()
	stage, err := os.MkdirTemp(opts.Output, ".build-")
	if err != nil {
		return Archives{}, err
	}
	raw := filepath.Join(stage, "raw")
	if err := ExtractText(ctx, stock, raw); err != nil {
		return Archives{}, err
	}
	originalConfig := filepath.Join(stage, "original.ini")
	if err := unrealloc.ExtractPakContext(ctx, stock.Pak, configEntry, originalConfig); err != nil {
		return Archives{}, err
	}
	edits := filepath.Join(stage, "edits")
	config := filepath.Join(stage, "DefaultGame.ini")
	if err := CompileContext(ctx, CompileOptions{
		Raw: raw, XLIFF: opts.XLIFF, Output: edits, Config: originalConfig, ConfigOutput: config,
	}); err != nil {
		return Archives{}, err
	}
	stem := filepath.Join(opts.Output, filepath.FromSlash(paksDir), "~mod", "Belarusian_P")
	if err := os.MkdirAll(filepath.Dir(stem), 0755); err != nil {
		return Archives{}, err
	}
	if err := unrealloc.PatchContext(ctx, unrealloc.PatchOptions{
		TOC: stock.TOC, Container: stock.Container, Edits: edits, OutputStem: stem,
		PakEntry: configEntry, PakFile: config,
	}); err != nil {
		return Archives{}, err
	}
	if err := ctx.Err(); err != nil {
		return Archives{}, err
	}
	if err := os.RemoveAll(stage); err != nil {
		return Archives{}, err
	}
	return Archives{stem + ".utoc", stem + ".ucas", stem + ".pak"}, nil
}
