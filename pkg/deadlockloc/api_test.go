package deadlockloc_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/deadlockloc"
)

func TestInstalledGameToXLIFFAndVPK(t *testing.T) {
	root := t.TempDir()
	installed := filepath.Join(root, "localization")
	if err := os.Mkdir(installed, 0o755); err != nil {
		t.Fatal(err)
	}
	stock := []byte(`"lang" { "Language" "english" "Tokens" { "hello" "Hello" "bye" "Goodbye" } }`)
	path := filepath.Join(installed, "citadel_main_english.txt")
	if err := os.WriteFile(path, stock, 0o644); err != nil {
		t.Fatal(err)
	}

	project := filepath.Join(root, "project")
	extracted, err := deadlockloc.Extract(t.Context(), deadlockloc.ExtractOptions{
		InstalledLocalization: installed, Output: project, Languages: []string{"en"},
	})
	if err != nil || extracted.Files != 1 {
		t.Fatalf("Extract = %+v, %v", extracted, err)
	}
	xliffDir := filepath.Join(root, "xliff")
	exported, err := deadlockloc.ExportXLIFF(t.Context(), project, "en", "be", xliffDir)
	if err != nil || exported.Files != 1 || exported.Units != 2 || exported.Targets != 0 {
		t.Fatalf("ExportXLIFF = %+v, %v", exported, err)
	}
	xliffPath := filepath.Join(xliffDir, "citadel_main.xlf")
	data, err := os.ReadFile(xliffPath)
	if err != nil {
		t.Fatal(err)
	}
	source := []byte("<source>Hello</source>")
	target := []byte("<source>Hello</source>\n<target state=\"translated\">Вітаю</target>")
	if !bytes.Contains(data, source) {
		t.Fatalf("expected source unit in %s", data)
	}
	if err := os.WriteFile(xliffPath, bytes.Replace(data, source, target, 1), 0o644); err != nil {
		t.Fatal(err)
	}

	output := filepath.Join(root, "dist", "pak90_dir.vpk")
	packed, err := deadlockloc.Pack(t.Context(), deadlockloc.PackOptions{
		Project: project, Output: output, XLIFF: xliffDir, TextOnly: true,
	})
	if err != nil || packed.Strings != 1 || packed.Entries != 1 || packed.Images != 0 {
		t.Fatalf("Pack = %+v, %v", packed, err)
	}
	vpk, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(vpk, []byte("Вітаю")) || !bytes.Contains(vpk, []byte("Goodbye")) {
		t.Fatal("VPK should contain the translated target and the untouched English fallback")
	}
	current, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(current, stock) {
		t.Fatal("the installed stock file changed")
	}
}

func TestExtractRejectsExistingOutput(t *testing.T) {
	root := t.TempDir()
	_, err := deadlockloc.Extract(t.Context(), deadlockloc.ExtractOptions{
		Output: root, InstalledLocalization: "unused",
	})
	if err == nil {
		t.Fatal("Extract accepted an existing output directory")
	}
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		t.Fatal("Extract removed an existing output directory")
	}
}
