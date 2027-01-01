package deadlockloc

import (
	"bytes"
	"encoding/binary"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

func TestApplyTargetsPreservesDocument(t *testing.T) {
	source := []byte("\"lang\"\n{\n \"Language\" \"english\"\n \"Tokens\"\n {\n  \"A\" \"Old\"\n  \"B\" \"Keep\"\n }\n}\n")
	got, err := applyTargets(source, map[string]string{"a": "Новы \"тэкст\"\nрадок"})
	if err != nil {
		t.Fatal(err)
	}
	want := "\"lang\"\n{\n \"Language\" \"english\"\n \"Tokens\"\n {\n  \"A\" \"Новы \\\"тэкст\\\"\\nрадок\"\n  \"B\" \"Keep\"\n }\n}\n"
	if string(got) != want {
		t.Fatalf("applyTargets:\n%s\nwant:\n%s", got, want)
	}
}

func TestApplyTargetsRejectsMissingKey(t *testing.T) {
	if _, err := applyTargets([]byte(`"root"{"A""value"}`), map[string]string{"missing": "x"}); err == nil {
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
