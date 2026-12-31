package steamdepot_test

import (
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

func TestPublicFileFingerprint(t *testing.T) {
	var depot steamdepot.Depot
	if got, err := depot.FileFingerprint("missing.txt"); err == nil || got != "" {
		t.Fatalf("FileFingerprint on a depot with no manifest files = %q, %v; want an empty fingerprint and an error", got, err)
	}
}
