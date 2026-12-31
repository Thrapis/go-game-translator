package deadlockloc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/internal/xliff"
)

// codes lists the locked pieces; text is everything else.
func split(ps []xliff.Piece) (codes, text []string) {
	for _, p := range ps {
		if p.Code {
			codes = append(codes, p.Text)
		} else {
			text = append(text, p.Text)
		}
	}
	return
}

// Engine markup is locked, human-readable text is not, and the pieces always
// join back into the input.
func TestPieces(t *testing.T) {
	cases := []struct {
		in    string
		codes []string
	}{
		{`Gain <span class="highlight">{s:BonusSpirit} Spirit</span>.<br>Done`,
			[]string{`<span class="highlight">`, `{s:BonusSpirit}`, `</span>`, `<br>`}},
		{`<Panel class="AbilityPropertyIcon prop_tech_damage"></Panel> and <child id='SpeakerIcon' />`,
			[]string{`<Panel class="AbilityPropertyIcon prop_tech_damage">`, `</Panel>`, `<child id='SpeakerIcon' />`}},
		// VO stage directions and unknown words in angle brackets are text.
		{`<laughs> Hola! <in Spanish> <BATTLE CRY> <None>`, nil},
		{`%s1 killed %s2 (%partner%) for +10% and {%param1%}`,
			[]string{`%s1`, `%s2`, `%partner%`, `{%param1%}`}},
		{`{g:citadel_thousands:stat_value} {t:d:t:countdown_time}`,
			[]string{`{g:citadel_thousands:stat_value}`, `{t:d:t:countdown_time}`}},
		// Plural: only the selector head is locked, so few{}/many{} can be added.
		{`{stat_value, plural, one{kill} other{kills}}`,
			[]string{`{stat_value, plural, `}},
		// Deadlock also puts whitespace between a category and its arm.
		{`{wins, plural, one {win} other {wins}}`,
			[]string{`{wins, plural, `}},
		{"line one\nline two", []string{"\n"}},
	}
	for _, c := range cases {
		ps := pieces(c.in)
		if got := xliff.Plain(ps); got != c.in {
			t.Errorf("pieces(%q) joins back to %q", c.in, got)
		}
		codes, _ := split(ps)
		if strings.Join(codes, "|") != strings.Join(c.codes, "|") {
			t.Errorf("pieces(%q) codes = %q, want %q", c.in, codes, c.codes)
		}
	}
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

const enMain = "\"lang\"\n{\n\t\"Language\" \"english\"\n\t\"Tokens\"\n\t{\n" +
	"\t\t\"hero\" \"Say \\\"hi\\\" <b>now</b>\"\n" +
	"\t\t\"empty\" \"\"\n" +
	"\t\t\"only_en\" \"Only English\"\n" +
	"\t}\n}\n"

const ruMain = "\"lang\"\n{\n\t\"Language\" \"russian\"\n\t\"Tokens\"\n\t{\n" +
	"\t\t\"hero\" \"Скажи \\\"привет\\\" <b>сейчас</b>\"\n" +
	"\t\t\"only_ru\" \"Лишний\"\n" +
	"\t}\n}\n"

func TestBuildFiles(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "en", "citadel_main", "citadel_main_english.txt"), enMain)
	writeFile(t, filepath.Join(root, "ru", "citadel_main", "citadel_main_russian.txt"), ruMain)
	writeFile(t, filepath.Join(root, "en", "citadel_vdata", "accolades", "accolades_english.txt"),
		"\"accolades.vdata\"\n{\n\t\"acc\" \"Gunslinger\"\n}\n")
	writeFile(t, filepath.Join(root, "en", "closecaption_english.txt"), enMain)

	// Reference: official translation as final target, unit order = English.
	files, st, err := buildFiles(root, "en", "ru")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].name != "accolades" || files[1].name != "citadel_main" {
		t.Fatalf("files = %+v", files)
	}
	m := files[1].x
	if m.SourceLang != "en" || m.TargetLang != "ru" || !m.LooseTargetCodes {
		t.Errorf("header = %+v", m)
	}
	if len(m.Units) != 2 || m.Units[0].ID != "hero" || m.Units[1].ID != "only_en" {
		t.Fatalf("units = %+v", m.Units)
	}
	hero := m.Units[0]
	if xliff.Plain(hero.Source) != `Say "hi" <b>now</b>` || xliff.Plain(hero.Target) != `Скажи "привет" <b>сейчас</b>` ||
		hero.State != "final" || hero.Note != "hero" {
		t.Errorf("hero = %+v", hero)
	}
	if m.Units[1].Target != nil {
		t.Errorf("unit without a reference got a target: %+v", m.Units[1])
	}
	if files[0].x.Units[0].Target != nil {
		t.Errorf("group missing in the reference got a target")
	}
	if st.units != 3 || st.targets != 1 || st.missingGroups != 1 {
		t.Errorf("stats = %+v", st)
	}

	// Target language with no files: untranslated units only.
	files, st, err = buildFiles(root, "en", "be")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[1].x.TargetLang != "be" || files[1].x.LooseTargetCodes || st.targets != 0 {
		t.Fatalf("be files = %+v stats %+v", files, st)
	}
	for _, u := range files[1].x.Units {
		if u.Target != nil {
			t.Errorf("be unit has a target: %+v", u)
		}
	}
}

func TestBuildFilesUnknownLanguage(t *testing.T) {
	if _, _, err := buildFiles(t.TempDir(), "en", "xx"); err == nil {
		t.Error("unknown language accepted")
	}
}
