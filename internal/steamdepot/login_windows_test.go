package steamdepot

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"testing"
)

func TestWindowsCredentialRoundTrip(t *testing.T) {
	var suffix [16]byte
	rand.Read(suffix[:])
	target := windowsCredentialTarget(fmt.Sprintf("%s/test/%x", steamCredentialTarget, suffix))
	account := steamAccount{name: "fixture", refresh: []byte("not-a-real-steam-token")}
	if err := target.save(account); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := target.remove(); err != nil {
			t.Error(err)
		}
	})
	got, err := target.load()
	if err != nil {
		t.Fatal(err)
	}
	if got.name != account.name || !bytes.Equal(got.refresh, account.refresh) || !got.remember {
		t.Fatal("Credential Manager did not preserve the synthetic login")
	}
	if err := target.remove(); err != nil {
		t.Fatal(err)
	}
	if got, err := target.load(); err != nil || got.name != "" || len(got.refresh) != 0 {
		t.Fatalf("removed credential is still present or unreadable: %v", err)
	}
}
