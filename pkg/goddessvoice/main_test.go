package goddessvoice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBelarusianStress(t *testing.T) {
	input := "[slowly] ДЭМАН, дэманіцы, глядзіш, прагнала; дэ́ман і недэман. Няма, ма́лага, крыху. Круці! Чакай!"
	want := "[slowly] ДЭ́МАН, дэмані́цы, глядзі́ш, прагна́ла; дэ́ман і недэман. Няма́, ма́лага, кры́ху. Круці́! Чака́й!"
	if got := addBelarusianStress(input); got != want {
		t.Errorf("got %q; want %q", got, want)
	}
}

func TestBelarusianManualStress(t *testing.T) {
	if got := addBelarusianStress("унутры ўнутры"); got != "унутры́ ўнутры́" {
		t.Fatalf("got %q; want унутры́ ўнутры́", got)
	}
	if got := addBelarusianStress("пітвом вада"); got != "пітво́м вада́" {
		t.Fatalf("got %q; want пітво́м вада́", got)
	}
	if got := addBelarusianStress("прымі думка дарэмна вернешся проста"); got != "прымі́ ду́мка дарэ́мна ве́рнешся про́ста" {
		t.Fatalf("got %q; want прымі́ ду́мка дарэ́мна ве́рнешся про́ста", got)
	}
	if got := addBelarusianStress("грашыць адамкнуць замкнуць загубі сніліся"); got != "грашы́ць адамкну́ць замкну́ць загубі́ сні́ліся" {
		t.Fatalf("got %q; want грашы́ць адамкну́ць замкну́ць загубі́ сні́ліся", got)
	}
	if got := addBelarusianStress("да смаку весялосць рабі запі прыхавала"); got != "да сма́ку весяло́сць рабі́ запі́ прыхава́ла" {
		t.Fatalf("got %q; want да сма́ку весяло́сць рабі́ запі́ прыхава́ла", got)
	}
	if got := addBelarusianStress("напаі добра"); got != "напаі́ до́бра" {
		t.Fatalf("got %q; want напаі́ до́бра", got)
	}
	infernal := "пякельны пякельная пякельнае пякельныя пякельнага пякельнай пякельных пякельнаму пякельным пякельную пякельнаю пякельнымі"
	stressed := "пяке́льны пяке́льная пяке́льнае пяке́льныя пяке́льнага пяке́льнай пяке́льных пяке́льнаму пяке́льным пяке́льную пяке́льнаю пяке́льнымі"
	if got := addBelarusianStress(infernal); got != stressed {
		t.Fatalf("got %q; want %q", got, stressed)
	}
	input := "табе пякельнае памром памры павесялімся зваліць гарыць цягнуцца працягнуць Любы любая любыя любай любага любых любаму любым любую любаю любымі"
	want := "табе́ пяке́льнае памро́м памры́ павесялі́мся звалі́ць гары́ць цягну́цца праця́гнуць Лю́бы лю́бая лю́быя лю́бай лю́бага лю́бых лю́баму лю́бым лю́бую лю́баю лю́бымі"
	if got := addBelarusianStress(input); got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
}

func TestBelarusianFinalStressCue(t *testing.T) {
	input := addBelarusianStress("Напаі мяне.")
	want := "[stress the final syllable] Напаі́ мяне."
	if got := addBelarusianPronunciation(input); got != want {
		t.Fatalf("got %q; want %q", got, want)
	}
}

func TestBelarusianHardCh(t *testing.T) {
	if got := addBelarusianPronunciation("Ключ."); got != "[pronounce with hard final ch] Ключ." {
		t.Fatalf("got %q; want [pronounce with hard final ch] Ключ.", got)
	}
	input := "Ноч, ноччу і поўнач. Пачнём! Пачынаем! Пычынаем!"
	want := "[pronounce with hard final ch] Ноч, ноччу і поўнач. [pronounce ч hard before н] Пачнём! [pronounce ч hard] Пачынаем! [pronounce ч hard] Пычынаем!"
	if got := addBelarusianPronunciation(input); got != want {
		t.Errorf("got %q; want %q", got, want)
	}
}

func TestInlineCue(t *testing.T) {
	input, err := speechInput("First sentence.\nLast phrase…", json.RawMessage(`{"before":"Last phrase…","cue":"[trailing off]"}`))
	if err != nil || input != "First sentence.\n[trailing off] Last phrase…" {
		t.Fatalf("input = %q, error = %v", input, err)
	}
	if _, err := speechInput("Changed phrase…", json.RawMessage(`{"before":"Last phrase…","cue":"[trailing off]"}`)); err == nil {
		t.Fatal("accepted a stale cue anchor")
	}
}

func TestAutomaticTrailingCue(t *testing.T) {
	for _, tt := range []struct {
		text string
		want string
	}{
		{"First sentence.\nLast phrase…", "First sentence.\n" + trailingCue + " Last phrase…"},
		{"«Last phrase...»", "«" + trailingCue + " Last phrase...»"},
		{"Wait… then go.", "Wait… then go."},
		{"Wait… then go…", "Wait… " + trailingCue + " then go…"},
		{"Last phrase.", "Last phrase."},
	} {
		input, err := speechInput(tt.text, nil)
		if err != nil || input != tt.want {
			t.Errorf("speechInput(%q) = %q, %v; want %q", tt.text, input, err, tt.want)
		}
	}
	input, err := speechInput("Last phrase…", json.RawMessage(`"[hesitantly]"`))
	if err != nil || input != "[hesitantly] Last phrase…" {
		t.Fatalf("manual cue should override automatic cue: %q, %v", input, err)
	}
}

func TestGenerateReportsProviderErrorCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":"voice_not_allowed","message":"private response"}}`))
	}))
	defer server.Close()
	err := generate(server.Client(), server.URL, "test-key", generation{}, "", "")
	if err == nil || err.Error() != "NanoGPT returned HTTP status 403 (voice_not_allowed)" {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenerateAndReuse(t *testing.T) {
	dir := t.TempDir()
	record := filepath.Join(dir, "line.json")
	audio := filepath.Join(dir, "line.mp3")
	job := generation{Unit: "table/line", Text: "Прывітанне", Request: speechRequest{
		Model: defaultModel, Voice: "Charlotte", Input: "<short pause> Прывітанне", Format: "mp3",
	}}
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var got speechRequest
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got != job.Request {
			t.Errorf("request = %+v, error = %v", got, err)
		}
		if r.Header.Get("Authorization") != "Bearer test-key" {
			t.Error("missing authorization")
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ID3fixture"))
	}))
	defer server.Close()
	if err := generate(server.Client(), server.URL, "test-key", job, record, audio); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || !reusable(job, record, audio) {
		t.Fatal("successful generation was not recorded")
	}
	changed := job
	changed.Request.Input = changed.Text
	if reusable(changed, record, audio) {
		t.Fatal("changed delivery cue reused old audio")
	}
	if err := os.Remove(audio); err != nil {
		t.Fatal(err)
	}
	if reusable(job, record, audio) {
		t.Fatal("missing audio was treated as reusable")
	}
}
func TestManualSpeechInput(t *testing.T) {
	raw := json.RawMessage(`{"input":"[softly] Лю́бы…?"}`)
	got, err := prepareSpeech("Любы…?", raw, true)
	if err != nil || got != "[softly] Лю́бы…?" {
		t.Fatalf("manual input: got %q, %v", got, err)
	}
	if _, err := prepareSpeech("Любы!", raw, true); err == nil {
		t.Fatal("accepted manual input after the subtitle changed")
	}
}

func TestEndingVoiceUsesExactSubtitleKey(t *testing.T) {
	dir := t.TempDir()
	xlf := filepath.Join(dir, "text.xlf")
	data := `<xliff version="1.2"><file source-language="en" target-language="be"><body>
<trans-unit id="END_000"><source>Title</source><target>Назва</target></trans-unit>
<trans-unit id="END_000_VOICE"><source>Spoken line</source><target>Рэпліка</target></trans-unit>
<trans-unit id="BATTLE_000"><source>Battle line</source><target>Бой</target></trans-unit>
</body></file></xliff>`
	for name, content := range map[string]string{
		"text.xlf": data, "END_000_VOICE.wav": "", "BATTLE_000_VOICE.wav": "",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Prepare(Options{XLIFF: xlf, Originals: dir, Output: dir, Keys: "END_000_VOICE,BATTLE_000"}); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(Options{XLIFF: xlf, Originals: dir, Output: dir, Keys: "END_000"}); err == nil {
		t.Fatal("matched the ending title to the spoken WAV")
	}
}
