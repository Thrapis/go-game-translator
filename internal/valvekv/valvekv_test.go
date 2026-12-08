package valvekv

import (
	"strings"
	"testing"
	"unicode/utf16"
)

// A localization file: BOM, comments, a multi-line value, two pairs on one
// line, a conditional and escaped quotes. Only the leaves come back, with the
// path of the blocks that hold them.
func TestParseLocalization(t *testing.T) {
	src := "\xef\xbb\xbf\"lang\"\r\n{\r\n\t\"Language\"\t\t\"english\"\r\n\t\"Tokens\"\r\n\t{\r\n" +
		"\t\t// a comment with \"quotes\" {braces}\r\n" +
		"\t\t\"a\"\t\"Say \\\"hi\\\"<br>\"\r\n" +
		"\t\t\"b\" \"line one\r\nline two\"\r\n" +
		"\t\t\"c\" \"x\"\t\t\"d\" \"y\" [$WIN32]\r\n" +
		"\t}\r\n}\r\n"
	f, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []Pair{
		{Path: "lang", Key: "Language", Value: "english", Line: 3},
		{Path: "lang/Tokens", Key: "a", Value: `Say \"hi\"<br>`, Line: 7},
		{Path: "lang/Tokens", Key: "b", Value: "line one\r\nline two", Line: 8},
		{Path: "lang/Tokens", Key: "c", Value: "x", Line: 10},
		{Path: "lang/Tokens", Key: "d", Value: "y", Cond: "[$WIN32]", Line: 10},
	}
	if len(f.Pairs) != len(want) {
		t.Fatalf("pairs = %+v", f.Pairs)
	}
	for i, p := range f.Pairs {
		if p != want[i] {
			t.Errorf("pair %d = %+v, want %+v", i, p, want[i])
		}
	}
}

// accolades_*.txt has its own root and the tokens directly under it.
func TestParseVDataRoot(t *testing.T) {
	f, err := Parse([]byte("\"accolades.vdata\"\n{\n\t\"k:f\"\t\"v\"\n}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pairs) != 1 || f.Pairs[0].Path != "accolades.vdata" || f.Pairs[0].Key != "k:f" {
		t.Fatalf("pairs = %+v", f.Pairs)
	}
}

// closecaption files are UTF-16LE with a BOM.
func TestParseUTF16(t *testing.T) {
	s := "\"lang\" { \"Tokens\" { \"k\" \"Прывітанне\" } }"
	b := []byte{0xff, 0xfe}
	for _, u := range utf16.Encode([]rune(s)) {
		b = append(b, byte(u), byte(u>>8))
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Pairs) != 1 || f.Pairs[0].Value != "Прывітанне" {
		t.Fatalf("pairs = %+v", f.Pairs)
	}
}

func TestParseErrors(t *testing.T) {
	for name, src := range map[string]string{
		"unterminated string": "\"lang\" { \"k\" \"v",
		"unclosed block":      "\"lang\" { \"k\" \"v\"",
		"stray close":         "\"lang\" { } }",
		"key without value":   "\"lang\" { \"k\" }",
		"bare token":          "\"lang\" { k \"v\" }",
	} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: no error", name)
		} else if !strings.Contains(err.Error(), "line") {
			t.Errorf("%s: error lacks a line number: %v", name, err)
		}
	}
}

func TestUnescape(t *testing.T) {
	for in, want := range map[string]string{
		`a \"b\" c`:      `a "b" c`,
		`don\'t`:         `don't`,
		`one\ntwo\tx`:    "one\ntwo\tx",
		`back\\slash`:    `back\slash`,
		`odd \q kept`:    `odd \q kept`,
		`trailing \`:     `trailing \`,
		`plain <br> {x}`: `plain <br> {x}`,
	} {
		if got := Unescape(in); got != want {
			t.Errorf("Unescape(%q) = %q, want %q", in, got, want)
		}
	}
}
