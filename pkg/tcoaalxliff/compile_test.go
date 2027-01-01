package tcoaalxliff

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompileUsesEnglishFallbackAndKeepsModIdentity(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.txt")
	mod := filepath.Join(dir, "mod.txt")
	xlf := filepath.Join(dir, "MENUS.xlf")
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(source, "[VERSION]\nnew\n[LANGUAGE]\nEnglish\n[MENUS]\nPlay : Play\nQuit : Quit\n")
	write(mod, "[VERSION]\nold\n[LANGUAGE]\nБеларуская\n[MENUS]\nPlay : Old play\nQuit : Old quit\n")
	document := `<xliff version="1.2"><file original="MENUS" source-language="en" target-language="be"><body>
<trans-unit id="1"><source>Play</source><target>Гуляць</target></trans-unit>
<trans-unit id="2"><source>Quit</source><target/></trans-unit>
</body></file></xliff>`
	write(xlf, document)
	if err := Compile(source, dir, mod); err != nil {
		t.Fatal(err)
	}
	want := "[VERSION]\nnew\n[LANGUAGE]\nБеларуская\n[MENUS]\nPlay : Гуляць\nQuit : Quit\n"
	check := func() {
		t.Helper()
		got, err := os.ReadFile(mod)
		if err != nil || string(got) != want {
			t.Fatalf("mod = %q, err = %v; want %q", got, err, want)
		}
	}
	check()
	fresh := filepath.Join(dir, "fresh.txt")
	if err := CompileWithIdentity(t.Context(), source, mod, dir, fresh); err != nil {
		t.Fatal(err)
	}
	if contents, err := os.ReadFile(fresh); err != nil || string(contents) != want {
		t.Fatalf("new mod = %q, err = %v; want %q", contents, err, want)
	}
	write(xlf, strings.Replace(document, "<source>Play", "<source>Stale", 1))
	if err := Compile(source, dir, mod); err == nil {
		t.Fatal("accepted a stale source")
	}
	check()
}
