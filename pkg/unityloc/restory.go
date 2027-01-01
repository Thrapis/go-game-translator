package unityloc

import (
	"context"
	"errors"
	"os"
	"path/filepath"
)

const (
	restoryUIBundle = "data"
	restoryUIAsset  = "Localization"
	restoryUISource = "Russian"
	restoryStoryDB  = "Restory Story"
)

// ExportInstalledXLIFF extracts ReStory's stock UI and dialogue from game.
// It writes Localization.xlf and RestoryStory.xlf in each of xliff-ru-be
// (source-only) and xliff-ru-en (official English reference) under the new out.
func ExportInstalledXLIFF(ctx context.Context, game, out string) error {
	if game == "" || out == "" {
		return errors.New("ReStory export requires a game directory and an output directory")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	aa, _, err := gameAA(game)
	if err != nil {
		return err
	}
	raw, _, err := findTextAsset(ctx, aa, restoryUIBundle, restoryUIAsset)
	if err != nil {
		return err
	}
	_, _, _, _, db, err := locateObject(ctx, aa, restoryStoryDB)
	if err != nil {
		return err
	}
	return exportReStoryXLIFF(ctx, raw, db, out)
}

func exportReStoryXLIFF(ctx context.Context, raw []byte, db map[string]any, out string) (err error) {
	if err := os.MkdirAll(filepath.Dir(out), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(out))
		}
	}()
	for _, lang := range []string{"be", "en"} {
		dir := filepath.Join(out, "xliff-ru-"+lang)
		ui := XLIFFOptions{Input: restoryUIAsset, Output: filepath.Join(dir, "Localization.xlf"),
			Source: restoryUISource, SourceLang: "ru", TargetLang: lang}
		story := StoryOptions{Output: filepath.Join(dir, "RestoryStory.xlf"), Source: "ru", SourceLang: "ru", TargetLang: lang}
		if lang == "en" {
			ui.Targets, ui.State, ui.Loose = "English,EnglishDraft", "final", true
			story.Target, story.State, story.Loose = "en", "final", true
		}
		if err := exportUIXLIFF(ctx, raw, ui); err != nil {
			return err
		}
		if err := exportDialogueXLIFF(ctx, db, story); err != nil {
			return err
		}
	}
	return nil
}
