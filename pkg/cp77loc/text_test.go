package cp77loc

import (
	ctxpkg "context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestStageInstalledArchivesSelectsAndFingerprintsLocalText(t *testing.T) {
	raw := t.TempDir()
	for _, file := range []string{
		"archive/pc/content/lang_cs_text.archive", "archive/pc/ep1/lang_cs_text.archive",
		"archive/pc/content/lang_en_text.archive",
	} {
		if err := writeFile(filepath.Join(raw, filepath.FromSlash(file)), []byte("abc")); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "archives")
	files, err := StageInstalledArchives(t.Context(), raw, out, []string{"cz-cz"})
	if err != nil || len(files) != 2 || files[0].Path != "archive/pc/content/lang_cs_text.archive" ||
		files[1].Path != "archive/pc/ep1/lang_cs_text.archive" ||
		files[0].Fingerprint != "a9993e364706816aba3e25717850c26c9cd0d89d" {
		t.Fatalf("staged archives = %+v, error %v", files, err)
	}
	failed := filepath.Join(t.TempDir(), "partial")
	ctx, cancel := ctxpkg.WithCancel(t.Context())
	ctx = progress.WithObserver(ctx, func(u progress.Update) {
		if u.Completed == 1 {
			cancel()
		}
	})
	defer cancel()
	if _, err := StageInstalledArchives(ctx, raw, failed, []string{"cz-cz"}); !errors.Is(err, ctxpkg.Canceled) {
		t.Fatalf("stage cancellation = %v", err)
	}
	if _, err := os.Stat(failed); !os.IsNotExist(err) {
		t.Fatalf("canceled stage left output: %v", err)
	}
}

func TestStageAndExportText(t *testing.T) {
	raw := t.TempDir()
	const source = `{"Data":{"RootChunk":{"root":{"Data":{"entries":[{"primaryKey":"1","femaleVariant":"Привет","maleVariant":"Пока"}]}}}}}`
	const reference = `{"Data":{"RootChunk":{"root":{"Data":{"entries":[{"primaryKey":"1","femaleVariant":"Hello"}]}}}}}`
	for _, part := range []string{"base", "ep1"} {
		for locale, data := range map[string]string{"ru-ru": source, "pl-pl": reference, "en-us": reference} {
			path := filepath.Join(raw, part, "localization", locale, "example"+jsonExt)
			if err := writeFile(path, []byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	locales, err := TextLocales("pl-pl", []string{"en"})
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(t.TempDir(), "raw")
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	files, err := StageRawText(ctx, raw, stage, locales)
	if err != nil || len(files) != 6 || len(updates) != 8 {
		t.Fatalf("stage files = %v, progress = %v, error = %v", files, updates, err)
	}
	if last := updates[len(updates)-1]; last.Total != 6 || last.Completed != 6 || !last.Done {
		t.Fatalf("final staging progress = %+v", last)
	}
	output := filepath.Join(t.TempDir(), "xliff")
	if err := ExportTextXLIFF(ctx, stage, output, "pl-pl", []string{"en"}); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"be", "en"} {
		for _, part := range []string{"base", "ep1"} {
			name := filepath.Join(output, lang, part, "localization", "ru-ru", "example.xlf")
			data, err := os.ReadFile(name)
			if err != nil || !strings.Contains(string(data), `id="1@male"`) {
				t.Fatalf("%s = %s, %v", name, data, err)
			}
			if strings.Contains(string(data), "<target") != (lang == "en") {
				t.Fatalf("unexpected target presence in %s: %s", name, data)
			}
		}
	}
	if _, err := StageRawText(ctx, raw, stage, locales); err == nil {
		t.Fatal("staging overwrote an existing tree")
	}
}
