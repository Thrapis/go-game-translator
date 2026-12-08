// Command steamdepot lists or downloads selected files from a Steam depot
// that permits anonymous access. The file list contains one exact depot path
// per line. Run from the project root to stage downloads under its temp folder.
//
//	steamdepot -app <id> -depot <id> [-manifest <id>]
//	steamdepot -app <id> -depot <id> [-manifest <id>] -filelist <path> [-out <parent>]
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/Thrapis/go-game-translator/internal/steamdepot"
)

func main() {
	app := flag.Uint("app", 0, "Steam app ID that owns the depot (required)")
	depot := flag.Uint("depot", 0, "Steam depot ID (required)")
	manifest := flag.Uint64("manifest", 0, "manifest ID (default: current public manifest)")
	filelist := flag.String("filelist", "", "file containing exact depot paths, one per line (omit to list files)")
	out := flag.String("out", "", "existing parent directory for downloads (default: ./temp, created as needed)")
	flag.Parse()
	if *app == 0 || *app > math.MaxUint32 || *depot == 0 || *depot > math.MaxUint32 || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, uint32(*app), uint32(*depot), *manifest, *filelist, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, appID, depotID uint32, manifestID uint64, listPath, parent string) error {
	var paths []string
	if listPath != "" {
		list, err := os.Open(listPath)
		if err != nil {
			return err
		}
		paths, err = readFileList(list)
		_ = list.Close()
		if err != nil {
			return fmt.Errorf("read %s: %w", listPath, err)
		}
	}
	client := &http.Client{Timeout: 45 * time.Second}
	depot, err := steamdepot.OpenAnonymous(ctx, client, appID, depotID, manifestID)
	if err != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Steam manifest %d\n", depot.ManifestID())
	if listPath == "" {
		for _, file := range depot.Files() {
			if _, err := fmt.Printf("%d\t%s\n", file.Size, file.Path); err != nil {
				return err
			}
		}
		return nil
	}
	parent, err = downloadParent(parent)
	if err != nil {
		return err
	}
	dir, err := depot.Download(ctx, parent, paths)
	if err != nil {
		return err
	}
	_, err = fmt.Println(dir)
	return err
}

func downloadParent(parent string) (string, error) {
	if parent != "" {
		return parent, nil
	}
	parent, err := filepath.Abs("temp")
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", fmt.Errorf("create download directory: %w", err)
	}
	return parent, nil
}

func readFileList(reader io.Reader) ([]string, error) {
	scanner := bufio.NewScanner(reader)
	var paths []string
	first := true
	for scanner.Scan() {
		path := scanner.Text()
		if first {
			path = strings.TrimPrefix(path, "\ufeff")
			first = false
		}
		if strings.TrimSpace(path) != "" {
			paths = append(paths, path)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("file list contains no paths")
	}
	return paths, nil
}
