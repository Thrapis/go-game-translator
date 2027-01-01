// Package progress reports measured work from localization tools. It has no
// dependency on a game, a user interface, or a logging system.
package progress

import "context"

// Phase is a stable machine-readable ID. Detail provides optional context.
type Phase string

const (
	Download  Phase = "download"
	Extract   Phase = "extract"
	Convert   Phase = "convert"
	Translate Phase = "translate"
	Generate  Phase = "generate"
	XLIFF     Phase = "xliff"
	Verify    Phase = "verify"
	Package   Phase = "package"
	Publish   Phase = "publish"
)

// Unit identifies what is being counted. An empty unit is allowed for opaque work.
type Unit string

const (
	Files   Unit = "files"
	Bytes   Unit = "bytes"
	Entries Unit = "entries"
)

// Update is a snapshot of one phase. Counts are cumulative within that phase.
// Total is zero when unknown; a known empty phase can be omitted. Done marks a
// successfully finished phase, not necessarily a successful operation.
type Update struct {
	Phase     Phase
	Detail    string
	Completed int64
	Total     int64
	Unit      Unit
	Done      bool
}

type observerKey struct{}

// WithObserver opts in to progress on operations using the returned context.
// Delivery is synchronous. If the context is shared across concurrent
// operations the observer must be safe to call concurrently. A nil observer
// disables reporting, including an observer inherited from the parent.
func WithObserver(ctx context.Context, observe func(Update)) context.Context {
	return context.WithValue(ctx, observerKey{}, observe)
}

// Tracker reports one phase. Use it from a single goroutine.
type Tracker struct {
	observe func(Update)
	update  Update
}

// Observed reports whether ctx carries an active observer.
func Observed(ctx context.Context) bool {
	observe, _ := ctx.Value(observerKey{}).(func(Update))
	return observe != nil
}

// Start emits an initial zero-work update. Start a new tracker for each phase
// instance, even when reusing the phase ID.
func Start(ctx context.Context, phase Phase, detail string, unit Unit, total int) Tracker {
	return StartCount(ctx, phase, detail, unit, int64(total))
}

// StartCount is Start for counts that can exceed the platform's int range.
func StartCount(ctx context.Context, phase Phase, detail string, unit Unit, total int64) Tracker {
	observe, _ := ctx.Value(observerKey{}).(func(Update))
	if observe == nil {
		return Tracker{}
	}
	update := Update{Phase: phase, Detail: detail, Unit: unit, Total: total}
	observe(update)
	return Tracker{observe: observe, update: update}
}

// Advance records one completed unit of work.
func (t *Tracker) Advance() { t.Add(1) }

// Add records n completed units of work.
func (t *Tracker) Add(n int64) {
	if t.observe != nil {
		t.update.Completed += n
		t.observe(t.update)
	}
}

// Step advances by one only when err is nil, and returns err unchanged.
func (t *Tracker) Step(err error) error {
	if err == nil {
		t.Advance()
	}
	return err
}

// Finish marks a phase successful without changing its counts. Do not call it
// for a failed phase; the operation's error is the authoritative failure signal.
func (t *Tracker) Finish() {
	if t.observe != nil {
		t.update.Done = true
		t.observe(t.update)
	}
}
