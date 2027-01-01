package unityloc

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestReStoryXLIFFKeepsPathsAndIDsAcrossLanguages(t *testing.T) {
	raw := []byte(`{"Russian":{"UIKey":"Привет"},"English":{"UIKey":""},"EnglishDraft":{"UIKey":"Hello"}}`)
	out := filepath.Join(t.TempDir(), "xliff")
	var done []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) {
		if u.Done {
			done = append(done, u)
		}
	})
	if err := exportReStoryXLIFF(ctx, raw, testDB(), out); err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct{ name, id, target string }{
		{"Localization.xlf", "UIKey", "Hello"}, {"RestoryStory.xlf", "0xA1", "Hi!"},
	} {
		for _, lang := range []string{"en", "be"} {
			path := filepath.Join(out, "xliff-ru-"+lang, file.name)
			data, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(data), `id="`+file.id+`"`) ||
				strings.Contains(string(data), "<target") != (lang == "en") ||
				strings.Contains(string(data), file.target) != (lang == "en") {
				t.Fatalf("%s = %s, %v", path, data, err)
			}
		}
	}
	if len(done) != 4 {
		t.Fatalf("finished phases = %+v", done)
	}
	for _, update := range done {
		if update.Phase != progress.XLIFF || update.Total < 1 || update.Total != update.Completed {
			t.Fatalf("unexpected phase completion %+v", update)
		}
	}
	story := filepath.Join(out, "xliff-ru-be", "RestoryStory.xlf")
	plan, err := PlanUpdate(t.Context(), story, story)
	if err != nil || plan != (UpdatePlan{Units: 2, Pending: 2}) {
		t.Fatalf("dry run = %+v, %v", plan, err)
	}
}

func TestReStoryXLIFFRemovesFailedOutput(t *testing.T) {
	raw := []byte(`{"Russian":{"UIKey":"Привет"}}`)
	out := filepath.Join(t.TempDir(), "xliff")
	if err := exportReStoryXLIFF(t.Context(), raw, testDB(), out); err == nil {
		t.Fatal("expected missing English reference to fail")
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("failed export left output: %v", err)
	}
}
