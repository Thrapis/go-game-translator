package cp77loc

import (
	ctxpkg "context"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/steamdepot/steamfixture"
	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

func TestInspectSteamTextSelectsBaseAndExpansion(t *testing.T) {
	var calls [][3]uint64
	const base = "archive/pc/content/lang_ru_text.archive"
	const expansion = "archive/pc/ep1/lang_ru_text.archive"
	baseDepot := steamfixture.Open(t, 1091501, 8, map[string]string{
		base: "base", "archive/pc/content/lang_en_text.archive": "ignored",
	})
	expansionDepot := steamfixture.Open(t, 2138330, 9, map[string]string{expansion: "expansion"})
	open := func(_ ctxpkg.Context, app, depot uint32, manifest uint64) (*steamdepot.Depot, error) {
		calls = append(calls, [3]uint64{uint64(app), uint64(depot), manifest})
		switch depot {
		case 1091501:
			return baseDepot, nil
		case 2138330:
			return expansionDepot, nil
		default:
			return nil, fmt.Errorf("unexpected depot %d", depot)
		}
	}
	if _, err := InspectSteamText(t.Context(), SteamTextOptions{Locales: []string{"en-us", "en-us"}}); err == nil {
		t.Fatal("duplicate locale accepted")
	}
	text, err := InspectSteamText(t.Context(), SteamTextOptions{Locales: []string{"ru-ru"}, BaseManifestID: 8, OpenDepot: open})
	if err != nil || !reflect.DeepEqual(calls, [][3]uint64{{1091500, 1091501, 8}, {2138330, 2138330, 0}}) {
		t.Fatalf("calls = %v, error = %v", calls, err)
	}
	files := text.Files()
	if len(files) != 2 || files[0].Path != base || files[1].Path != expansion ||
		files[1].ManifestID != 9 || files[1].Size != 9 || files[0].Fingerprint == files[1].Fingerprint {
		t.Fatalf("selected files = %+v", files)
	}
	archives, err := selectedArchives([]string{"ua-ua", "cz-cz"})
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, archive := range archives {
		paths = append(paths, archive.path())
	}
	want := []string{"archive/pc/content/lang_cs_text.archive", "archive/pc/content/lang_ua_text.archive",
		"archive/pc/ep1/lang_cs_text.archive", "archive/pc/ep1/lang_ua_text.archive"}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("paths = %v, want %v", paths, want)
	}
}

func TestInspectSteamTextNewLocales(t *testing.T) {
	base := steamfixture.Open(t, 1091501, 8, map[string]string{
		"archive/pc/content/lang_ja_text.archive":    "base Japanese",
		"archive/pc/content/lang_es-mx_text.archive": "base Latin American Spanish",
	})
	expansion := steamfixture.Open(t, 2138330, 9, map[string]string{
		"archive/pc/ep1/lang_ja_text.archive": "expansion Japanese",
	})
	open := func(_ ctxpkg.Context, app, depot uint32, manifest uint64) (*steamdepot.Depot, error) {
		switch {
		case app == 1091500 && depot == 1091501 && manifest == 8:
			return base, nil
		case app == 2138330 && depot == 2138330 && manifest == 9:
			return expansion, nil
		default:
			return nil, fmt.Errorf("unexpected app/depot/manifest %d/%d/%d", app, depot, manifest)
		}
	}
	opts := SteamTextOptions{Locales: []string{"jp-jp"}, BaseManifestID: 8, ExpansionManifestID: 9, OpenDepot: open}
	text, err := InspectSteamText(t.Context(), opts)
	if err != nil {
		t.Fatal(err)
	}
	files := text.Files()
	if len(files) != 2 || files[0].DepotID != 1091501 || files[1].DepotID != 2138330 ||
		files[0].Path != "archive/pc/content/lang_ja_text.archive" || files[1].Path != "archive/pc/ep1/lang_ja_text.archive" {
		t.Fatalf("Japanese archives = %+v", files)
	}
	opts.Locales = []string{"es-mx"}
	if _, err := InspectSteamText(t.Context(), opts); err == nil ||
		!strings.Contains(err.Error(), "ep1") || !strings.Contains(err.Error(), "lang_es-mx_text.archive") {
		t.Fatalf("missing Latin American Spanish expansion archive: %v", err)
	}
}
