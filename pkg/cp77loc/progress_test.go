package cp77loc

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestExportXLIFFStopsAtFailedFile(t *testing.T) {
	in, out := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(in, "01.csv"), []byte("id,source,translation,context\n1,Привет,Вітаю,\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(in, "02.csv"), []byte("bad header\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	if err := ExportXLIFFContext(ctx, in, out, "ru", "be"); err == nil {
		t.Fatal("export accepted a malformed CSV")
	}
	want := []progress.Update{
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2},
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2, Completed: 1},
	}
	if !slices.Equal(updates, want) {
		t.Fatalf("updates after partial failure = %+v; want %+v", updates, want)
	}
	if _, err := os.Stat(filepath.Join(out, "01.xlf")); err != nil {
		t.Fatalf("counted an output that was not written: %v", err)
	}
}

func TestExportXLIFFCountsOnlyEligibleInputsIncludingEmptyOutputs(t *testing.T) {
	in, out := t.TempDir(), t.TempDir()
	for name, contents := range map[string]string{
		"01.csv":    "id,source,translation,context\n1,Привет,Вітаю,\n",
		"02.csv":    "id,source,translation,context\n2,Hello,,\n",
		"notes.txt": "ignored",
	} {
		if err := os.WriteFile(filepath.Join(in, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	if err := ExportXLIFFContext(ctx, in, out, "ru", "be"); err != nil {
		t.Fatal(err)
	}
	want := []progress.Update{
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2},
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2, Completed: 1},
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2, Completed: 2},
		{Phase: progress.XLIFF, Detail: "be", Unit: progress.Files, Total: 2, Completed: 2, Done: true},
	}
	if !slices.Equal(updates, want) {
		t.Fatalf("updates = %+v; want %+v", updates, want)
	}
	files, err := os.ReadDir(out)
	if err != nil || len(files) != 1 || files[0].Name() != "01.xlf" {
		t.Fatalf("output files = %v, %v; want 01.xlf only", files, err)
	}
}
