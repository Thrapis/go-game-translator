// Command steamdepot lists or downloads selected files from Steam depots
// anonymously or with Steam Guard sign-in. A file list contains one exact depot path
// per line. Run from the project root to stage downloads under its temp folder.
//
//	steamdepot -app <id> -depot <id> [-qr] [-manifest <id>]
//	steamdepot -app <id> -depot <id> [-qr] [-manifest <id>] -filelist <path> [-out <parent>]
//	steamdepot [-qr|-remember] -job "app:depot[:manifest][=filelist]" -job "app:depot[:manifest][=filelist]"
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
	"strconv"
	"strings"
	"time"

	depotcredentials "github.com/Thrapis/go-game-translator/internal/steamdepot"
	"github.com/Thrapis/go-game-translator/internal/steamdepot/terminalqr"
	"github.com/Thrapis/go-game-translator/pkg/steamdepot"
)

type depotJob struct {
	appID, depotID uint32
	manifestID     uint64
	listPath       string
	paths          []string
}

func main() {
	app := flag.Uint("app", 0, "Steam app ID that owns the depot (single-depot mode)")
	depot := flag.Uint("depot", 0, "Steam depot ID (single-depot mode)")
	manifest := flag.Uint64("manifest", 0, "manifest ID (default: current public manifest)")
	qr := flag.Bool("qr", false, "sign in using the Steam mobile app")
	remember := flag.Bool("remember", false, "reuse or save a Steam Guard login in Windows Credential Manager")
	forget := flag.Bool("forget-login", false, "remove the Steam login saved by this tool")
	filelist := flag.String("filelist", "", "file containing exact depot paths, one per line (omit to list files)")
	out := flag.String("out", "", "existing parent directory for downloads (default: ./temp, created as needed)")
	var jobs []depotJob
	flag.Func("job", "repeatable app:depot[:manifest][=filelist] (instead of -app and -depot)", func(value string) error {
		job, err := parseJob(value)
		if err == nil {
			jobs = append(jobs, job)
		}
		return err
	})
	flag.Parse()
	if flag.NArg() != 0 || (*forget && flag.NFlag() != 1) {
		flag.Usage()
		os.Exit(2)
	}
	if *forget {
		if err := depotcredentials.ForgetQRLogin(); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(jobs) == 0 {
		if *app == 0 || *app > math.MaxUint32 || *depot == 0 || *depot > math.MaxUint32 {
			flag.Usage()
			os.Exit(2)
		}
		jobs = append(jobs, depotJob{appID: uint32(*app), depotID: uint32(*depot), manifestID: *manifest, listPath: *filelist})
	} else if *app != 0 || *depot != 0 || *manifest != 0 || *filelist != "" {
		fmt.Fprintln(os.Stderr, "-job cannot be combined with -app, -depot, -manifest, or -filelist")
		os.Exit(2)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, jobs, *out, *qr, *remember); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func parseJob(value string) (depotJob, error) {
	ids, list, hasList := strings.Cut(value, "=")
	parts := strings.Split(ids, ":")
	if len(parts) < 2 || len(parts) > 3 || (hasList && list == "") {
		return depotJob{}, errors.New("expected app:depot[:manifest][=filelist]")
	}
	app, appErr := strconv.ParseUint(parts[0], 10, 32)
	depot, depotErr := strconv.ParseUint(parts[1], 10, 32)
	if appErr != nil || depotErr != nil || app == 0 || depot == 0 {
		return depotJob{}, errors.New("app and depot must be positive 32-bit IDs")
	}
	job := depotJob{appID: uint32(app), depotID: uint32(depot), listPath: list}
	if len(parts) == 3 {
		manifest, err := strconv.ParseUint(parts[2], 10, 64)
		if err != nil {
			return depotJob{}, errors.New("invalid manifest ID")
		}
		job.manifestID = manifest
	}
	return job, nil
}

func run(ctx context.Context, jobs []depotJob, parent string, qr, remember bool) error {
	downloads := false
	for i := range jobs {
		job := &jobs[i]
		if job.listPath == "" {
			continue
		}
		downloads = true
		list, err := os.Open(job.listPath)
		if err != nil {
			return err
		}
		job.paths, err = readFileList(list)
		_ = list.Close()
		if err != nil {
			return fmt.Errorf("read %s: %w", job.listPath, err)
		}
	}
	if downloads {
		var err error
		parent, err = downloadParent(parent)
		if err != nil {
			return err
		}
	}
	client := &http.Client{Timeout: 45 * time.Second}
	open := func(ctx context.Context, appID, depotID uint32, manifestID uint64) (*steamdepot.Depot, error) {
		return steamdepot.OpenAnonymous(ctx, client, appID, depotID, manifestID)
	}
	if qr || remember {
		login, err := steamdepot.NewQRLogin(client, func(challenge string) error {
			return terminalqr.Show(os.Stderr, challenge)
		}, remember)
		if err != nil {
			return err
		}
		defer login.Close()
		open = login.Open
	}
	for _, job := range jobs {
		depot, err := open(ctx, job.appID, job.depotID, job.manifestID)
		if err == nil {
			fmt.Fprintf(os.Stderr, "Steam manifest %d (app %d, depot %d)\n", depot.ManifestID(), job.appID, job.depotID)
			err = outputDepot(ctx, depot, parent, job.paths)
		}
		if err != nil {
			return fmt.Errorf("app %d depot %d: %w", job.appID, job.depotID, err)
		}
	}
	return nil
}

func outputDepot(ctx context.Context, depot *steamdepot.Depot, parent string, paths []string) error {
	if len(paths) == 0 {
		for _, file := range depot.Files() {
			if _, err := fmt.Printf("%d\t%s\n", file.Size, file.Path); err != nil {
				return err
			}
		}
		return nil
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
