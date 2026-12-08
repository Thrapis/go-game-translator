package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestDownloadParent(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	override := filepath.Join(root, "custom")
	if got, err := downloadParent(override); err != nil || got != override {
		t.Fatalf("downloadParent(%q) = %q, %v", override, got, err)
	}
	if _, err := os.Stat(override); !os.IsNotExist(err) {
		t.Fatalf("explicit parent should remain untouched, stat error = %v", err)
	}

	got, err := downloadParent("")
	want := filepath.Join(root, "temp")
	if err != nil || got != want {
		t.Fatalf("downloadParent(\"\") = %q, %v; want %q", got, err, want)
	}
	if info, err := os.Stat(got); err != nil || !info.IsDir() {
		t.Fatalf("default parent was not created: %v", err)
	}
}

func TestReadFileList(t *testing.T) {
	paths, err := readFileList(strings.NewReader("\ufeffgame\\localization.vpk\r\n\r\n file with spaces.txt\n"))
	want := []string{`game\localization.vpk`, " file with spaces.txt"}
	if err != nil || !reflect.DeepEqual(paths, want) {
		t.Fatalf("readFileList = %q, %v; want %q", paths, err, want)
	}
	if _, err := readFileList(strings.NewReader("\ufeff\r\n  \n")); err == nil {
		t.Fatal("expected an empty selection to fail")
	}
}
