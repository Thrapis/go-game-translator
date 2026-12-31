package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Thrapis/go-game-translator/pkg/csvsplit"
)

func main() {
	in := flag.String("in", "", "combined dialogue.csv to split (required)")
	out := flag.String("out", "", "output directory (default: <in> without extension)")
	flag.Parse()
	if *in == "" {
		fmt.Fprintln(os.Stderr, "usage: csvsplit -in <dialogue.csv> [-out <dir>]")
		os.Exit(2)
	}
	if err := csvsplit.Split(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
