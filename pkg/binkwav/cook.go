package binkwav

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/Thrapis/go-game-translator/pkg/progress"
	"github.com/hajimehoshi/go-mp3"
)

func readVoiceAudio(audio []byte, ext string, channels int) ([]int16, error) {
	switch ext {
	case ".wav":
		return readVoiceWAV(audio, channels)
	case ".mp3":
		decoder, err := mp3.NewDecoder(bytes.NewBuffer(audio))
		if err != nil {
			return nil, fmt.Errorf("decode MP3: %w", err)
		}
		const maxPCMBytes = 60 * rate * 4
		pcm, err := io.ReadAll(io.LimitReader(decoder, maxPCMBytes+1))
		if err != nil {
			return nil, fmt.Errorf("decode MP3: %w", err)
		}
		if len(pcm) > maxPCMBytes {
			return nil, fmt.Errorf("decoded MP3 exceeds %d bytes", maxPCMBytes)
		}
		// The decoder always emits interleaved stereo PCM, even for mono MP3s.
		return normalizePCM(pcm, decoder.SampleRate(), 2, channels)
	default:
		return nil, fmt.Errorf("unsupported voice audio extension %q", ext)
	}
}

func readVoiceWAV(wav []byte, channels int) ([]int16, error) {
	if len(wav) < 12 || string(wav[:4]) != "RIFF" || string(wav[8:12]) != "WAVE" {
		return nil, fmt.Errorf("expected a PCM WAV")
	}
	var format, audio []byte
	for remaining := wav[12:]; len(remaining) >= 8; {
		size := int(le.Uint32(remaining[4:]))
		if size < 0 || size > len(remaining)-8 {
			return nil, fmt.Errorf("truncated WAV chunk")
		}
		switch string(remaining[:4]) {
		case "fmt ":
			format = remaining[8 : 8+size]
		case "data":
			audio = remaining[8 : 8+size]
		}
		remaining = remaining[min(8+size+size%2, len(remaining)):]
	}
	if len(format) < 16 || le.Uint16(format) != 1 || le.Uint16(format[14:]) != 16 {
		return nil, fmt.Errorf("expected 16-bit integer PCM WAV")
	}
	return normalizePCM(audio, int(le.Uint32(format[4:])), int(le.Uint16(format[2:])), channels)
}

func normalizePCM(audio []byte, inputRate, sourceChannels, channels int) ([]int16, error) {
	if inputRate < 8000 || inputRate > rate || sourceChannels < 1 || sourceChannels > 2 {
		return nil, fmt.Errorf("expected mono or stereo audio at 8–48 kHz")
	}
	stride := sourceChannels * 2
	if len(audio) == 0 || len(audio)%stride != 0 {
		return nil, fmt.Errorf("empty or incomplete PCM audio")
	}
	frames := len(audio) / stride
	outFrames := (int64(frames)*rate + int64(inputRate)/2) / int64(inputRate)
	if outFrames > 60*rate {
		return nil, fmt.Errorf("voice clip exceeds 60 seconds")
	}
	pcm := make([]int16, int(outFrames)*channels)
	for i := range int(outFrames) {
		pos := float64(i) * float64(inputRate) / rate
		a := min(int(pos), frames-1)
		b := min(a+1, frames-1)
		for ch := range channels {
			av := pcmSample(audio[a*stride:], sourceChannels, channels, ch)
			bv := pcmSample(audio[b*stride:], sourceChannels, channels, ch)
			pcm[i*channels+ch] = int16(math.Round(av + (bv-av)*(pos-float64(a))))
		}
	}
	return pcm, nil
}

func pcmSample(data []byte, sourceChannels, channels, ch int) float64 {
	first := float64(int16(le.Uint16(data)))
	if sourceChannels == 1 {
		return first
	}
	second := float64(int16(le.Uint16(data[2:])))
	if channels == 1 {
		return (first + second) / 2
	}
	if ch == 1 {
		return second
	}
	return first
}

func cookCommand(args []string) error {
	flags := flag.NewFlagSet("binkwav cook", flag.ContinueOnError)
	inline := flags.Bool("inline", false, "replace inline PCM in SoundWave templates")
	levelReference := flags.String("level-reference", "", "match each inline clip to the corresponding WAV in this directory")
	in := flags.String("in", "", "directory of replacement MP3 or 16-bit PCM WAV files")
	templates := flags.String("templates", "", "directory of original .uasset templates")
	out := flags.String("out", "", "new output directory for cooked pairs")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *in == "" || *templates == "" || *out == "" || flags.NArg() != 0 {
		return fmt.Errorf("usage: binkwav cook -in <audio-dir> -templates <original-assets> -out <new-directory>")
	}
	return Cook(CookOptions{Input: *in, Templates: *templates, Output: *out, LevelReference: *levelReference, Inline: *inline})
}

// CookOptions selects replacement audio and stock asset templates.
// LevelReference is optional and applies only to inline PCM.
type CookOptions struct {
	Input, Templates, Output, LevelReference string
	Inline                                   bool
}

// Cook writes replacement Unreal audio assets in a new directory.
func Cook(opts CookOptions) error {
	return CookContext(context.Background(), opts)
}

// CookContext is Cook with optional progress reporting.
func CookContext(ctx context.Context, opts CookOptions) error {
	if opts.LevelReference != "" && !opts.Inline {
		return fmt.Errorf("-level-reference requires -inline")
	}
	if opts.Input == "" || opts.Templates == "" || opts.Output == "" {
		return fmt.Errorf("cook requires audio, template and output directories")
	}
	entries, err := os.ReadDir(opts.Input)
	if err != nil {
		return err
	}
	var files []string
	stems := make(map[string]bool)
	for _, entry := range entries {
		name := entry.Name()
		ext := filepath.Ext(name)
		if entry.IsDir() || (ext != ".wav" && ext != ".mp3") {
			continue
		}
		key := strings.ToLower(strings.TrimSuffix(name, ext))
		if stems[key] {
			return fmt.Errorf("multiple audio inputs for %q", key)
		}
		stems[key] = true
		files = append(files, name)
	}
	if len(files) == 0 {
		return fmt.Errorf("%s: no MP3 or WAV files", opts.Input)
	}
	if err := os.Mkdir(opts.Output, 0755); err != nil {
		return err
	}
	cooked := 0
	phase := progress.Start(ctx, progress.Convert, "voice assets", progress.Files, len(files))
	for _, file := range files {
		ext := filepath.Ext(file)
		name := strings.TrimSuffix(file, ext)
		audio, err := os.ReadFile(filepath.Join(opts.Input, file))
		if err != nil {
			return err
		}
		assetName := name + ".uasset"
		template, err := os.ReadFile(filepath.Join(opts.Templates, assetName))
		if err != nil {
			return err
		}
		var asset, bulk []byte
		if opts.Inline {
			var reference []byte
			if opts.LevelReference != "" {
				reference, err = os.ReadFile(filepath.Join(opts.LevelReference, name+".wav"))
				if err != nil {
					return err
				}
			}
			asset, err = cookInlineVoice(template, audio, ext, reference)
		} else {
			asset, bulk, err = cookVoice(template, audio, ext)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if err := os.WriteFile(filepath.Join(opts.Output, assetName), asset, 0644); err != nil {
			return err
		}
		if !opts.Inline {
			if err := os.WriteFile(filepath.Join(opts.Output, name+".ubulk"), bulk, 0644); err != nil {
				return err
			}
		}
		cooked++
		// The alternate kiss line says the same thing but has no subtitle key.
		if opts.Inline && name == "BATTLE_TRICK_PUKEYKISS_000" && !stems[strings.ToLower(name)+"_"] {
			alias := name + "_"
			template, err := os.ReadFile(filepath.Join(opts.Templates, alias+".uasset"))
			if os.IsNotExist(err) {
				phase.Advance()
				continue
			}
			if err != nil {
				return err
			}
			var reference []byte
			if opts.LevelReference != "" {
				reference, err = os.ReadFile(filepath.Join(opts.LevelReference, alias+".wav"))
				if err != nil {
					return err
				}
			}
			asset, err := cookInlineVoice(template, audio, ext, reference)
			if err != nil {
				return fmt.Errorf("%s: %w", alias, err)
			}
			if err := os.WriteFile(filepath.Join(opts.Output, alias+".uasset"), asset, 0644); err != nil {
				return err
			}
			cooked++
		}
		phase.Advance()
	}
	phase.Finish()
	fmt.Printf("Cooked %d voice clips into %s\n", cooked, opts.Output)
	return nil
}
