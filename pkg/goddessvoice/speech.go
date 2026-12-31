package goddessvoice

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

type speechRequest struct {
	Model  string `json:"model"`
	Voice  string `json:"voice"`
	Input  string `json:"input"`
	Format string `json:"response_format"`
}

type generation struct {
	Unit     string        `json:"unit"`
	Original string        `json:"original"`
	Text     string        `json:"belarusian_text"`
	Request  speechRequest `json:"request"`
}

type savedGeneration struct {
	Generation generation `json:"generation"`
	AudioHash  [32]byte   `json:"audio_sha256"`
}

func (g generation) files(out string) (record, audio string) {
	base := filepath.Join(out, g.Request.Voice, g.Original)
	return base + ".json", base + ".mp3"
}

func reusable(job generation, record, audio string) bool {
	data, err := os.ReadFile(record)
	if err != nil {
		return false
	}
	var saved savedGeneration
	if json.Unmarshal(data, &saved) != nil || saved.Generation != job {
		return false
	}
	data, err = os.ReadFile(audio)
	return err == nil && len(data) > 0 && sha256.Sum256(data) == saved.AudioHash
}

func generate(client *http.Client, url, key string, job generation, record, audio string) error {
	body, err := json.Marshal(job.Request)
	if err != nil {
		return err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "audio/mpeg")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Error struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&failure) == nil {
			code := failure.Error.Code
			if len(code) <= 64 && safeName.MatchString(code) && !strings.Contains(code, key) {
				return fmt.Errorf("NanoGPT returned HTTP status %d (%s)", res.StatusCode, code)
			}
		}
		return fmt.Errorf("NanoGPT returned HTTP status %d", res.StatusCode)
	}
	format, _, err := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if err != nil || format != "audio/mpeg" {
		return fmt.Errorf("NanoGPT did not return MP3 audio")
	}
	const maxAudioSize = 32 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, maxAudioSize+1))
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > maxAudioSize {
		return fmt.Errorf("invalid NanoGPT audio size: %d bytes", len(data))
	}
	metadata, err := json.MarshalIndent(savedGeneration{job, sha256.Sum256(data)}, "", "  ")
	if err != nil {
		return err
	}
	if err := writeAtomic(audio, data); err != nil {
		return err
	}
	return writeAtomic(record, append(metadata, '\n'))
}

func writeAtomic(name string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(name), ".goddessvoice-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, writeErr := tmp.Write(data)
	closeErr := tmp.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), name)
}
