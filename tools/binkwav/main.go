// Command binkwav converts extracted Unreal Bink Audio asset pairs to PCM WAV.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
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
	if err := convertDirectory(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func convertDirectory(in, out string) error {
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
		if err := os.WriteFile(filepath.Join(out, name+".wav"), wav, 0644); err != nil {
			return err
		}
	}
	fmt.Printf("Converted %d clips to %s\n", len(names), out)
	return nil
}
