package cp77loc

import (
	ctxpkg "context"
	"fmt"
	"reflect"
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
