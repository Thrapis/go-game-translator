package steamdepot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestSteamQRApproval(t *testing.T) {
	first := "https://s.team/q/1/123456"
	second := "https://s.team/q/1/654321"
	requestID := []byte{10, 20, 30}
	polls := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.ParseMultipartForm(1<<20) != nil {
			t.Error("expected a Steam multipart POST")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		request, err := base64.StdEncoding.DecodeString(r.FormValue("input_protobuf_encoded"))
		if err != nil || len(request) == 0 {
			t.Error("expected a protobuf request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("X-EResult", "1")
		switch r.URL.Path {
		case "/BeginAuthSessionViaQR/v1/":
			data := appendNumber(nil, 1, 100)
			data = appendBytes(data, 2, []byte(first))
			data = appendBytes(data, 3, requestID)
			data = binary.LittleEndian.AppendUint32(append(data, 4<<3|5), math.Float32bits(1))
			_, _ = w.Write(data)
		case "/PollAuthSessionStatus/v1/":
			wantID := uint64(100)
			if polls > 0 {
				wantID = 200
			}
			want := appendBytes(appendNumber(nil, 1, wantID), 2, requestID)
			if !bytes.Equal(request, want) {
				t.Error("incorrect poll request")
			}
			polls++
			if polls == 1 {
				_, _ = w.Write(appendBytes(appendNumber(nil, 1, 200), 2, []byte(second)))
				return
			}
			_, _ = w.Write(appendBytes(appendBytes(nil, 3, []byte("fixture-token")), 6, []byte("fixture-account")))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	auth := qrAuth{client: server.Client(), baseURL: server.URL}
	var shown []string
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	account, err := auth.approve(ctx, func(challenge string) error {
		shown = append(shown, challenge)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if account.name != "fixture-account" || string(account.refresh) != "fixture-token" ||
		!reflect.DeepEqual(shown, []string{first, second}) {
		t.Fatal("authentication did not wait for approval and update the displayed challenge")
	}
}

func TestSteamQRChallengeLive(t *testing.T) {
	if os.Getenv("STEAMDEPOT_LIVE_TEST") != "1" {
		t.Skip("set STEAMDEPOT_LIVE_TEST=1 to request a Steam QR challenge without approving it")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	auth := qrAuth{client: http.DefaultClient, baseURL: steamAuthURL}
	session, err := auth.begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := displaySteamChallenge(session.challenge, func(string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if len(session.challenge) > 78 {
		t.Fatalf("Steam challenge exceeds the terminal QR capacity: %d bytes", len(session.challenge))
	}
	timer := time.NewTimer(session.interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	case <-timer.C:
	}
	request := appendBytes(appendNumber(nil, 1, session.clientID), 2, session.requestID)
	response, err := auth.call(ctx, "PollAuthSessionStatus", request)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(response)
	if err := walkFields(response, func(tag, _ uint64, b []byte) error {
		if tag == 3<<3|2 && len(b) != 0 {
			t.Error("Steam approved a sign-in without user interaction")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
