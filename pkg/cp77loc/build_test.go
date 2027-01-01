package cp77loc

import (
	ctxpkg "context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestBuildRequiresLocaleDirectory(t *testing.T) {
	dir := t.TempDir()
	opts := BuildOptions{Raw: dir, XLIFF: dir, Output: filepath.Join(dir, "mod.archive")}
	for _, locale := range []string{"", "..", "base/pl-pl", `base\pl-pl`, "pl-pl."} {
		opts.DestinationLocale = locale
		if _, err := build(t.Context(), opts, nil); err == nil || !strings.Contains(err.Error(), "invalid destination locale") {
			t.Errorf("build with locale %q = %v; want a locale validation error", locale, err)
		}
	}
}

func TestBuildPortsAndPacksSelectedLocale(t *testing.T) {
	for _, tt := range []struct{ name, source, destination string }{
		{"default Russian to Polish", "", "pl-pl"},
		{"English to Japanese", "en-us", "jp-jp"},
		{"Japanese in its own slot", "jp-jp", "jp-jp"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testBuildLocale(t, tt.source, tt.destination)
		})
	}
}

func testBuildLocale(t *testing.T, source, destination string) {
	t.Helper()
	dir := t.TempDir()
	opts := BuildOptions{
		Raw: filepath.Join(dir, "raw"), XLIFF: filepath.Join(dir, "xliff"),
		SourceLocale: source, DestinationLocale: destination, Output: filepath.Join(dir, "custom.archive"),
	}
	if source == "" {
		source = "ru-ru"
	}
	const stem = "onscreens/example"
	const base = "base/localization/"
	const expansion = "ep1/localization/"
	const rawRU = `{
"Data":{"RootChunk":{"root":{"Data":{"entries":[
{"primaryKey":"1",
"femaleVariant": "Russian female",
"maleVariant": "Russian male"
},
{"primaryKey":"2",
"femaleVariant": "Russian only"
}]}}}}}`
	const rawPL = `{
"Data":{"RootChunk":{"root":{"Data":{"entries":[
{"primaryKey":"1",
"femaleVariant": "Polish female",
"maleVariant": "Polish male"
}]}}}}}`
	for _, root := range []string{base, expansion} {
		for lang, data := range map[string]string{destination: rawPL, source: rawRU} {
			path := filepath.Join(opts.Raw, filepath.FromSlash(root+lang+"/"+stem+jsonExt))
			if err := writeFile(path, []byte(data)); err != nil {
				t.Fatal(err)
			}
		}
	}
	// A stale binary already next to the stock JSON must never be packed.
	stale := filepath.Join(opts.Raw, filepath.FromSlash(base+destination+"/"+stem+".json"))
	if err := writeFile(stale, []byte("CR2W stale")); err != nil {
		t.Fatal(err)
	}

	for root, units := range map[string]string{
		base: `<trans-unit id="1"><source>Russian female</source><target>Belarusian base&#13;&#10;line</target></trans-unit>
<trans-unit id="1@male"><source>Russian male</source><target>Belarusian base&#13;&#10;line</target></trans-unit>
<trans-unit id="2"><source>Russian only</source><target>Missing in Polish</target></trans-unit>`,
		expansion: `<trans-unit id="1"><source>Russian female</source><target>Belarusian expansion</target></trans-unit>
<trans-unit id="1@male"><source>Russian male</source></trans-unit>`,
	} {
		path := filepath.Join(opts.XLIFF, filepath.FromSlash(root+source+"/"+stem+".xlf"))
		data := `<xliff version="1.2"><file source-language="` + stockLocales[source].language +
			`" target-language="be"><body>` + units + `</body></file></xliff>`
		if err := writeFile(path, []byte(data)); err != nil {
			t.Fatal(err)
		}
	}

	var calls []string
	run := func(_ ctxpkg.Context, args ...string) error {
		calls = append(calls, args[0])
		switch args[0] {
		case "convert":
			if !slices.Equal(args[3:], []string{"--pattern", "*.json.json", "--verbosity", "Quiet"}) ||
				args[1] != "deserialize" {
				t.Fatalf("deserialize args = %q", args)
			}
			return walkFiles(args[2], func(rel string) error {
				if !strings.HasSuffix(rel, jsonExt) {
					return fmt.Errorf("unexpected deserialize input %q", rel)
				}
				source := filepath.Join(args[2], rel)
				data, err := os.ReadFile(source)
				if err != nil {
					return err
				}
				return os.WriteFile(strings.TrimSuffix(source, ".json"), append([]byte("CR2W "), data...), 0o644)
			})
		case "pack":
			want := map[string]string{
				base + destination + "/" + stem + ".json":      "Belarusian base",
				expansion + destination + "/" + stem + ".json": "Belarusian expansion",
			}
			got := map[string]string{}
			if err := walkFiles(args[1], func(rel string) error {
				data, err := os.ReadFile(filepath.Join(args[1], rel))
				if err != nil {
					return err
				}
				rel = filepath.ToSlash(rel)
				if !strings.HasPrefix(string(data), "CR2W ") || !strings.Contains(string(data), `"femaleVariant": "`+want[rel]) {
					return fmt.Errorf("unexpected compiled asset at %s: %s", rel, data)
				}
				got[rel] = want[rel]
				return nil
			}); err != nil {
				return err
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("pack inputs = %v; want %v", got, want)
			}
			return os.WriteFile(filepath.Join(args[3], filepath.Base(args[1])+".archive"), []byte("fixture archive"), 0o644)
		default:
			return fmt.Errorf("unexpected WolvenKit command %q", args)
		}
	}
	var updates []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { updates = append(updates, u) })
	got, err := build(ctx, opts, run)
	want := BuildResult{Archive: opts.Output, Included: 3, Missing: 1, Resources: 2}
	if source == destination {
		want.Included, want.Missing = 4, 0
	}
	if err != nil || got != want {
		t.Fatalf("build = %+v, %v; want %+v", got, err, want)
	}
	if !slices.Equal(calls, []string{"convert", "pack"}) {
		t.Fatalf("WolvenKit calls = %v", calls)
	}
	var packing []progress.Update
	for _, update := range updates {
		if update.Phase == progress.Package {
			packing = append(packing, update)
		}
	}
	wantPacking := []progress.Update{
		{Phase: progress.Package, Detail: destination},
		{Phase: progress.Package, Detail: destination, Done: true},
	}
	if !slices.Equal(packing, wantPacking) {
		t.Fatalf("WolvenKit packing updates = %+v; want %+v", packing, wantPacking)
	}
	if data, err := os.ReadFile(opts.Output); err != nil || string(data) != "fixture archive" {
		t.Fatalf("archive = %q, %v", data, err)
	}
	if data, err := os.ReadFile(stale); err != nil || string(data) != "CR2W stale" {
		t.Fatalf("pinned resource changed: %q, %v", data, err)
	}
	if _, err := build(t.Context(), opts, run); !errors.Is(err, os.ErrExist) {
		t.Fatalf("second build = %v; want an existing-output error", err)
	}
	opts.Output = filepath.Join(dir, "incomplete.archive")
	noCompile := func(_ ctxpkg.Context, args ...string) error {
		if args[0] != "convert" {
			t.Fatalf("called %q after a missing compile output", args[0])
		}
		return nil
	}
	updates = nil
	if _, err := build(ctx, opts, noCompile); err == nil || !strings.Contains(err.Error(), "did not compile") {
		t.Fatalf("build with missing compile output = %v", err)
	}
	if want := (progress.Update{Phase: progress.Verify, Detail: "CR2W", Total: 2, Unit: progress.Files}); len(updates) == 0 || updates[len(updates)-1] != want {
		t.Fatalf("verification should stop at zero completed: %+v", updates)
	}
	for _, update := range updates {
		if update.Phase == progress.Package || update.Phase == progress.Publish {
			t.Fatalf("build reported later phases after a failed verification: %+v", updates)
		}
	}
	if _, err := os.Stat(opts.Output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("incomplete archive was published: %v", err)
	}
}
