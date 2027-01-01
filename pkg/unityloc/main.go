// Package unityloc inspects Unity asset bundles and extracts localization
// data from them.
//
//	unityloc list -in "<game>/Restory_Data/StreamingAssets/aa" [-bundle data] [-class 49,114]
//	unityloc dump -in <bundle-or-dir> -bundle <substring> -path-id <id> -out <file.json>
//	unityloc export -in "<game>/Restory_Data/StreamingAssets/aa" -out <raw>
//	unityloc xliff -in <raw>/Localization.json -source Russian -target English -out <file.xlf>
//
// export pulls the "Localization" TextAsset (all languages in one JSON) out of
// the bundles and splits it into one flat <Language>.json per language; xliff
// builds an XLIFF 1.2 file from two of those languages.
//
//	unityloc story-xliff -game "<game root>" -out <dialogue.xlf> [-target en]
//	unityloc xliff-update -prev <translated.xlf> -new <fresh-ru.xlf> -out <updated.xlf>   (run from the repo root)
//	unityloc overlay -ui <Localization.xlf> -dialogue <RestoryStory.xlf> -out <translations.json>
//
// story-xliff exports the dialogue, which lives in the Dialogue System
// database "Restory Story": one XLIFF unit per entry (source = the "ru" field,
// optional target = another language field such as "en"). xliff-update brings a
// translated XLIFF up to date after a game update: translations whose source is
// unchanged are kept, the rest is machine-translated with the local Lingvanex
// server. overlay turns the translated XLIFF files into the translations.json
// that the BepInEx plugin applies at run time.
//
// The game's files are only read.
package unityloc

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Thrapis/go-game-translator/internal/unityfs"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

// Main runs the standalone unityloc CLI and may exit the process.
func Main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "list":
		err = runList(os.Args[2:])
	case "dump":
		err = runDump(os.Args[2:])
	case "export":
		err = runExport(os.Args[2:])
	case "xliff":
		err = runXLIFF(os.Args[2:])
	case "overlay":
		err = runOverlay(os.Args[2:])
	case "xliff-update":
		err = runXLIFFUpdate(os.Args[2:])
	case "story-xliff":
		err = runStoryXLIFF(os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: unityloc list|dump [flags]")
	os.Exit(2)
}

// findBundles returns the .bundle files under in (or in itself if a file)
// whose path contains the filter substring.
func findBundles(ctx context.Context, in, filter string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(in, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(p, ".bundle") && strings.Contains(filepath.Base(p), filter) {
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// objectName returns m_Name for the object kinds that carry one, or "".
func objectName(o *unityfs.Object) string {
	if (o.ClassID != unityfs.ClassTextAsset && o.ClassID != unityfs.ClassMonoBehavior && o.ClassID != 128) || !o.HasTree() || o.Size > 16<<20 {
		return ""
	}
	m, err := o.Read()
	if err != nil {
		return "<" + err.Error() + ">"
	}
	s, _ := m["m_Name"].(string)
	return s
}

func runList(args []string) error {
	fl := flag.NewFlagSet("list", flag.ExitOnError)
	in := fl.String("in", "", "bundle file or folder to scan (required)")
	filter := fl.String("bundle", "", "only bundles whose file name contains this")
	classes := fl.String("class", "", "comma-separated class ids to list (default: summary only)")
	fl.Parse(args)
	if *in == "" {
		fl.Usage()
		os.Exit(2)
	}
	var ids []int32
	for _, c := range strings.Split(*classes, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(c)); err == nil {
			ids = append(ids, int32(n))
		}
	}
	return List(*in, *filter, ids, os.Stdout)
}

// List writes a summary of matching Unity bundles and details for the
// requested class IDs.
func List(in, filter string, classes []int32, out io.Writer) error {
	return ListContext(context.Background(), in, filter, classes, out)
}

// ListContext is List with optional progress counting bundles inspected.
func ListContext(ctx context.Context, in, filter string, classes []int32, out io.Writer) error {
	want := map[int32]bool{}
	for _, id := range classes {
		want[id] = true
	}
	paths, err := findBundles(ctx, in, filter)
	if err != nil {
		return err
	}
	phase := progress.Start(ctx, progress.Verify, "Unity bundles", progress.Files, len(paths))
	for _, p := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := unityfs.Open(p)
		if err != nil {
			if _, err := fmt.Fprintf(out, "%s: %v\n", filepath.Base(p), err); err != nil {
				return err
			}
			phase.Advance()
			continue
		}
		files, err := b.Files()
		if err != nil {
			if _, err := fmt.Fprintf(out, "%s: %v\n", filepath.Base(p), err); err != nil {
				return err
			}
			phase.Advance()
			continue
		}
		counts := map[int32]int{}
		for _, f := range files {
			for _, o := range f.Objects {
				counts[o.ClassID]++
				if want[o.ClassID] {
					if _, err := fmt.Fprintf(out, "%s\t%s\tid=%d\tclass=%d\t%dB\t%s\n", filepath.Base(p), f.Name, o.PathID, o.ClassID, o.Size, objectName(o)); err != nil {
						return err
					}
				}
			}
		}
		if _, err := fmt.Fprintf(out, "%s: unity %s, %d serialized file(s), classes %v\n", filepath.Base(p), b.UnityVersion, len(files), counts); err != nil {
			return err
		}
		phase.Advance()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	phase.Finish()
	return nil
}

func runDump(args []string) error {
	fl := flag.NewFlagSet("dump", flag.ExitOnError)
	in := fl.String("in", "", "bundle file or folder (required)")
	filter := fl.String("bundle", "", "bundle file name contains this")
	id := fl.Int64("path-id", 0, "object path id (required)")
	out := fl.String("out", "", "output .json file (required)")
	fl.Parse(args)
	if *in == "" || *id == 0 || *out == "" {
		fl.Usage()
		os.Exit(2)
	}
	return Dump(*in, *filter, *id, *out)
}

// Dump writes the selected Unity object's fields as JSON.
func Dump(in, filter string, id int64, out string) error {
	return DumpContext(context.Background(), in, filter, id, out)
}

// DumpContext is Dump with optional progress. The bundle search stops at the
// first match, so its total is indeterminate.
func DumpContext(ctx context.Context, in, filter string, id int64, out string) error {
	if in == "" || id == 0 || out == "" {
		return fmt.Errorf("dump requires bundle input, an object path ID and an output path")
	}
	paths, err := findBundles(ctx, in, filter)
	if err != nil {
		return err
	}
	scan := progress.Start(ctx, progress.Extract, "Unity object", progress.Files, 0)
	for i, p := range paths {
		if i > 0 {
			scan.Advance()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		b, err := unityfs.Open(p)
		if err != nil {
			continue
		}
		files, err := b.Files()
		if err != nil {
			continue
		}
		for _, f := range files {
			for _, o := range f.Objects {
				if o.PathID != id {
					continue
				}
				m, err := o.Read()
				if err != nil {
					return err
				}
				data, err := json.MarshalIndent(m, "", "  ")
				if err != nil {
					return err
				}
				scan.Advance()
				scan.Finish()
				if err := ctx.Err(); err != nil {
					return err
				}
				publish := progress.Start(ctx, progress.Publish, "Unity object", progress.Files, 1)
				if err := publish.Step(os.WriteFile(out, data, 0o644)); err != nil {
					return err
				}
				publish.Finish()
				return nil
			}
		}
	}
	if len(paths) > 0 {
		scan.Advance()
	}
	return fmt.Errorf("object %d not found", id)
}
