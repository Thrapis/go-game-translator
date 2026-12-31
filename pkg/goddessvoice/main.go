// Package goddessvoice prepares and optionally generates Belarusian voice lines.
package goddessvoice

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Thrapis/go-game-translator/internal/xliff"
	"github.com/Thrapis/go-game-translator/pkg/progress"
)

const defaultModel = "elevenlabs/eleven-v4-turbo"
const speechURL = "https://api.nano-gpt.com/api/v1/audio/speech"
const trailingCue = "[slowly trailing off, drawing out the last syllable]"

var safeName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var trailingEllipsis = regexp.MustCompile(`(?:…|\.{3})[»”"')\]]*$`)
var speechTag = regexp.MustCompile(`\[[^\[\]\r\n]+\]`)

// Main runs the standalone goddessvoice CLI and may exit the process.
func Main() {
	xlf := flag.String("xliff", "", "English–Belarusian XLIFF file")
	wavs := flag.String("originals", "", "directory of original WAV files")
	out := flag.String("out", "", "directory for generated MP3s and records")
	keys := flag.String("keys", "", "comma-separated localization keys (default: all matching keys)")
	voices := flag.String("voices", "Charlotte", "comma-separated NanoGPT voice names or IDs")
	model := flag.String("model", defaultModel, "NanoGPT speech model")
	cues := flag.String("cues", "", "JSON map of keys to cue strings, {before, cue}, or {input}")
	keyFile := flag.String("key-file", "nanogpt-key-do-not-read.txt", "API key file (read only for generation)")
	live := flag.Bool("generate", false, "send paid requests; default is dry run")
	flag.Parse()
	if *xlf == "" || *wavs == "" || *out == "" || *model == "" || flag.NArg() != 0 {
		flag.Usage()
		os.Exit(2)
	}
	if err := Prepare(Options{
		XLIFF: *xlf, Originals: *wavs, Output: *out, Keys: *keys, Voices: *voices,
		Model: *model, Cues: *cues, KeyFile: *keyFile, Generate: *live,
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// Options selects the input files, voice and output. Keys and Voices are
// comma-separated. Generate explicitly opts in to paid requests.
type Options struct {
	XLIFF, Originals, Output, Keys, Voices, Model, Cues, KeyFile string
	Generate                                                     bool
}

// Prepare plans voice takes or generates them when explicitly enabled.
func Prepare(opts Options) error {
	return PrepareContext(context.Background(), opts)
}

// PrepareContext is Prepare with optional progress reporting.
func PrepareContext(ctx context.Context, opts Options) error {
	if opts.XLIFF == "" || opts.Originals == "" || opts.Output == "" {
		return fmt.Errorf("voice preparation requires XLIFF, originals and output")
	}
	if opts.Model == "" {
		opts.Model = defaultModel
	}
	if opts.Voices == "" {
		opts.Voices = "Charlotte"
	}
	return run(ctx, opts.XLIFF, opts.Originals, opts.Output, opts.Keys, opts.Voices, opts.Model, opts.Cues, opts.KeyFile, opts.Generate)
}

func run(ctx context.Context, xlf, wavs, out, keys, voices, model, cueFile, keyFile string, live bool) error {
	f, err := os.Open(xlf)
	if err != nil {
		return err
	}
	doc, problems, err := xliff.Read(f)
	f.Close()
	if err != nil {
		return err
	}
	if doc.SourceLang != "en" || doc.TargetLang != "be" || len(problems) != 0 {
		return fmt.Errorf("expected valid en–be XLIFF (%d inline-code problems)", len(problems))
	}
	entries, err := os.ReadDir(wavs)
	if err != nil {
		return err
	}
	unitKeys := make(map[string]bool, len(doc.Units))
	for _, unit := range doc.Units {
		unitKeys[path.Base(unit.ID)] = true
	}
	originals := make(map[string]string)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".wav") {
			stem := strings.TrimSuffix(entry.Name(), ".wav")
			key := stem
			if !unitKeys[key] {
				key = strings.TrimSuffix(stem, "_VOICE")
			}
			if prior, exists := originals[key]; exists && prior != stem {
				return fmt.Errorf("ambiguous original WAV for %s", key)
			}
			originals[key] = stem
		}
	}
	selected := splitList(keys)
	voiceList := splitList(voices)
	if len(voiceList) == 0 {
		return fmt.Errorf("specify at least one voice")
	}
	for _, voice := range voiceList {
		if !safeName.MatchString(voice) {
			return fmt.Errorf("invalid voice name or ID %q", voice)
		}
	}
	var cues map[string]json.RawMessage
	if cueFile != "" {
		data, err := os.ReadFile(cueFile)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &cues); err != nil {
			return fmt.Errorf("parse cues: %w", err)
		}
	}
	var jobs []generation
	found := make(map[string]bool)
	skipped := 0
	for _, unit := range doc.Units {
		key := path.Base(unit.ID)
		stem := originals[key]
		if stem == "" || len(selected) != 0 && !slices.Contains(selected, key) {
			continue
		}
		if found[key] || !safeName.MatchString(stem) {
			return fmt.Errorf("duplicate or invalid voiced key %q", key)
		}
		found[key] = true
		text := xliff.Plain(unit.Target)
		if strings.TrimSpace(text) == "" || slices.ContainsFunc(unit.Target, func(p xliff.Piece) bool { return p.Code }) {
			skipped++
			continue
		}
		elevenV4 := model == defaultModel || model == "elevenlabs/eleven-v4"
		input, err := prepareSpeech(text, cues[key], elevenV4)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
		for _, voice := range voiceList {
			jobs = append(jobs, generation{Unit: unit.ID, Original: stem, Text: text,
				Request: speechRequest{Model: model, Voice: voice, Input: input, Format: "mp3"}})
		}
	}
	for _, key := range selected {
		if !found[key] {
			return fmt.Errorf("no XLIFF unit with matching WAV for %q", key)
		}
	}
	var pending []generation
	characters := 0
	cache := progress.Start(ctx, progress.Verify, "voice cache", progress.Entries, len(jobs))
	for _, job := range jobs {
		record, audio := job.files(out)
		if !reusable(job, record, audio) {
			pending = append(pending, job)
			characters += utf8.RuneCountInString(job.Request.Input)
			if !live && len(selected) != 0 {
				fmt.Printf("%s / %s: %q\n", job.Original, job.Request.Voice, job.Request.Input)
			}
		}
		cache.Advance()
	}
	cache.Finish()
	fmt.Printf("%d to generate (%d input characters), %d reusable, %d skipped (empty translation or inline codes)\n",
		len(pending), characters, len(jobs)-len(pending), skipped)
	if !live || len(pending) == 0 {
		return nil
	}
	if err := os.MkdirAll(out, 0755); err != nil {
		return err
	}
	lock := filepath.Join(out, ".goddessvoice.lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		return fmt.Errorf("lock output directory: %w", err)
	}
	defer os.Remove(lock)
	data, err := os.ReadFile(keyFile)
	if err != nil {
		return fmt.Errorf("open NanoGPT key file: %w", err)
	}
	key := strings.TrimSpace(strings.TrimPrefix(string(data), "\ufeff"))
	if key == "" || strings.ContainsAny(key, " \t\r\n") {
		return errors.New("NanoGPT key file must contain one nonempty key")
	}
	client := &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	phase := progress.Start(ctx, progress.Generate, "voice", progress.Entries, len(pending))
	for _, job := range pending {
		record, audio := job.files(out)
		if reusable(job, record, audio) {
			phase.Advance()
			continue
		}
		if err := os.MkdirAll(filepath.Dir(audio), 0755); err != nil {
			return err
		}
		if err := generate(client, speechURL, key, job, record, audio); err != nil {
			return fmt.Errorf("%s / %s: %w", job.Original, job.Request.Voice, err)
		}
		fmt.Println(audio)
		phase.Advance()
	}
	phase.Finish()
	return nil
}

func prepareSpeech(text string, raw json.RawMessage, elevenV4 bool) (string, error) {
	var manual struct {
		Input *string `json:"input"`
	}
	if json.Unmarshal(raw, &manual) == nil && manual.Input != nil {
		input := strings.TrimSpace(*manual.Input)
		plain := strings.ReplaceAll(speechTag.ReplaceAllString(input, ""), "\u0301", "")
		if input == "" || !slices.Equal(strings.Fields(plain), strings.Fields(text)) {
			return "", errors.New("manual speech input must match the current subtitle apart from tags and stress marks")
		}
		return input, nil
	}

	input := strings.TrimSpace(text)
	if len(raw) != 0 || elevenV4 {
		var err error
		input, err = speechInput(text, raw)
		if err != nil {
			return "", err
		}
	}
	input = addBelarusianStress(input)
	if elevenV4 {
		input = addBelarusianPronunciation(input)
	}
	return input, nil
}

func speechInput(text string, raw json.RawMessage) (string, error) {
	text = strings.TrimSpace(text)
	if len(raw) == 0 {
		match := trailingEllipsis.FindStringIndex(text)
		if match == nil {
			return text, nil
		}
		before := text[:match[0]]
		phrase := before
		if i := strings.LastIndexAny(before, ".!?…;\n"); i >= 0 {
			_, width := utf8.DecodeRuneInString(before[i:])
			phrase = before[i+width:]
		}
		spoken := strings.TrimLeft(phrase, " \t\r«“\"'(")
		if spoken == "" {
			return text, nil
		}
		at := len(before) - len(spoken)
		return text[:at] + trailingCue + " " + text[at:], nil
	}
	var prefix string
	if json.Unmarshal(raw, &prefix) == nil {
		return strings.TrimSpace(strings.TrimSpace(prefix) + " " + text), nil
	}
	var inline struct {
		Before string `json:"before"`
		Cue    string `json:"cue"`
	}
	if err := json.Unmarshal(raw, &inline); err != nil {
		return "", fmt.Errorf("invalid delivery cue: %w", err)
	}
	inline.Cue = strings.TrimSpace(inline.Cue)
	if inline.Cue == "" || inline.Before == "" || strings.Count(text, inline.Before) != 1 {
		return "", fmt.Errorf("delivery cue must be nonempty and its anchor must match once")
	}
	return strings.Replace(text, inline.Before, inline.Cue+" "+inline.Before, 1), nil
}

func splitList(value string) []string {
	var out []string
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}
