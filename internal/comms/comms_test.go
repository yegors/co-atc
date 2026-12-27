package comms

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranscribe(t *testing.T) {
	code := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/audio/transcriptions" || r.Header.Get("Authorization") != "Bearer k" || r.FormValue("model") != "m" {
			t.Errorf("request %s %v", r.URL, r.Form)
		}
		f, _, err := r.FormFile("file")
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(f)
		if len(b) != 44+640 || string(b[:4]) != "RIFF" {
			t.Errorf("%d bytes of sound", len(b))
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, map[int]string{200: `{"text":" Cleared to land. "}`, 401: `{"error":{"message":"bad key"}}`, 500: `oops`}[code])
	}))
	defer srv.Close()
	s := Speech{URL: srv.URL + "/v1/", Key: "k", Model: "m"}
	wav := WAV(make([]int16, 320))
	if text, err := s.Transcribe(context.Background(), wav); err != nil || text != "Cleared to land." {
		t.Errorf("%q %v", text, err)
	}
	code = 401
	if _, err := s.Transcribe(context.Background(), wav); !errors.Is(err, ErrRejected) || !strings.Contains(err.Error(), "bad key") {
		t.Error(err)
	}
	code = 500
	if _, err := s.Transcribe(context.Background(), wav); err == nil || errors.Is(err, ErrRejected) {
		t.Error("a server fault is temporary: ", err)
	}
}
