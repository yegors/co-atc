package comms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
)

// Speech is an OpenAI-compatible service: OpenAI itself, or a local server
// such as whisper.cpp or speaches.
type Speech struct {
	URL, Key, Model, Language, Prompt string
}

// ErrRejected means the service refused the account or the settings, so
// trying again will not help.
var ErrRejected = errors.New("transcription service refused the request")

var web = &http.Client{}

// Transcribe sends one recording. Only sound with speech in it is ever sent,
// so silence costs nothing.
func (s Speech) Transcribe(ctx context.Context, wav []byte) (string, error) {
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	f, _ := w.CreateFormFile("file", "radio.wav")
	_, _ = f.Write(wav)
	for k, v := range map[string]string{"model": s.Model, "language": s.Language, "prompt": s.Prompt, "response_format": "json"} {
		if v != "" {
			_ = w.WriteField(k, v)
		}
	}
	_ = w.Close()
	q, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(s.URL, "/")+"/audio/transcriptions", &body)
	if err != nil {
		return "", err
	}
	q.Header.Set("Content-Type", w.FormDataContentType())
	if s.Key != "" {
		q.Header.Set("Authorization", "Bearer "+s.Key)
	}
	res, err := web.Do(q)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		err := fmt.Errorf("%s: %s", res.Status, e.Error.Message)
		if res.StatusCode == 401 || res.StatusCode == 403 || res.StatusCode == 404 {
			return "", fmt.Errorf("%w: %w", ErrRejected, err)
		}
		return "", err
	}
	var v struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", err
	}
	return strings.TrimSpace(v.Text), nil
}
