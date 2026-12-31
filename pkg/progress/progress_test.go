package progress_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestPhaseUpdates(t *testing.T) {
	for _, total := range []int{2, 0} {
		var got []progress.Update
		ctx := progress.WithObserver(t.Context(), func(u progress.Update) { got = append(got, u) })
		phase := progress.Start(ctx, progress.Extract, "en", progress.Files, total)
		phase.Advance()
		phase.Advance()
		phase.Finish()

		first := progress.Update{Phase: progress.Extract, Detail: "en", Total: int64(total), Unit: progress.Files}
		second, third, last := first, first, first
		second.Completed = 1
		third.Completed = 2
		last.Completed, last.Done = 2, true
		if want := []progress.Update{first, second, third, last}; !reflect.DeepEqual(got, want) {
			t.Fatalf("total %d: updates = %+v; want %+v", total, got, want)
		}
	}
}

func TestFailedStepDoesNotAdvance(t *testing.T) {
	var got []progress.Update
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) { got = append(got, u) })
	phase := progress.Start(ctx, progress.Convert, "", progress.Files, 2)
	if err := phase.Step(nil); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("conversion failed")
	if err := phase.Step(failure); err != failure {
		t.Fatalf("Step returned %v; want %v", err, failure)
	}
	if len(got) != 2 || got[1].Completed != 1 || got[1].Done {
		t.Fatalf("unexpected progress after failure: %+v", got)
	}
}

func TestUnobservedPhase(t *testing.T) {
	phase := progress.Start(context.Background(), progress.Package, "", progress.Files, 1)
	phase.Advance()
	phase.Finish()
}
