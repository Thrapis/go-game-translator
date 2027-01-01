package deadlockloc

import (
	"bytes"
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

const packEnglish = `"lang" { "Language" "english" "Tokens" {
	"Language" "English first"
	"Review" "English review"
	"Untranslated" "English untouched"
} }`

const packUkrainian = `"lang" { "Language" "ukrainian" "Tokens" {
	"Review" "На перевірку"
	"language" ""
	"Untranslated" "Без змін"
	"OnlyStock" "Лише українською"
} }`

func packFixture(t *testing.T) PackOptions {
	t.Helper()
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "text", "en", "ui", "main_english.txt"), packEnglish)
	xlfDir := filepath.Join(project, "xliff", "en-be-out")
	doc := &xliff.File{Original: "ui/main_english.txt", SourceLang: "en", TargetLang: "be", Units: []xliff.Unit{
		{ID: "Language", Source: pieces("English first"), Target: pieces("Першы"), State: "translated"},
		{ID: "Review", Source: pieces("English review"), Target: pieces("Правераны"), State: "needs-review-translation"},
		{ID: "Untranslated", Source: pieces("English untouched")},
	}}
	var xlf bytes.Buffer
	if _, err := xliff.Write(&xlf, doc); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(xlfDir, "main.xlf"), xlf.String())
	return PackOptions{Project: project, Output: filepath.Join(project, "pak90_dir.vpk"), TextOnly: true}
}

func TestPackDestinationLanguage(t *testing.T) {
	tests := []struct {
		name, language, vpkPath, content string
		build                            func(context.Context, PackOptions) (PackResult, error)
		strings, skipped                 int
	}{
		{"default English", "", "resource/localization/ui/main_english.txt",
			strings.Replace(packEnglish, "English first", "Першы", 1), Pack, 1, 1},
		{"Ukrainian with review exclusion", "uk", "resource/localization/ui/main_ukrainian.txt",
			strings.Replace(packUkrainian, `"language" ""`, `"language" "Першы"`, 1), Pack, 1, 1},
		{"Ukrainian with caller selection", "uk", "resource/localization/ui/main_ukrainian.txt",
			strings.NewReplacer(`"language" ""`, `"language" "Першы"`, "На перевірку", "Правераны").Replace(packUkrainian),
			PackFiltered, 2, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := packFixture(t)
			opts.DestinationLanguage = tt.language
			writeFile(t, filepath.Join(opts.Project, "text", "uk", "ui", "main_ukrainian.txt"), packUkrainian)
			result, err := tt.build(t.Context(), opts)
			if err != nil {
				t.Fatal(err)
			}
			if result.Strings != tt.strings || result.Skipped != tt.skipped {
				t.Fatalf("pack result = %+v, want %d strings and %d skipped", result, tt.strings, tt.skipped)
			}
			data, err := os.ReadFile(opts.Output)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyVPK(data, map[string][]byte{tt.vpkPath: []byte(tt.content)}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestPackRejectsInvalidOrMissingDestination(t *testing.T) {
	for _, tt := range []struct {
		name, language, stock string
		want                  []string
	}{
		{"invalid code", "ukrainian", "", []string{`unknown destination language "ukrainian"`}},
		{"missing file", "uk", "", []string{`destination language "uk"`, "main_ukrainian.txt"}},
		{"missing token", "uk", `"lang" { "Language" "ukrainian" "Tokens" { "Review" "На перевірку" } }`,
			[]string{"main_ukrainian.txt", "unmatched XLIFF ids: [language]"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			opts := packFixture(t)
			opts.DestinationLanguage = tt.language
			if tt.stock != "" {
				writeFile(t, filepath.Join(opts.Project, "text", "uk", "ui", "main_ukrainian.txt"), tt.stock)
			}
			_, err := Pack(t.Context(), opts)
			for _, want := range tt.want {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("error = %v, want %q", err, want)
				}
			}
			if _, err := os.Stat(opts.Output); !os.IsNotExist(err) {
				t.Fatalf("failed build left output: %v", err)
			}
		})
	}
}

func TestApplyTargetsPreservesDocument(t *testing.T) {
	source := []byte("\"lang\"\n{\n \"Language\" \"english\"\n \"Tokens\"\n {\n  \"A\" \"Old\"\n  \"B\" \"Keep\"\n }\n}\n")
	got, err := applyTargets(source, map[string]string{"a": "Новы \"тэкст\"\nрадок"}, false)
	if err != nil {
		t.Fatal(err)
	}
	want := "\"lang\"\n{\n \"Language\" \"english\"\n \"Tokens\"\n {\n  \"A\" \"Новы \\\"тэкст\\\"\\nрадок\"\n  \"B\" \"Keep\"\n }\n}\n"
	if string(got) != want {
		t.Fatalf("applyTargets:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyTargetsRejectsMissingKey(t *testing.T) {
	if _, err := applyTargets([]byte(`"root"{"A""value"}`), map[string]string{"missing": "x"}, false); err == nil {
		t.Fatal("missing target key was accepted")
	}
}

func TestPackTargetsSkipsReviewAndRejectsOtherBrokenTargets(t *testing.T) {
	f := &xliff.File{Units: []xliff.Unit{
		{ID: "good", Target: []xliff.Piece{{Text: "Добра"}}, State: "translated"},
		{ID: "review", State: "needs-review-translation"},
		{ID: "broken", State: "translated"},
	}}
	targets, skipped, err := packTargets(f, []xliff.Problem{{ID: "review", Reason: "old tags"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 1 || targets["good"] != "Добра" {
		t.Fatalf("targets = %v, skipped = %d", targets, skipped)
	}
	if _, _, err := packTargets(f, []xliff.Problem{{ID: "broken", Reason: "bad tags"}}, true); err == nil {
		t.Fatal("broken non-review target was accepted")
	}
}

func TestPackFilteredHonorsCallerSelection(t *testing.T) {
	doc := &xliff.File{Units: []xliff.Unit{{ID: "kept", State: "needs-review-translation", Target: []xliff.Piece{{Text: "Вітаю"}}}}}
	targets, skipped, err := packTargets(doc, nil, false)
	if err != nil || skipped != 0 || targets["kept"] != "Вітаю" {
		t.Fatalf("caller-selected target = %v, %d skipped, %v", targets, skipped, err)
	}
	if _, _, err := packTargets(doc, []xliff.Problem{{ID: "kept", Reason: "bad tags"}}, false); err == nil {
		t.Fatal("invalid caller-selected target accepted")
	}
}

func TestWriteVPKRoundTrip(t *testing.T) {
	files := map[string][]byte{
		"resource/localization/a.txt": []byte("one"),
		"panorama/images/a.vsvg_c":    []byte{1, 2, 3},
	}
	data, err := writeVPK(files)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyVPK(data, files); err != nil {
		t.Fatal(err)
	}
	entries, start, err := readVPKEntries(data)
	if err != nil {
		t.Fatal(err)
	}
	e := entries["resource/localization/a.txt"]
	if got := data[start+e.offset : start+e.offset+e.size]; !bytes.Equal(got, files["resource/localization/a.txt"]) {
		t.Fatalf("stored data = %q", got)
	}
}

func TestBuildVSVG(t *testing.T) {
	template := make([]byte, 32)
	binary.LittleEndian.PutUint32(template[:4], uint32(len(template)))
	binary.LittleEndian.PutUint32(template[8:12], 8)
	binary.LittleEndian.PutUint32(template[12:16], 1)
	copy(template[16:20], "DATA")
	binary.LittleEndian.PutUint32(template[20:24], 8)
	binary.LittleEndian.PutUint32(template[24:28], 4)
	copy(template[28:], "old!")
	got, err := buildVSVG(template, []byte("<svg/>"))
	if err != nil {
		t.Fatal(err)
	}
	if binary.LittleEndian.Uint32(got[:4]) != uint32(len(got)) ||
		binary.LittleEndian.Uint32(got[24:28]) != uint32(6+len("<svg/>")) ||
		!bytes.Equal(got[len(got)-len("<svg/>"):], []byte("<svg/>")) {
		t.Fatalf("invalid compiled VSVG: %x", got)
	}
	if decoded := editableVector(got); string(decoded) != "<svg/>" {
		t.Fatalf("editable SVG = %q", decoded)
	}
}
