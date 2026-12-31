package goddessloc

import (
	"bytes"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

func TestCompileAddsBelarusianAndUpdatesExportSize(t *testing.T) {
	const headerSize, exportOffset = 128, 48
	var fixture bytes.Buffer
	header := make([]byte, headerSize)
	little.PutUint32(header[4:], headerSize)
	little.PutUint32(header[32:], exportOffset)
	little.PutUint32(header[36:], exportOffset+72)
	fixture.Write(header)
	fixture.Write([]byte{1, 5, 2, 0, 0, 0})
	appendFString(&fixture, "en")
	appendFString(&fixture, "ru")
	fixture.Write([]byte{2, 0, 0, 0, 0, 5})
	appendFString(&fixture, "KEY")
	fixture.Write([]byte{2, 0, 0, 0})
	appendFString(&fixture, "Hello {0}")
	appendFString(&fixture, "Привет {0}")
	fixture.Write([]byte{0, 5})
	appendFString(&fixture, "SYS_VERSION_000")
	fixture.Write([]byte{2, 0, 0, 0})
	appendFString(&fixture, "Ver.1.0.2")
	appendFString(&fixture, "Вер.1.0.2")
	fixture.Write([]byte{0, 0, 0, 0, 0xc1, 0x83, 0x2a, 0x9e})
	data := fixture.Bytes()
	little.PutUint64(data[exportOffset+8:], uint64(len(data)-headerSize-4))
	const asset = "DA_LocalizeTextData_System"
	targets := map[string]xliff.Unit{
		asset + "/KEY":             {Source: textPieces("Hello {0}"), Target: textPieces("Вітаем цябе, {0}!")},
		asset + "/SYS_VERSION_000": {Source: textPieces("Ver.1.0.1"), Target: textPieces("Вер.1.0.1")},
	}
	modified, changed, err := translateTable(data, asset, targets)
	if err != nil || !changed || len(targets) != 0 {
		t.Fatalf("changed: %t, unused translations: %d, error: %v", changed, len(targets), err)
	}
	table, err := readTable(modified)
	if err != nil {
		t.Fatal(err)
	}
	if got := table.rows[0].texts; len(got) != 3 || got[0] != "Hello {0}" || got[1] != "Привет {0}" || got[2] != "Вітаем цябе, {0}!" || table.languages[2] != "be" {
		t.Fatalf("wrong languages modified: %q", got)
	}
	if got := table.rows[1].texts; len(got) != 3 || got[0] != "Ver.1.0.2" || got[1] != "Вер.1.0.2" || got[2] != "Ver.1.0.2" {
		t.Fatalf("current version was not preserved: %q", got)
	}
	if got := little.Uint64(modified[exportOffset+8:]); got != uint64(len(modified)-headerSize-4) {
		t.Fatalf("bad updated export size: %d", got)
	}
	targets[asset+"/KEY"] = xliff.Unit{Source: textPieces("Hello {0}"), Target: textPieces("Вітаем!")}
	if _, _, err := translateTable(data, asset, targets); err == nil {
		t.Fatal("translation that removed a format argument was accepted")
	}
}

func TestExportOmitsOriginalSystemText(t *testing.T) {
	table := textTable{languages: []string{"en", "ja"}}
	for _, key := range []string{"SYS_COPYRIGHT", "SYS_WINDOW_TITLE_010", "SYS_WINDOW_TITLE_020",
		"SYS_VERSION_000", "SYS_VERSION_DEMO_000", "SYS_VERSION_DEMO_010", "SYS_OTHER"} {
		table.rows = append(table.rows, textRow{key: key, texts: []string{"English", "Japanese"}})
	}
	const asset = "DA_LocalizeTextData_System"
	for _, lang := range []string{"be", "ja"} {
		doc := xliff.File{SourceLang: "en", TargetLang: lang}
		if err := addUnits(&doc, table, asset, nil); err != nil {
			t.Fatal(err)
		}
		if len(doc.Units) != 1 || doc.Units[0].ID != asset+"/SYS_OTHER" {
			t.Fatalf("unexpected %s units: %+v", lang, doc.Units)
		}
	}
}

func TestCarryForwardRequiresUnchangedEnglish(t *testing.T) {
	table := textTable{
		languages: []string{"en"},
		rows: []textRow{
			{key: "same", texts: []string{"Hello {0}"}},
			{key: "changed", texts: []string{"Good night"}},
		},
	}
	previous := map[string]xliff.Unit{
		"Asset/same":    {Source: textPieces("Hello {0}"), Target: textPieces("Вітаем, {0}!"), State: "translated"},
		"Asset/changed": {Source: textPieces("Good day"), Target: textPieces("Добры дзень")},
	}
	doc := xliff.File{SourceLang: "en", TargetLang: "be"}
	if err := addUnits(&doc, table, "Asset", previous); err != nil {
		t.Fatal(err)
	}
	if doc.Units[0].State != "translated" || xliff.Plain(doc.Units[0].Target) != "Вітаем, {0}!" || doc.Units[1].Target != nil {
		t.Fatalf("unexpected carry-forward: %+v", doc.Units)
	}
}
