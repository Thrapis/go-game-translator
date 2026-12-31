// Command vrisingloc exports V Rising's stock localization and packages a
// Belarusian XLIFF for the client-side BepInEx plugin.
// Package vrisingloc exports V Rising's stock localization and builds the
// separate Belarusian client language mod.
package vrisingloc

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

// Main runs the standalone vrisingloc CLI and may exit the process.
func Main() {
	var err error
	if len(os.Args) >= 2 {
		switch os.Args[1] {
		case "extract":
			err = extractCommand(os.Args[2:])
		case "compile":
			err = compileCommand(os.Args[2:])
		default:
			err = fmt.Errorf("usage: vrisingloc extract|compile [flags]")
		}
	} else {
		err = fmt.Errorf("usage: vrisingloc extract|compile [flags]")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func readStock(game, language string) (table, []byte, error) {
	path := filepath.Join(game, "VRising_Data", "StreamingAssets", "Localization", language+".json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return table{}, nil, err
	}
	data, err := parseTable(raw)
	if err != nil {
		return table{}, nil, fmt.Errorf("%s: %w", path, err)
	}
	return data, raw, nil
}

func loadXLIFF(path string) (map[string]xliff.Unit, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	units, err := readBelarusian(f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return units, nil
}

func extractCommand(args []string) error {
	flags := flag.NewFlagSet("extract", flag.ContinueOnError)
	game := flags.String("game", "", "installed V Rising client directory")
	out := flags.String("out", "", "new output directory")
	prev := flags.String("prev", "", "previous en–be localization.xlf (optional)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *game == "" || *out == "" || flags.NArg() != 0 {
		return fmt.Errorf("extract requires -game and -out")
	}
	return Extract(*game, *out, *prev)
}

// Extract exports the installed game's stock and reference files to a new
// directory. Previous is an optional translated en–be XLIFF file.
func Extract(game, out, previous string) error {
	if game == "" || out == "" {
		return fmt.Errorf("extract requires a game directory and an output directory")
	}
	var old map[string]xliff.Unit
	if previous != "" {
		var err error
		old, err = loadXLIFF(previous)
		if err != nil {
			return err
		}
	}
	en, raw, err := readStock(game, "English")
	if err != nil {
		return err
	}
	files := map[string][]byte{filepath.Join("stock", "English.json"): raw}
	for _, lang := range []struct{ code, name string }{
		{"be", ""}, {"uk", "Ukrainian"}, {"pl", "Polish"}, {"ru", "Russian"},
	} {
		var reference map[string]string
		if lang.name != "" {
			loc, raw, err := readStock(game, lang.name)
			if err != nil {
				return err
			}
			files[filepath.Join("stock", lang.name+".json")] = raw
			reference = make(map[string]string, len(loc.Nodes))
			for _, row := range loc.Nodes {
				reference[row.Guid] = row.Text
			}
		}
		doc := exportDocument(en, lang.code, reference, old)
		var b bytes.Buffer
		dropped, err := xliff.Write(&b, &doc)
		if err != nil || len(dropped) != 0 {
			return fmt.Errorf("en-%s: could not write XLIFF (%d rejected targets): %v", lang.code, len(dropped), err)
		}
		files[filepath.Join("en-"+lang.code, "localization.xlf")] = b.Bytes()
		targets := 0
		for _, unit := range doc.Units {
			if unit.Target != nil {
				targets++
			}
		}
		fmt.Printf("en-%s: %d units, %d targets\n", lang.code, len(doc.Units), targets)
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	for name, data := range files {
		path := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(path, data, 0644); err != nil {
			return err
		}
	}
	fmt.Println("Exported:", out)
	return nil
}

func compileCommand(args []string) error {
	flags := flag.NewFlagSet("compile", flag.ContinueOnError)
	game := flags.String("game", "", "installed V Rising client directory")
	in := flags.String("in", "", "translated en–be localization.xlf")
	plugin := flags.String("plugin", "", "built VRisingBelarusian.dll")
	out := flags.String("out", "", "new mod ZIP")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *game == "" || *in == "" || *plugin == "" || *out == "" || flags.NArg() != 0 {
		return fmt.Errorf("compile requires -game, -in, -plugin and -out")
	}
	return Compile(*game, *in, *plugin, *out)
}

// Compile builds a Belarusian mod ZIP for the installed game.
func Compile(game, translation, plugin, out string) error {
	if game == "" || translation == "" || plugin == "" || out == "" {
		return fmt.Errorf("compile requires game, translation, plugin and output paths")
	}
	units, err := loadXLIFF(translation)
	if err != nil {
		return err
	}
	en, raw, err := readStock(game, "English")
	if err != nil {
		return err
	}
	compiled, count, err := compileTable(en, units)
	if err != nil {
		return err
	}
	dll, err := os.ReadFile(plugin)
	if err != nil {
		return err
	}
	if !bytes.HasPrefix(dll, []byte("MZ")) {
		return fmt.Errorf("%s: expected a Windows/.NET DLL", plugin)
	}
	text, err := json.Marshal(compiled)
	if err != nil {
		return err
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, entry := range []struct {
		name string
		data []byte
	}{
		{"BepInEx/plugins/VRisingBelarusian/VRisingBelarusian.dll", dll},
		{"VRising_Data/StreamingAssets/Localization/Belarusian.json", text},
		{"BepInEx/plugins/VRisingBelarusian/English.sha256", fmt.Appendf(nil, "%x\n", sha256.Sum256(raw))},
	} {
		w, err := z.Create(entry.name)
		if err != nil {
			return err
		}
		if _, err := w.Write(entry.data); err != nil {
			return err
		}
	}
	if err := z.Close(); err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(b.Bytes())
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(out)
		return fmt.Errorf("could not write ZIP: write=%v close=%v", writeErr, closeErr)
	}
	fmt.Printf("Compiled %d Belarusian targets, %d English fallback nodes: %s\n", count, len(en.Nodes)-count, out)
	return nil
}
