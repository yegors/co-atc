// Package assistant is a voice and text conversation about the traffic. It
// sits between a browser and the OpenAI Realtime API, so the API key never
// reaches the browser and the model can look up live data itself.
package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// idle ends the paid connection when nobody has asked anything for a while.
const idle = 3 * time.Minute

type Config struct {
	URL, Key, Model, Voice, Instructions string
	Tools                                []Tool
}

// Tool is something the model may look up.
type Tool struct {
	Name, Description string
	Parameters        map[string]any // JSON schema properties, all optional
	Run               func(args map[string]any) any
}

// Request comes from the browser. Audio is base64, 24 kHz 16-bit mono.
type Request struct {
	Type  string `json:"type"` // text, audio, end, cancel
	Text  string `json:"text,omitempty"`
	Audio string `json:"audio,omitempty"`
}

// Reply goes to the browser: text and audio in pieces, heard (what the user
// said), done, or error.
type Reply struct {
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	Audio string `json:"audio,omitempty"`
}

type object = map[string]any

// Run holds one conversation until ctx ends or requests closes. It connects
// on the first request, and again after an idle pause.
func Run(ctx context.Context, cfg Config, requests <-chan Request, reply func(Reply)) {
	var s *session
	defer func() { s.close() }()
	timer := time.NewTimer(idle)
	defer timer.Stop()
	for {
		var ended <-chan struct{}
		if s != nil {
			ended = s.ended
		}
		select {
		case <-ctx.Done():
			return
		case <-ended:
			s.close()
			s = nil
		case <-timer.C:
			s.close()
			s = nil
		case q, ok := <-requests:
			if !ok {
				return
			}
			timer.Reset(idle)
			if s == nil {
				if q.Type == "cancel" || q.Type == "end" {
					continue
				}
				var err error
				if s, err = connect(ctx, cfg, reply); err != nil {
					s = nil
					reply(Reply{Type: "error", Text: err.Error()})
					continue
				}
			}
			s.request(q)
		}
	}
}

type session struct {
	cfg     Config
	c       *websocket.Conn
	mu      sync.Mutex // one writer at a time
	reply   func(Reply)
	ended   chan struct{}
	spoken  bool // answer with sound, because the question was spoken
	samples int
}

func connect(ctx context.Context, cfg Config, reply func(Reply)) (*session, error) {
	if cfg.Key == "" {
		return nil, errors.New("the assistant needs an API key: add one under Settings, Transcription")
	}
	u, err := url.Parse(strings.TrimRight(cfg.URL, "/") + "/realtime")
	if err != nil {
		return nil, err
	}
	u.Scheme = map[string]string{"http": "ws", "https": "wss"}[u.Scheme]
	u.RawQuery = url.Values{"model": {cfg.Model}}.Encode()
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second, Proxy: http.ProxyFromEnvironment}
	c, res, err := d.DialContext(ctx, u.String(), http.Header{"Authorization": {"Bearer " + cfg.Key}})
	if err != nil {
		if res != nil {
			return nil, fmt.Errorf("the assistant service refused: %s", res.Status)
		}
		return nil, fmt.Errorf("the assistant service cannot be reached: %w", err)
	}
	c.SetReadLimit(16 << 20)
	s := &session{cfg: cfg, c: c, reply: reply, ended: make(chan struct{})}
	tools := []object{}
	for _, t := range cfg.Tools {
		tools = append(tools, object{"type": "function", "name": t.Name, "description": t.Description,
			"parameters": object{"type": "object", "properties": t.Parameters}})
	}
	pcm := object{"type": "audio/pcm", "rate": 24000}
	s.send(object{"type": "session.update", "session": object{
		"type": "realtime", "instructions": cfg.Instructions, "output_modalities": []string{"audio"}, "tools": tools, "tool_choice": "auto",
		"audio": object{
			"input":  object{"format": pcm, "transcription": object{"model": "gpt-4o-mini-transcribe"}, "turn_detection": nil},
			"output": object{"format": pcm, "voice": cfg.Voice},
		}}})
	go s.read()
	return s, nil
}

func (s *session) close() {
	if s != nil {
		s.c.Close()
	}
}

func (s *session) send(v object) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_ = s.c.WriteJSON(v) // a broken connection shows up in read
}

func (s *session) respond() {
	s.mu.Lock()
	kind := "text"
	if s.spoken {
		kind = "audio"
	}
	s.mu.Unlock()
	s.send(object{"type": "response.create", "response": object{"output_modalities": []string{kind}}})
}

func (s *session) request(q Request) {
	switch q.Type {
	case "text":
		if strings.TrimSpace(q.Text) == "" {
			return
		}
		s.mu.Lock()
		s.spoken = false
		s.mu.Unlock()
		s.send(object{"type": "conversation.item.create", "item": object{"type": "message", "role": "user",
			"content": []object{{"type": "input_text", "text": q.Text}}}})
		s.respond()
	case "audio":
		s.samples += len(q.Audio) * 3 / 4 / 2
		s.send(object{"type": "input_audio_buffer.append", "audio": q.Audio})
	case "end":
		long := s.samples > 24000/4
		s.samples = 0
		if !long { // a tap, not a question
			s.send(object{"type": "input_audio_buffer.clear"})
			return
		}
		s.mu.Lock()
		s.spoken = true
		s.mu.Unlock()
		s.send(object{"type": "input_audio_buffer.commit"})
		s.respond()
	case "cancel":
		s.send(object{"type": "response.cancel"})
	}
}

func (s *session) read() {
	defer close(s.ended)
	for {
		_, raw, err := s.c.ReadMessage()
		if err != nil {
			s.reply(Reply{Type: "done"})
			return
		}
		var e struct {
			Type       string `json:"type"`
			Delta      string `json:"delta"`
			Transcript string `json:"transcript"`
			Error      struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
			Response struct {
				Status string `json:"status"`
				Detail struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				} `json:"status_details"`
				Output []struct {
					Type      string `json:"type"`
					Name      string `json:"name"`
					CallID    string `json:"call_id"`
					Arguments string `json:"arguments"`
				} `json:"output"`
			} `json:"response"`
		}
		if json.Unmarshal(raw, &e) != nil {
			continue
		}
		switch e.Type {
		case "response.output_audio.delta":
			s.reply(Reply{Type: "audio", Audio: e.Delta})
		case "response.output_audio_transcript.delta", "response.output_text.delta":
			s.reply(Reply{Type: "text", Text: e.Delta})
		case "conversation.item.input_audio_transcription.completed":
			s.reply(Reply{Type: "heard", Text: e.Transcript})
		case "error":
			if e.Error.Code != "response_cancel_not_active" {
				s.reply(Reply{Type: "error", Text: e.Error.Message})
			}
		case "response.done":
			called := false
			for _, o := range e.Response.Output {
				if o.Type == "function_call" {
					called = true
					s.send(object{"type": "conversation.item.create", "item": object{"type": "function_call_output", "call_id": o.CallID, "output": s.lookUp(o.Name, o.Arguments)}})
				}
			}
			if called && e.Response.Status != "cancelled" {
				s.respond()
				continue
			}
			if e.Response.Status == "failed" {
				s.reply(Reply{Type: "error", Text: e.Response.Detail.Error.Message})
			}
			s.reply(Reply{Type: "done"})
		}
	}
}

func (s *session) lookUp(name, args string) string {
	in := object{}
	_ = json.Unmarshal([]byte(args), &in)
	var out any = object{"error": "unknown tool"}
	for _, t := range s.cfg.Tools {
		if t.Name == name {
			out = t.Run(in)
		}
	}
	b, _ := json.Marshal(out)
	return string(b)
}
