package cp77loc

import (
	ctxpkg "context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLocalizationArchives(t *testing.T) {
	archives, err := localizationArchives("cz-cz, en-us, ru-ru, pl-pl, ua-ua")
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, archive := range archives {
		paths = append(paths, archive.path())
	}
	want := []string{
		"archive/pc/content/lang_cs_text.archive", "archive/pc/content/lang_en_text.archive",
		"archive/pc/content/lang_ru_text.archive", "archive/pc/content/lang_pl_text.archive",
		"archive/pc/content/lang_ua_text.archive",
		"archive/pc/ep1/lang_cs_text.archive", "archive/pc/ep1/lang_en_text.archive",
		"archive/pc/ep1/lang_ru_text.archive", "archive/pc/ep1/lang_pl_text.archive",
		"archive/pc/ep1/lang_ua_text.archive",
	}
	if !reflect.DeepEqual(paths, want) {
		t.Fatalf("archive paths = %v, want %v", paths, want)
	}
}

func TestExtractKeepsBaseAndExpansionSeparate(t *testing.T) {
	input := t.TempDir()
	archives, err := localizationArchives("en-us")
	if err != nil {
		t.Fatal(err)
	}
	for _, archive := range archives {
		if err := writeFile(filepath.Join(input, filepath.FromSlash(archive.path())), []byte("fixture archive")); err != nil {
			t.Fatal(err)
		}
	}
	const resource = "onscreens/onscreens.json.json"
	const fixture = `{"Data":{"RootChunk":{"root":{"Data":{"$type":"localizationPersistenceOnScreenEntries","entries":[{"primaryKey":"1","femaleVariant":"Hello"}]}}}}}`
	const subtitle = "subtitles/quest/vset/vset_richard_night.json.json"
	const index = `{"Data":{"RootChunk":{"root":{"Data":{"$type":"localizationPersistenceSubtitleMap","entries":[{"subtitleFile":{"DepotPath":{"$storage":"string","$value":"base\\localization\\en-us\\subtitles\\quest\\vset\\vset_richard_night.json"}}}]}}}}}`
	root := t.TempDir()
	output := filepath.Join(root, "raw")
	mockUncook := func(_ ctxpkg.Context, in, out string, archive localizationArchive) error {
		if in != filepath.Join(input, filepath.FromSlash(archive.path())) {
			t.Errorf("unexpected archive input %s", in)
		}
		binaryPath := filepath.Join(out, filepath.FromSlash(archive.localizationDir()), "onscreens", "onscreens.json")
		if err := writeFile(binaryPath, []byte("CR2W")); err != nil {
			return err
		}
		if err := writeFile(filepath.Join(out, "360733063874029975.json.json"), []byte(fixture)); err != nil {
			return err
		}
		if archive.part == "base" {
			indexPath := filepath.Join(out, filepath.FromSlash(archive.localizationDir()), "subtitles", "subtitles.json.json")
			if err := writeFile(indexPath, []byte(index)); err != nil {
				return err
			}
		}
		return writeFile(binaryPath+".json", []byte(fixture))
	}
	if err := extractLocalization(ctxpkg.Background(), input, output, archives, mockUncook); err != nil {
		t.Fatal(err)
	}
	for _, archive := range archives {
		path := filepath.Join(output, filepath.FromSlash(archive.localizationDir()), filepath.FromSlash(resource))
		data, err := os.ReadFile(path)
		if err != nil || string(data) != fixture {
			t.Fatalf("export %s = %q, %v", path, data, err)
		}
		if _, err := os.Stat(strings.TrimSuffix(path, ".json")); !os.IsNotExist(err) {
			t.Fatalf("uncooked binary was included in the exported JSON tree: %v", err)
		}
		langDir := filepath.Join(output, filepath.FromSlash(archive.localizationDir()))
		unresolved := filepath.Join(langDir, "_unresolved")
		if archive.part == "base" {
			recovered, err := os.ReadFile(filepath.Join(langDir, filepath.FromSlash(subtitle)))
			if err != nil || string(recovered) != fixture {
				t.Fatalf("resolved subtitle = %q, %v", recovered, err)
			}
			if _, err := os.Stat(unresolved); !os.IsNotExist(err) {
				t.Fatalf("unexpected _unresolved directory: %v", err)
			}
		} else if _, err := os.Stat(filepath.Join(unresolved, "360733063874029975.json.json")); err != nil {
			t.Fatalf("numeric-path localization without an index was lost: %v", err)
		}
	}

	incomplete := filepath.Join(root, "incomplete")
	err = extractLocalization(ctxpkg.Background(), input, incomplete, archives, func(ctx ctxpkg.Context, in, out string, archive localizationArchive) error {
		if archive.part == "ep1" {
			return nil // WolvenKit can exit successfully even if no resources matched.
		}
		return mockUncook(ctx, in, out, archive)
	})
	if err == nil || !strings.Contains(err.Error(), "ep1") {
		t.Fatalf("incomplete export error = %v", err)
	}
	if _, err := os.Stat(incomplete); !os.IsNotExist(err) {
		t.Fatalf("incomplete output was left behind: %v", err)
	}
}
