package deadlockloc

import (
	"context"
	"errors"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/steamdepot/steamfixture"
	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

func TestInspectSteamTextIgnoresCaptionsAndArtwork(t *testing.T) {
	const selected = localizationPrefix + "citadel_main/citadel_main_english.txt"
	depot := steamfixture.Open(t, 1422456, 42, map[string]string{
		selected: "abc", localizationPrefix + "closecaption_english.txt": "closed captions",
		localizationPrefix + "citadel_main/citadel_main_russian.txt": "reference",
		"game/citadel/pak01_dir.vpk":                                 "artwork",
	})
	calls := 0
	opts := SteamTextOptions{Languages: []string{"en"}, ManifestID: 42, OpenDepot: func(_ context.Context, app, id uint32, manifest uint64) (*steamdepot.Depot, error) {
		calls++
		if app != 1422450 || id != 1422456 || manifest != 42 {
			t.Fatalf("unexpected depot requested: %d %d %d", app, id, manifest)
		}
		return depot, nil
	}}
	text, err := InspectSteamText(t.Context(), opts)
	if err != nil || calls != 1 {
		t.Fatalf("inspect: %v; %d opens", err, calls)
	}
	files := text.Files()
	if len(files) != 1 || files[0].Path != selected || files[0].RelativePath != "en/citadel_main/citadel_main_english.txt" ||
		files[0].Size != 3 || files[0].Fingerprint != "a9993e364706816aba3e25717850c26c9cd0d89d" || text.ManifestID() != 42 {
		t.Fatalf("unexpected selection: %+v", files)
	}
	opts.Languages = []string{"en", "pl"}
	if _, err := InspectSteamText(t.Context(), opts); err == nil {
		t.Fatal("missing reference accepted")
	}
	opts.OpenDepot = func(context.Context, uint32, uint32, uint64) (*steamdepot.Depot, error) {
		return nil, &steamdepot.AccessDeniedError{DepotID: 1422456, Result: 15}
	}
	var denied *steamdepot.AccessDeniedError
	if _, err := InspectSteamText(t.Context(), opts); !errors.As(err, &denied) || denied.Result != 15 {
		t.Fatalf("expected wrapped denial, got %v", err)
	}
}
