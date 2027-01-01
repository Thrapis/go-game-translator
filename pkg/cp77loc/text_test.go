package cp77loc

import (
	ctxpkg "context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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
	const source = `{"Data":{"RootChunk":{"root":{"Data":{"entries":[{"primaryKey":"1","femaleVariant":"Привет","maleVariant":"Пока"},{"primaryKey":"2","femaleVariant":"Latin only"}]}}}}}`
	const reference = `{"Data":{"RootChunk":{"root":{"Data":{"entries":[{"primaryKey":"1","femaleVariant":"Hello"}]}}}}}`
	for _, part := range []string{"base", "ep1"} {
		for locale, data := range map[string]string{
			"ru-ru": source, "cz-cz": reference, "en-us": reference, "pl-pl": reference, "ua-ua": reference,
			"jp-jp": reference, "es-mx": reference,
		} {
			path := filepath.Join(raw, part, "localization", locale, "example"+jsonExt)
			if err := writeFile(path, []byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	references := []string{"en", "pl", "uk"}
	locales, err := TextLocales("cz-cz", references)
	if err != nil || !slices.Equal(locales, []string{"cz-cz", "en-us", "pl-pl", "ru-ru", "ua-ua"}) {
		t.Fatalf("legacy workflow locales = %v, %v", locales, err)
	}
	references = append(references, "ja", "es-MX")
	locales, err = TextLocales("cz-cz", references)
	if err != nil || !slices.Equal(locales, []string{"cz-cz", "en-us", "es-mx", "jp-jp", "pl-pl", "ru-ru", "ua-ua"}) {
		t.Fatalf("extended workflow locales = %v, %v", locales, err)
	}
	stage := filepath.Join(t.TempDir(), "raw")
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	files, err := StageRawText(ctx, raw, stage, locales)
	if err != nil || len(files) != 14 || len(updates) != 16 {
		t.Fatalf("stage files = %v, progress = %v, error = %v", files, updates, err)
	}
	if last := updates[len(updates)-1]; last.Total != 14 || last.Completed != 14 || !last.Done {
		t.Fatalf("final staging progress = %+v", last)
	}
	output := filepath.Join(t.TempDir(), "xliff")
	if err := ExportTextXLIFF(ctx, stage, output, "cz-cz", references); err != nil {
		t.Fatal(err)
	}
	for _, lang := range append([]string{"be"}, references...) {
		for _, part := range []string{"base", "ep1"} {
			name := filepath.Join(output, lang, part, "localization", "ru-ru", "example.xlf")
			data, err := os.ReadFile(name)
			if err != nil || !strings.Contains(string(data), `id="1@male"`) || strings.Contains(string(data), `id="2"`) {
				t.Fatalf("%s = %s, %v", name, data, err)
			}
			if !strings.Contains(string(data), `source-language="ru" target-language="`+lang+`"`) ||
				strings.Contains(string(data), "<target") != (lang != "be") {
				t.Fatalf("unexpected target presence in %s: %s", name, data)
			}
		}
	}
	if _, err := StageRawText(ctx, raw, stage, locales); err == nil {
		t.Fatal("staging overwrote an existing tree")
	}
	if err := os.Remove(filepath.Join(raw, "ep1", "localization", "jp-jp", "example"+jsonExt)); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if err := ExportTextXLIFF(ctx, raw, missing, "cz-cz", references); err == nil ||
		!strings.Contains(err.Error(), "ep1/localization/jp-jp") {
		t.Fatalf("missing Japanese expansion text: %v", err)
	}
}

func TestTextWorkflowWithSelectedSource(t *testing.T) {
	raw := t.TempDir()
	dataByLocale := map[string]string{
		"en-us": `{"primaryKey":"1","femaleVariant":"A new scene"},
			{"primaryKey":"2","femaleVariant":"e\u00cc\u00b6\u00cd\u0083\u00cd\u0087no_data"},
			{"primaryKey":"3","femaleVariant":"e\u00cc\u00b6\u00cd\u0083\u00cd\u0087"}`,
		"ru-ru": `{"primaryKey":"1","femaleVariant":"Новая сцена"}`,
		"jp-jp": `{"primaryKey":"1","femaleVariant":"新しい場面"},
			{"primaryKey":"2","femaleVariant":"データなし\u00cc\u0083\u00cd\u0087"}`,
	}
	for _, part := range []string{"base", "ep1"} {
		for locale, entry := range dataByLocale {
			path := filepath.Join(raw, part, "localization", locale, "example"+jsonExt)
			data := `{"Data":{"RootChunk":{"root":{"Data":{"entries":[` + entry + `]}}}}}`
			if err := writeFile(path, []byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	refs, err := ReferenceLanguages("en-us")
	if err != nil || len(refs) != 18 ||
		slices.ContainsFunc(refs, func(locale TextLocale) bool { return locale.GameLocale == "en-us" }) ||
		!slices.ContainsFunc(refs, func(locale TextLocale) bool { return locale.GameLocale == "ru-ru" }) {
		t.Fatalf("English source references = %v, %v", refs, err)
	}
	if slots := ReplacementSlots(); len(slots) != 19 || !slices.ContainsFunc(slots, func(locale TextLocale) bool {
		return locale.GameLocale == "jp-jp" && locale.XLIFFLanguage == "ja" && locale.Base && locale.PhantomLiberty
	}) {
		t.Fatalf("replacement slots = %v", slots)
	}

	opts := TextOptions{SourceLocale: "en-us", TargetLanguage: "ru", DestinationLocale: "jp-jp", References: []string{"ja", "ru"}}
	locales, err := TextLocalesFor(opts)
	if err != nil || !slices.Equal(locales, []string{"en-us", "jp-jp", "ru-ru"}) {
		t.Fatalf("English source locales = %v, %v", locales, err)
	}
	output := filepath.Join(t.TempDir(), "xliff")
	if err := ExportTextXLIFFWithOptions(t.Context(), raw, output, opts); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct{ folder, tag, target string }{
		{"translation", "ru", ""},
		{"references/ru", "ru", "Новая сцена"},
		{"references/ja", "ja", "新しい場面"},
	} {
		for _, part := range []string{"base", "ep1"} {
			name := filepath.Join(output, check.folder, part, "localization", "en-us", "example.xlf")
			data, err := os.ReadFile(name)
			if err != nil || !strings.Contains(string(data), `source-language="en" target-language="`+check.tag+`"`) ||
				!strings.Contains(string(data), `<source>A new scene</source>`) ||
				strings.Contains(string(data), "<target") != (check.target != "") ||
				!strings.Contains(string(data), check.target) {
				t.Fatalf("%s = %s, %v", name, data, err)
			}
			if !strings.Contains(string(data), `id="2"`) || strings.Contains(string(data), `id="3"`) ||
				!strings.Contains(string(data), "</ph>no_data</source>") {
				t.Fatalf("%s: mixed glitch must keep its readable text, and pure glitch must be omitted: %s", name, data)
			}
			if check.tag == "ja" && !strings.Contains(string(data), "データなし<ph") {
				t.Fatalf("%s: Japanese reference must keep its readable text and lock its glitch: %s", name, data)
			}
		}
	}
	updated := filepath.Join(t.TempDir(), "updated")
	if err := UpdateContext(t.Context(), UpdateOptions{
		Input: raw, Previous: filepath.Join(output, "translation"), Output: updated,
		SourceDir: "en-us", TargetLang: "ru",
	}); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(updated, "ep1", "localization", "en-us", "example.xlf")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), `source-language="en" target-language="ru"`) ||
		!strings.Contains(string(data), `<source>A new scene</source>`) ||
		!strings.Contains(string(data), "</ph>no_data</source>") {
		t.Fatalf("updated English XLIFF %s: %s, %v", path, data, err)
	}
}

func TestStageInstalledArchivesNewLocale(t *testing.T) {
	in := t.TempDir()
	base := "archive/pc/content/lang_ja_text.archive"
	expansion := "archive/pc/ep1/lang_ja_text.archive"
	stage := filepath.Join(t.TempDir(), "archives")
	if err := writeFile(filepath.Join(in, base), []byte("base")); err != nil {
		t.Fatal(err)
	}
	if _, err := StageInstalledArchives(t.Context(), in, stage, []string{"jp-jp"}); !errors.Is(err, os.ErrNotExist) ||
		!strings.Contains(err.Error(), expansion) {
		t.Fatalf("missing Japanese expansion archive: %v", err)
	}
	if err := writeFile(filepath.Join(in, expansion), []byte("expansion")); err != nil {
		t.Fatal(err)
	}
	files, err := StageInstalledArchives(t.Context(), in, stage, []string{"jp-jp"})
	if err != nil || len(files) != 2 || files[0].Path != base || files[1].Path != expansion {
		t.Fatalf("staged Japanese archives = %v, %v", files, err)
	}
}
