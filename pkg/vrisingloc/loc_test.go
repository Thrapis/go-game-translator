package vrisingloc

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

const firstID = "de5768be-d168-42f3-b253-9f0422772f17"
const secondID = "efe43767-3ddf-4339-8d9e-e4d4c2c566e7"

func TestCompileFromStockUsesPinnedEnglish(t *testing.T) {
	dir := t.TempDir()
	paths := map[string]string{
		"English.json": `{"Codes":[],"Nodes":[{"Guid":"` + firstID + `","Text":"Sword"}]}`,
		"filtered.xlf": `<xliff version="1.2"><file source-language="en" target-language="be"><body><trans-unit id="` +
			firstID + `"><source>Sword</source><target>Меч</target></trans-unit></body></file></xliff>`,
		"plugin.dll": "MZ fixture",
	}
	for name, data := range paths {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "text.zip")
	if err := CompileFromStock(t.Context(), filepath.Join(dir, "English.json"), filepath.Join(dir, "filtered.xlf"),
		filepath.Join(dir, "plugin.dll"), out); err != nil {
		t.Fatal(err)
	}
	mod, err := zip.OpenReader(out)
	if err != nil {
		t.Fatal(err)
	}
	defer mod.Close()
	if len(mod.File) != 3 || mod.File[1].Name != "VRising_Data/StreamingAssets/Localization/Belarusian.json" {
		t.Fatalf("unexpected mod entries: %v", mod.File)
	}
}

func TestExportCompile(t *testing.T) {
	raw := []byte(`{"Codes":[{"Key":"</c>","Value":"</color>"}],"Nodes":[` +
		`{"Guid":"` + firstID + `","Text":"[n]Sword"},` +
		`{"Guid":"` + secondID + `","Text":"<skillcolor>{damage}</c> damage"}]}`)
	en, err := parseTable(raw)
	if err != nil {
		t.Fatal(err)
	}
	old := map[string]xliff.Unit{
		firstID:  {Source: pieces("[n]Sword"), Target: pieces("[m]Меч"), State: "translated"},
		secondID: {Source: pieces("{damage} old"), Target: pieces("{damage} раней")},
	}
	doc := exportDocument(en, "be", nil, old)
	if doc.Units[0].State != "translated" || doc.Units[1].Target != nil {
		t.Fatalf("unexpected carry-forward: %+v", doc.Units)
	}
	var b bytes.Buffer
	if dropped, err := xliff.Write(&b, &doc); err != nil || len(dropped) != 0 {
		t.Fatalf("write: %v, dropped %v", err, dropped)
	}
	units, err := readBelarusian(&b)
	if err != nil {
		t.Fatal(err)
	}
	got, count, err := compileTable(en, units)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 || got.Nodes[0].Text != "[m]Меч" || got.Nodes[1] != en.Nodes[1] ||
		!bytes.Equal(got.Codes, en.Codes) || en.Nodes[0].Text != "[n]Sword" {
		t.Fatalf("compile did not preserve the English input, fallback or codes: %+v", got)
	}
}

func TestCompileRejectsChangedSourceAndControls(t *testing.T) {
	en := table{Nodes: []node{{firstID, `<skillcolor>{damage}</c> damage`}}}
	for _, tc := range []struct{ source, target, reason string }{
		{"old", "Шкода", "source changed"},
		{en.Nodes[0].Text, "<skillcolor>Шкода</c>", "controls"},
		{en.Nodes[0].Text, "<skillcolor>{damage}{bad}</c> Шкода", "controls"},
		{en.Nodes[0].Text, "</c>Шкода <skillcolor>{damage}", "controls"},
	} {
		_, _, err := compileTable(en, map[string]xliff.Unit{
			firstID: {Source: pieces(tc.source), Target: pieces(tc.target)},
		})
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("target %q: expected %q, got %v", tc.target, tc.reason, err)
		}
	}
}

func TestGenderVariantsKeepTheirOwnArguments(t *testing.T) {
	source := `[n]{one} a\n[f]{two} b\n[m]{three} c`
	if !sameControls(source, `[n]а {one}\n[f]б {two}\n[m]в {three}`) {
		t.Fatal("rejected translated gender variants")
	}
	if sameControls(source, `[n]а {two}\n[f]б {one}\n[m]в {three}`) {
		t.Fatal("accepted arguments swapped between variants")
	}
	if sameControls("[n]Sword", "Меч[m]") {
		t.Fatal("accepted a misplaced noun gender")
	}
}

func TestColorSpansCanMoveAsWholeBlocks(t *testing.T) {
	source := `<skillcolor>{damage}</c> and <blood>Leech</c> for <skillcolor>{duration}s</c>`
	target := `Да <skillcolor>{duration} сек.</c>: <skillcolor>{damage}</c> і <blood>Высмоктванне жыцця</c>`
	en := table{Nodes: []node{{firstID, source}}}
	got, count, err := compileTable(en, map[string]xliff.Unit{
		firstID: {Source: pieces(source), Target: pieces(target)},
	})
	if err != nil || count != 1 || got.Nodes[0].Text != target {
		t.Fatalf("compile moved color spans: %d translated, %v", count, err)
	}
}

func TestColorSpansKeepTheirStructure(t *testing.T) {
	for _, tc := range []struct{ name, source, target string }{
		{"argument changes color", `<blood>{a}</c> <skillcolor>{b}</c>`, `<blood>{b}</c> <skillcolor>{a}</c>`},
		{"argument leaves its span", `<blood>{a}</c>`, `<blood>тэкст</c> {a}`},
		{"nesting changes", `<blood><skillcolor>{a}</c></c>`, `<skillcolor><blood>{a}</c></c>`},
		{"missing close", `<blood>{a}</c>`, `<blood>{a}`},
		{"extra span", `<blood>{a}</c>`, `<blood>{a}</c> <blood>тэкст</c>`},
		{"spans cross an input control", `<blood>Leech</c> [:Interact] <skillcolor>{a}</c>`, `<skillcolor>{a}</c> [:Interact] <blood>тэкст</c>`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if sameControls(tc.source, tc.target) {
				t.Fatal("accepted changed control structure")
			}
		})
	}
}

func TestEmptyTargetWithPlaceholdersFallsBackToEnglish(t *testing.T) {
	const source = "{damage} damage"
	data := `<xliff version="1.2"><file original="English.json" source-language="en" target-language="be"><body>` +
		`<trans-unit id="` + firstID + `"><source><ph id="1">{damage}</ph> damage</source><target> </target></trans-unit>` +
		`</body></file></xliff>`
	units, err := readBelarusian(strings.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	out, count, err := compileTable(table{Nodes: []node{{firstID, source}}}, units)
	if err != nil || count != 0 || out.Nodes[0].Text != source {
		t.Fatalf("want English fallback, got %+v (%d targets), err=%v", out, count, err)
	}
}
