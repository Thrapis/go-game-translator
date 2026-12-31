package deadlockloc

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

func TestCarryDeadlockTranslations(t *testing.T) {
	old := []xliff.Unit{
		{ID: "hero:n", Source: pieces("Hero"), Target: pieces("#|f|#Гераіня"), State: "translated"},
		{ID: "changed", Source: pieces("Old"), Target: pieces("Стары"), State: "final"},
		{ID: "markup", Source: pieces("{s:Value}"), Target: pieces("{s:Value}"), State: "final"},
	}
	current := []xliff.Unit{
		{ID: "Hero:n", Source: pieces("Hero")},
		{ID: "changed", Source: pieces("New")},
		{ID: "added", Source: pieces("Added")},
		{ID: "markup", Source: pieces("{s:Other}")},
	}
	if count := carryDeadlockTranslations(current, old); count != 1 {
		t.Fatalf("carried %d translations, want 1", count)
	}
	if xliff.Plain(current[0].Target) != "#|f|#Гераіня" || current[0].State != "translated" {
		t.Fatalf("translation or gender prefix lost: %+v", current[0])
	}
	for _, unit := range current[1:] {
		if unit.Target != nil || unit.State != "" {
			t.Errorf("%s unexpectedly carried a target", unit.ID)
		}
	}
}

func TestUpdateWritesNewEnBeOut(t *testing.T) {
	root, previous := t.TempDir(), t.TempDir()
	const original = "main_english.txt"
	projectLanguage := filepath.Join(root, "text", "en")
	if err := os.MkdirAll(projectLanguage, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte(`"lang" { "Tokens" { "keep" "Same" "change" "Changed" "add" "New" } }`)
	if err := os.WriteFile(filepath.Join(projectLanguage, original), raw, 0600); err != nil {
		t.Fatal(err)
	}
	var old bytes.Buffer
	if _, err := xliff.Write(&old, &xliff.File{
		Original: original, SourceLang: "en", TargetLang: "be",
		Units: []xliff.Unit{
			{ID: "keep", Source: pieces("Same"), Target: pieces("Тое самае"), State: "translated"},
			{ID: "change", Source: pieces("Old"), Target: pieces("Стары"), State: "final"},
			{ID: "removed", Source: pieces("Removed"), Target: pieces("Выдалены")},
		},
	}); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(previous, "main.xlf")
	if err := os.WriteFile(oldPath, old.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runUpdate([]string{"-in", root, "-prev", previous}); err != nil {
		t.Fatal(err)
	}
	newFile, problems, err := readXLIFF(filepath.Join(root, "xliff", "en-be-out", "main.xlf"))
	if err != nil || len(problems) != 0 {
		t.Fatalf("read updated XLIFF: %v, %v", err, problems)
	}
	units := newFile.Units
	if len(units) != 3 || units[0].ID != "keep" || xliff.Plain(units[0].Target) != "Тое самае" ||
		units[1].ID != "change" || units[1].Target != nil || units[2].ID != "add" || units[2].Target != nil {
		t.Fatalf("unexpected updated units: %+v", units)
	}
	if current, err := os.ReadFile(oldPath); err != nil || !bytes.Equal(current, old.Bytes()) {
		t.Fatalf("previous XLIFF changed: %v", err)
	}
}
