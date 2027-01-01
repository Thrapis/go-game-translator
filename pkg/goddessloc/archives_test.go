package goddessloc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/steamdepot/steamfixture"
	"github.com/Thrapis/go-game-translator/pkg/progress"
	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

func TestInspectSteamTextSelectsOnlyStockContainerAndPak(t *testing.T) {
	const stem = "PUKEY_GODDESS_SHOT_TRICK/Content/Paks/PUKEY_GODDESS_SHOT_TRICK-Windows"
	depot := steamfixture.Open(t, 4150721, 21, map[string]string{
		stem + ".utoc": "toc", stem + ".ucas": "container", stem + ".pak": "pak", stem + "_P.pak": "patch",
	})
	text, err := InspectSteamText(t.Context(), SteamTextOptions{ManifestID: 21, OpenDepot: func(_ context.Context, app, id uint32, manifest uint64) (*steamdepot.Depot, error) {
		if app != 4150720 || id != 4150721 || manifest != 21 {
			t.Fatalf("unexpected depot requested: %d %d %d", app, id, manifest)
		}
		return depot, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	files := text.Files()
	if len(files) != 3 || files[0].Path != stem+".pak" || files[1].Path != stem+".ucas" ||
		files[1].Size != 9 || files[2].Path != stem+".utoc" || text.ManifestID() != 21 {
		t.Fatalf("unexpected selection: %+v", files)
	}
}

func TestDiscoverArchivesAndBuildFailureLeaveStockUntouched(t *testing.T) {
	game := t.TempDir()
	stem := filepath.Join(game, "PUKEY_GODDESS_SHOT_TRICK", "Content", "Paks", "PUKEY_GODDESS_SHOT_TRICK-Windows")
	if err := os.MkdirAll(filepath.Dir(stem), 0755); err != nil {
		t.Fatal(err)
	}
	for _, ext := range []string{".utoc", ".ucas", ".pak"} {
		if err := os.WriteFile(stem+ext, []byte("fixture, invalid archive"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	archives, err := DiscoverArchives(game)
	if err != nil || archives.TOC != stem+".utoc" || archives.Container != stem+".ucas" || archives.Pak != stem+".pak" {
		t.Fatalf("archives = %+v, %v", archives, err)
	}
	parent := t.TempDir()
	out := filepath.Join(parent, "mod")
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	if _, err := Build(ctx, BuildOptions{Archives: archives, XLIFF: "unused.xlf", Output: out}); err == nil {
		t.Fatal("build accepted invalid stock assets")
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 || len(updates) != 0 {
		t.Fatalf("failed build left entries %v, progress %v, error %v", entries, updates, err)
	}
	if b, err := os.ReadFile(archives.TOC); err != nil || string(b) != "fixture, invalid archive" {
		t.Fatalf("stock TOC changed: %q, %v", b, err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := ExtractText(cancelled, archives, filepath.Join(parent, "raw")); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled extraction returned %v", err)
	}
}
