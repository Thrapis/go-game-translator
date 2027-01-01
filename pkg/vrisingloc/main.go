// Command vrisingloc exports V Rising's stock localization and packages a
// Belarusian XLIFF for the client-side BepInEx plugin.
// Package vrisingloc exports V Rising's stock localization and builds the
// separate Belarusian client language mod.
package vrisingloc

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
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

func stockPath(game, language string) string {
	return filepath.Join(game, "VRising_Data", "StreamingAssets", "Localization", language+".json")
}

func readStock(path string) (table, []byte, error) {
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
	return ExtractContext(context.Background(), game, out, previous)
}

// ExtractContext is Extract with optional progress reporting.
func ExtractContext(ctx context.Context, game, out, previous string) error {
	if game == "" || out == "" {
		return fmt.Errorf("extract requires a game directory and an output directory")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var old map[string]xliff.Unit
	if previous != "" {
		var err error
		old, err = loadXLIFF(previous)
		if err != nil {
			return err
		}
	}
	languages := []struct{ code, name string }{
		{"be", ""}, {"uk", "Ukrainian"}, {"pl", "Polish"}, {"ru", "Russian"},
	}
	extract := progress.Start(ctx, progress.Extract, "stock tables", progress.Files, len(languages))
	en, raw, err := readStock(stockPath(game, "English"))
	if err != nil {
		return err
	}
	extract.Advance()
	files := map[string][]byte{filepath.Join("stock", "English.json"): raw}
	references := make(map[string]map[string]string)
	for _, lang := range languages {
		if err := ctx.Err(); err != nil {
			return err
		}
		if lang.name != "" {
			loc, raw, err := readStock(stockPath(game, lang.name))
			if err != nil {
				return err
			}
			files[filepath.Join("stock", lang.name+".json")] = raw
			reference := make(map[string]string, len(loc.Nodes))
			for _, row := range loc.Nodes {
				reference[row.Guid] = row.Text
			}
			references[lang.code] = reference
			extract.Advance()
		}
	}
	extract.Finish()
	xliffs := progress.Start(ctx, progress.XLIFF, "", progress.Files, len(languages))
	for _, lang := range languages {
		if err := ctx.Err(); err != nil {
			return err
		}
		doc := exportDocument(en, lang.code, references[lang.code], old)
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
		xliffs.Advance()
	}
	xliffs.Finish()
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	publish := progress.Start(ctx, progress.Publish, "", progress.Files, len(files))
	for name, data := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		path := filepath.Join(out, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return err
		}
		if err := publish.Step(os.WriteFile(path, data, 0644)); err != nil {
			return err
		}
	}
	publish.Finish()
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
	return CompileContext(context.Background(), game, translation, plugin, out)
}

// CompileContext is Compile with optional progress reporting.
func CompileContext(ctx context.Context, game, translation, plugin, out string) error {
	if game == "" || translation == "" || plugin == "" || out == "" {
		return fmt.Errorf("compile requires game, translation, plugin and output paths")
	}
	return CompileFromStock(ctx, stockPath(game, "English"), translation, plugin, out)
}

// CompileFromStock builds the same mod using a pinned English table, such as
// stock/English.json emitted by ExtractContext. No installed game is needed.
func CompileFromStock(ctx context.Context, english, translation, plugin, out string) error {
	if english == "" || translation == "" || plugin == "" || out == "" {
		return fmt.Errorf("compile requires an English table, translation, plugin and output paths")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	units, err := loadXLIFF(translation)
	if err != nil {
		return err
	}
	en, raw, err := readStock(english)
	if err != nil {
		return err
	}
	convert := progress.Start(ctx, progress.Convert, "be", progress.Entries, len(en.Nodes))
	compiled, count, err := compileTableWithProgress(en, units, convert.Advance)
	if err != nil {
		return err
	}
	convert.Finish()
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
	entries := []struct {
		name string
		data []byte
	}{
		{"BepInEx/plugins/VRisingBelarusian/VRisingBelarusian.dll", dll},
		{"VRising_Data/StreamingAssets/Localization/Belarusian.json", text},
		{"BepInEx/plugins/VRisingBelarusian/English.sha256", fmt.Appendf(nil, "%x\n", sha256.Sum256(raw))},
	}
	pack := progress.Start(ctx, progress.Package, "ZIP", progress.Entries, len(entries))
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		w, err := z.Create(entry.name)
		if err != nil {
			return err
		}
		if _, err := w.Write(entry.data); err != nil {
			return err
		}
		pack.Advance()
	}
	if err := z.Close(); err != nil {
		return err
	}
	pack.Finish()
	if err := ctx.Err(); err != nil {
		return err
	}
	publish := progress.Start(ctx, progress.Publish, "ZIP", progress.Files, 1)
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
	publish.Advance()
	publish.Finish()
	fmt.Printf("Compiled %d Belarusian targets, %d English fallback nodes: %s\n", count, len(en.Nodes)-count, out)
	return nil
}
