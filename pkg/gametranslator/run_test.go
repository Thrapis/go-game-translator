package gametranslator_test

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Thrapis/go-game-translator/pkg/gametranslator"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

func TestRunConfiguredGameInProcess(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("to") != "be" {
			t.Errorf("unexpected translation query: %s", r.URL.RawQuery)
		}
		_, _ = io.WriteString(w, "Blade")
	}))
	defer server.Close()
	host, port, err := net.SplitHostPort(server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	src, dst := filepath.Join(root, "en"), filepath.Join(root, "be")
	if err := os.Mkdir(src, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "text.txt"), []byte("key=Sword\n"), 0644); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(root, "config.yaml")
	yaml := fmt.Sprintf(`game: titanquest
source: {folder: %q}
destination: {folder: %q}
language: {source: en, target: be}
translators: [lingvanex]
lingvanex: {address: %q, port: %s}
`, filepath.ToSlash(src), filepath.ToSlash(dst), host, port)
	if err := os.WriteFile(config, []byte(yaml), 0644); err != nil {
		t.Fatal(err)
	}
	job, err := gametranslator.Load(config)
	if err != nil {
		t.Fatal(err)
	}
	var finished bool
	ctx := progress.WithObserver(t.Context(), func(u progress.Update) {
		if u.Phase == progress.Translate && u.Unit == progress.Files && u.Done {
			finished = u.Total == 1 && u.Completed == 1
		}
	})
	if err := job.Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	result, err := os.ReadFile(filepath.Join(dst, "text.txt"))
	if err != nil || strings.TrimSpace(string(result)) != "key=Blade" || !finished {
		t.Fatalf("output = %q, progress finished = %t, error = %v", result, finished, err)
	}
}
