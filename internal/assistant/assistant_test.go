package assistant

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A stand-in for the service: it calls a tool, then answers with its result.
func TestConversation(t *testing.T) {
	var kinds []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.String() != "/v1/realtime?model=m" || r.Header.Get("Authorization") != "Bearer k" {
			t.Errorf("connection to %s", r.URL)
		}
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		output := ""
		for {
			var m map[string]any
			if c.ReadJSON(&m) != nil {
				return
			}
			kinds = append(kinds, m["type"].(string))
			item, _ := m["item"].(map[string]any)
			if item != nil && item["type"] == "function_call_output" {
				output = item["output"].(string)
			}
			if m["type"] != "response.create" {
				continue
			}
			if output == "" {
				_ = c.WriteJSON(object{"type": "response.done", "response": object{"status": "completed", "output": []object{{"type": "function_call", "name": "find", "call_id": "1", "arguments": `{"who":"ACA1"}`}}}})
				continue
			}
			_ = c.WriteJSON(object{"type": "response.output_text.delta", "delta": output})
			_ = c.WriteJSON(object{"type": "response.done", "response": object{"status": "completed"}})
		}
	}))
	defer srv.Close()
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	in, out := make(chan Request, 1), make(chan Reply, 10)
	cfg := Config{URL: srv.URL + "/v1", Key: "k", Model: "m", Tools: []Tool{{Name: "find", Run: func(a map[string]any) any { return a["who"] }}}}
	go Run(ctx, cfg, in, func(r Reply) { out <- r })
	in <- Request{Type: "text", Text: "Where is Air Canada one?"}
	var got []Reply
	for len(got) == 0 || got[len(got)-1].Type != "done" {
		select {
		case r := <-out:
			got = append(got, r)
		case <-ctx.Done():
			t.Fatal("no answer: ", got)
		}
	}
	if len(got) != 2 || got[0].Text != `"ACA1"` {
		t.Errorf("replies %+v", got)
	}
	if !slices.Equal(kinds, []string{"session.update", "conversation.item.create", "response.create", "conversation.item.create", "response.create"}) {
		t.Error(kinds)
	}
}

func TestNoKey(t *testing.T) {
	in, out := make(chan Request, 1), make(chan Reply, 1)
	in <- Request{Type: "text", Text: "hello"}
	close(in)
	Run(context.Background(), Config{}, in, func(r Reply) { out <- r })
	if r := <-out; r.Type != "error" {
		t.Error(r)
	}
}
