package steamdepot

import (
	"context"
	"errors"
	"testing"
)

func TestQRLoginReusesApprovalAndReplacesRejectedCache(t *testing.T) {
	var approvals, saves, opens int
	login := QRLogin{
		account: steamAccount{name: "cached", refresh: []byte("fixture")},
		cached:  true,
		approve: func(context.Context) (steamAccount, error) {
			approvals++
			return steamAccount{name: "approved", refresh: []byte("new fixture")}, nil
		},
		save: func(account steamAccount) error {
			saves++
			if account.name != "approved" {
				t.Fatal("attempted to save the rejected login")
			}
			return nil
		},
	}
	defer login.Close()
	open := func(account steamAccount) (*Depot, error) {
		opens++
		if account.name == "cached" {
			return nil, steamLogonError{result: 27}
		}
		return &Depot{}, nil
	}
	for range 2 {
		if _, err := login.open(context.Background(), open); err != nil {
			t.Fatal(err)
		}
	}
	if approvals != 1 || saves != 1 || opens != 3 {
		t.Fatalf("approvals=%d saves=%d opens=%d, want 1, 1, 3", approvals, saves, opens)
	}
}

func TestQRLoginKeepsCacheOnUnrelatedError(t *testing.T) {
	login := QRLogin{
		account: steamAccount{name: "cached", refresh: []byte("fixture")},
		cached:  true,
		approve: func(context.Context) (steamAccount, error) {
			t.Fatal("unexpected QR approval")
			return steamAccount{}, nil
		},
	}
	defer login.Close()
	want := errors.New("depot unavailable")
	if _, err := login.open(context.Background(), func(steamAccount) (*Depot, error) {
		return nil, want
	}); !errors.Is(err, want) {
		t.Fatalf("open error = %v, want %v", err, want)
	}
}
