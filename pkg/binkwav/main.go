// Package binkwav converts extracted Unreal Bink Audio asset pairs to PCM WAV.
package binkwav

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// Main runs the standalone binkwav CLI and may exit the process.
func Main() {
	if len(os.Args) > 1 && os.Args[1] == "cook" {
		if err := cookCommand(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	in := flag.String("in", "", "directory of .uasset/.ubulk pairs")
	out := flag.String("out", "", "new output directory for WAV files")
	flag.Parse()
	if *in == "" || *out == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := Convert(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Convert decodes the Unreal Bink asset pairs in in into a new WAV directory.
func Convert(in, out string) error {
	return ConvertContext(context.Background(), in, out)
}

// ConvertContext is Convert with optional progress reporting.
func ConvertContext(ctx context.Context, in, out string) error {
	entries, err := os.ReadDir(in)
	if err != nil {
		return err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".uasset") {
			names = append(names, strings.TrimSuffix(entry.Name(), ".uasset"))
		}
	}
	if len(names) == 0 {
		return fmt.Errorf("%s: no .uasset files", in)
	}
	if err := os.Mkdir(out, 0755); err != nil {
		return err
	}
	phase := progress.Start(ctx, progress.Convert, "WAV", progress.Entries, len(names))
	for _, name := range names {
		asset, err := os.ReadFile(filepath.Join(in, name+".uasset"))
		if err != nil {
			return err
		}
		bulk, err := os.ReadFile(filepath.Join(in, name+".ubulk"))
		if err != nil {
			return err
		}
		wav, err := convert(asset, bulk)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := phase.Step(os.WriteFile(filepath.Join(out, name+".wav"), wav, 0644)); err != nil {
			return err
		}
	}
	phase.Finish()
	fmt.Printf("Converted %d clips to %s\n", len(names), out)
	return nil
}
