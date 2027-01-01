package goddessloc

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const (
	belarusianLabelKey     = "SYS_05BTN_LNG_BE"
	belarusianLabelSource  = "Belarusian"
	belarusianLabelDefault = "Беларуская"
)

func compileCommand(args []string) error {
	flags := flag.NewFlagSet("compile", flag.ContinueOnError)
	raw := flags.String("in", "", "directory of extracted Zen text assets")
	translation := flags.String("xliff", "", "English–Belarusian XLIFF")
	out := flags.String("out", "", "new directory for edited Zen assets")
	config := flags.String("config", "", "original DefaultGame.ini")
	configOut := flags.String("config-out", "", "new DefaultGame.ini with Belarusian registered")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *raw == "" || *translation == "" || *out == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: goddessloc compile -in <raw> -xliff <en-be.xlf> -out <new-directory>")
	}
	return Compile(CompileOptions{Raw: *raw, XLIFF: *translation, Output: *out, Config: *config, ConfigOutput: *configOut})
}

// CompileOptions selects extracted assets and the translated XLIFF. Set both
// Config and ConfigOutput to register Belarusian in a copy of DefaultGame.ini.
type CompileOptions struct {
	Raw, XLIFF, Output, Config, ConfigOutput string
}

// Compile builds edited game text assets in a new directory.
func Compile(opts CompileOptions) error {
	return CompileContext(context.Background(), opts)
}

// CompileContext is Compile with optional progress reporting.
func CompileContext(ctx context.Context, opts CompileOptions) error {
	if opts.Raw == "" || opts.XLIFF == "" || opts.Output == "" {
		return fmt.Errorf("compile requires a raw asset directory, XLIFF and output directory")
	}
	if (opts.Config == "") != (opts.ConfigOutput == "") {
		return fmt.Errorf("-config and -config-out must be supplied together")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	var updatedConfig []byte
	if opts.Config != "" {
		original, err := os.ReadFile(opts.Config)
		if err != nil {
			return err
		}
		updatedConfig, err = registerBelarusian(original)
		if err != nil {
			return err
		}
	}
	data, err := os.ReadFile(opts.XLIFF)
	if err != nil {
		return err
	}
	doc, problems, err := xliff.Read(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if len(problems) != 0 || doc.SourceLang != "en" || doc.TargetLang != "be" {
		return fmt.Errorf("expected valid en–be XLIFF without placeholder errors")
	}
	targets := make(map[string]xliff.Unit)
	for _, unit := range doc.Units {
		if unit.Target == nil || xliff.Plain(unit.Target) == "" {
			continue
		}
		if _, exists := targets[unit.ID]; exists {
			return fmt.Errorf("duplicate translated ID %q", unit.ID)
		}
		targets[unit.ID] = unit
	}
	if len(targets) == 0 {
		return fmt.Errorf("no Belarusian translations in %s", opts.XLIFF)
	}
	paths, err := filepath.Glob(filepath.Join(opts.Raw, textPrefix+"*.uasset"))
	if err != nil {
		return err
	}
	replacements := make(map[string][]byte)
	convert := progress.Start(ctx, progress.Convert, "text tables", progress.Files, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name := filepath.Base(path)
		updated, changed, err := translateTable(data, strings.TrimSuffix(name, ".uasset"), targets)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if changed {
			replacements[name] = updated
		}
		convert.Advance()
	}
	if len(targets) != 0 {
		return fmt.Errorf("%d translated units have no matching asset text key", len(targets))
	}
	convert.Finish()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Mkdir(opts.Output, 0755); err != nil {
		return err
	}
	outputs := len(replacements)
	if updatedConfig != nil {
		outputs++
	}
	publish := progress.Start(ctx, progress.Publish, "", progress.Files, outputs)
	for name, data := range replacements {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := publish.Step(os.WriteFile(filepath.Join(opts.Output, name), data, 0644)); err != nil {
			return err
		}
	}
	if updatedConfig != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
		file, err := os.OpenFile(opts.ConfigOutput, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = file.Write(updatedConfig)
		closeErr := file.Close()
		if err != nil {
			return err
		}
		if err := publish.Step(closeErr); err != nil {
			return err
		}
	}
	publish.Finish()
	return nil
}

func translateTable(data []byte, asset string, targets map[string]xliff.Unit) ([]byte, bool, error) {
	table, err := readTable(data)
	if err != nil {
		return nil, false, err
	}
	en := slices.Index(table.languages, "en")
	if en < 0 {
		return nil, false, fmt.Errorf("English column is required")
	}
	start := int(little.Uint32(data[4:]))
	reader := bytes.NewReader(data[start+6:])
	for range table.languages {
		_, _ = readFString(reader)
	}
	var out bytes.Buffer
	out.Write(data[:start+2])
	count := uint32(len(table.languages) + 1)
	var field [4]byte
	little.PutUint32(field[:], count)
	out.Write(field[:])
	out.Write(data[start+6 : len(data)-reader.Len()])
	appendFString(&out, "be")
	last := len(data) - reader.Len()
	rowCountOffset := out.Len()
	out.Write(data[last : last+4])
	last += 4
	_, _ = reader.Seek(4, io.SeekCurrent)
	for _, row := range table.rows {
		_, _ = reader.Seek(2, io.SeekCurrent)
		_, _ = readFString(reader)
		begin := len(data) - reader.Len()
		out.Write(data[last:begin])
		out.Write(field[:])
		_, _ = reader.Seek(4, io.SeekCurrent)
		begin = len(data) - reader.Len()
		for range row.texts {
			_, _ = readFString(reader)
		}
		last = len(data) - reader.Len()
		out.Write(data[begin:last])
		id := asset + "/" + row.key
		target := row.texts[en]
		if preserveSystemText(asset, row.key) {
			// Older XLIFF files may still contain these entries.
			delete(targets, id)
			appendFString(&out, target)
			continue
		}
		if unit, exists := targets[id]; exists {
			if xliff.Plain(unit.Source) != row.texts[en] {
				return nil, false, fmt.Errorf("source changed for %s", id)
			}
			target = xliff.Plain(unit.Target)
			sourceArgs := formatArgument.FindAllString(row.texts[en], -1)
			targetArgs := formatArgument.FindAllString(target, -1)
			slices.Sort(sourceArgs)
			slices.Sort(targetArgs)
			if !slices.Equal(sourceArgs, targetArgs) {
				return nil, false, fmt.Errorf("format arguments changed for %s", id)
			}
			delete(targets, id)
		}
		if asset == "DA_LocalizeTextData_UI" && row.key == "SYS_05BTN_LNG_000" {
			target = row.texts[en]
		}
		appendFString(&out, target)
	}
	if asset == "DA_LocalizeTextData_UI" {
		for _, row := range table.rows {
			if row.key == belarusianLabelKey {
				return nil, false, fmt.Errorf("Belarusian language label key already exists")
			}
		}
		label := belarusianLabelDefault
		id := asset + "/" + belarusianLabelKey
		if unit, exists := targets[id]; exists {
			if xliff.Plain(unit.Source) != belarusianLabelSource {
				return nil, false, fmt.Errorf("source changed for %s", id)
			}
			label = xliff.Plain(unit.Target)
			delete(targets, id)
		}
		little.PutUint32(out.Bytes()[rowCountOffset:], uint32(len(table.rows)+1))
		out.Write([]byte{0, 5})
		appendFString(&out, belarusianLabelKey)
		out.Write(field[:])
		for range count {
			appendFString(&out, label)
		}
	}
	out.Write(data[last:])
	// This Zen package contains one export. Its cooked serial size excludes
	// the four-byte package tag at the end of the chunk.
	if start < 44 {
		return nil, false, fmt.Errorf("truncated Zen package summary")
	}
	export := int(little.Uint32(data[32:]))
	exportEnd := int(little.Uint32(data[36:]))
	if export < 44 || exportEnd != export+72 || exportEnd > start ||
		little.Uint64(data[export:]) != 0 || little.Uint64(data[export+8:]) != uint64(len(data)-start-4) {
		return nil, false, fmt.Errorf("unexpected Zen export map")
	}
	result := out.Bytes()
	little.PutUint64(result[export+8:], uint64(len(result)-start-4))
	if _, err := readTable(result); err != nil {
		return nil, false, fmt.Errorf("edited asset failed validation: %w", err)
	}
	return result, true, nil
}

func registerBelarusian(data []byte) ([]byte, error) {
	const section = "[/Script/Bacchus.BCS_DeveloperSettings_UserSettings]"
	const entry = `+SupportedLanguages=(CultureName="be",DisplayName=LOCTABLE("DA_LocalizeTextData_UI", "` + belarusianLabelKey + `"),SteamLanguage="belarusian")`
	lines := strings.SplitAfter(string(data), "\n")
	var out strings.Builder
	inSection := false
	lastLanguage := -1
	for i, line := range lines {
		text := strings.TrimSpace(strings.TrimPrefix(line, "\uFEFF"))
		if strings.HasPrefix(text, "[") {
			inSection = text == section
		}
		if inSection && strings.HasPrefix(text, "+SupportedLanguages=") {
			if strings.Contains(text, `CultureName="be"`) {
				return nil, fmt.Errorf("Belarusian is already registered in DefaultGame.ini")
			}
			lastLanguage = i
		}
	}
	if lastLanguage < 0 {
		return nil, fmt.Errorf("supported languages not found in DefaultGame.ini")
	}
	for i, line := range lines {
		out.WriteString(line)
		if i == lastLanguage {
			ending := "\n"
			if strings.HasSuffix(line, "\r\n") {
				ending = "\r\n"
			}
			if !strings.HasSuffix(line, "\n") {
				out.WriteString(ending)
			}
			out.WriteString(entry + ending)
		}
	}
	return []byte(out.String()), nil
}

func appendFString(out *bytes.Buffer, text string) {
	units := utf16.Encode([]rune(text))
	var field [4]byte
	little.PutUint32(field[:], uint32(-int32(len(units)+1)))
	out.Write(field[:])
	for _, unit := range units {
		little.PutUint16(field[:2], unit)
		out.Write(field[:2])
	}
	out.Write([]byte{0, 0})
}
