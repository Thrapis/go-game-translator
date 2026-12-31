package deadlockloc

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
)

func TestSelectLocalization(t *testing.T) {
	files := []steamdepot.File{
		{Path: localizationPrefix + "citadel_main/citadel_main_english.txt"},
		{Path: localizationPrefix + "citadel_vdata/accolades/accolades_ukrainian.txt"},
		{Path: localizationPrefix + "citadel_main/citadel_main_french.txt"},
		{Path: localizationPrefix + "closecaption_english.txt"},
		{Path: "game/citadel/pak01_dir.vpk"},
	}
	got, err := selectLocalization(files, []string{"en", "uk"})
	want := []localizationFile{
		{files[0].Path, "en/citadel_main/citadel_main_english.txt"},
		{files[1].Path, "uk/citadel_vdata/accolades/accolades_ukrainian.txt"},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("selected %v, %v; want %v", got, err, want)
	}
	if _, err := selectLocalization(files, []string{"en", "pl"}); err == nil {
		t.Fatal("expected a missing language to fail")
	}
}

func TestExportLocalization(t *testing.T) {
	for _, incomplete := range []bool{false, true} {
		name := "complete"
		if incomplete {
			name = "incomplete"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			temp := filepath.Join(root, "temp")
			out := filepath.Join(root, "snapshot")
			files := []localizationFile{
				{localizationPrefix + "nested/main_english.txt", "en/nested/main_english.txt"},
			}
			if incomplete {
				files = append(files, localizationFile{localizationPrefix + "missing_english.txt", "en/missing_english.txt"})
			}
			raw := []byte("\xef\xbb\xbf\"lang\"\r\n")
			download := func(_ context.Context, parent string, paths []string) (string, error) {
				if len(paths) != len(files) || paths[0] != files[0].source {
					t.Fatalf("unexpected download selection: %v", paths)
				}
				staging, err := os.MkdirTemp(parent, "steamdepot-")
				if err != nil {
					return "", err
				}
				path := filepath.Join(staging, filepath.FromSlash(paths[0]))
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					return "", err
				}
				return staging, os.WriteFile(path, raw, 0600)
			}
			err := exportLocalization(context.Background(), out, temp, files, download, nil)
			if incomplete {
				if err == nil {
					t.Fatal("expected export to fail")
				}
				if _, err := os.Stat(out); !errors.Is(err, fs.ErrNotExist) {
					t.Fatalf("partial output survived: %v", err)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				got, err := os.ReadFile(filepath.Join(out, filepath.FromSlash(files[0].target)))
				if err != nil || string(got) != string(raw) {
					t.Fatalf("export changed bytes: %q, %v", got, err)
				}
			}
			if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
				t.Fatalf("download staging survived: %v, %v", entries, err)
			}
		})
	}
}

func TestExtractRememberRequiresSteamQR(t *testing.T) {
	for _, mode := range [][]string{nil, {"-qr", "-tracking"}, {"-qr", "-in", "localization"}} {
		args := append([]string{"-remember", "-out", filepath.Join(t.TempDir(), "snapshot")}, mode...)
		err := runExtract(args)
		if err == nil || err.Error() != "extract -remember requires Steam QR sign-in (-qr)" {
			t.Fatalf("runExtract(%v) = %v", mode, err)
		}
	}
}

func TestExtractLocalReferences(t *testing.T) {
	root := t.TempDir()
	input, out := filepath.Join(root, "localization"), filepath.Join(root, "snapshot")
	group := "citadel_main"
	if err := os.MkdirAll(filepath.Join(input, group), 0700); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"english", "russian", "ukrainian", "polish", "french"} {
		if err := os.WriteFile(filepath.Join(input, group, group+"_"+lang+".txt"), []byte(lang), 0600); err != nil {
			t.Fatal(err)
		}
	}
	languages := []string{"en", "ru", "uk", "pl"}
	count, err := extractLocal(context.Background(), input, out, languages, nil)
	if err != nil || count != len(languages) {
		t.Fatalf("extractLocal = %d, %v; want %d", count, err, len(languages))
	}
	if _, err := extractLocal(context.Background(), input, out, languages, nil); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing output must be preserved, got %v", err)
	}
	for _, lang := range languages {
		name := gameLang[lang]
		data, err := os.ReadFile(filepath.Join(out, lang, group, group+"_"+name+".txt"))
		if err != nil || string(data) != name {
			t.Fatalf("export %s: %q, %v; want %q", lang, data, err, name)
		}
	}
}
