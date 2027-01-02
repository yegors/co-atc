package server

import (
	"encoding/json"
	"sync"
	"sync/atomic"

	"github.com/gorilla/websocket"
)

type message struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

// watcher is one live client with its own queue.
type watcher struct {
	ch   chan *websocket.PreparedMessage // packed once for all clients
	lost atomic.Bool                     // events were skipped; the client needs a new snapshot
}

// hub fans events out to live clients. A client that falls behind loses its
// queue and starts again from a snapshot, so nobody can delay anyone else
// and nobody keeps a wrong picture.
type hub struct {
	mu   sync.Mutex
	subs map[*watcher]struct{}
}

func newHub() *hub { return &hub{subs: map[*watcher]struct{}{}} }

func (h *hub) subscribe() *watcher {
	w := &watcher{ch: make(chan *websocket.PreparedMessage, 128)}
	w.lost.Store(true)
	w.ch <- nil // wake it for the first snapshot
	h.mu.Lock()
	h.subs[w] = struct{}{}
	h.mu.Unlock()
	return w
}

func (h *hub) unsubscribe(w *watcher) {
	h.mu.Lock()
	delete(h.subs, w)
	h.mu.Unlock()
}

func (h *hub) watched() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs) > 0
}

func (h *hub) publish(kind string, data any) {
	if !h.watched() {
		return
	}
	text, err := json.Marshal(message{kind, data})
	if err != nil {
		return
	}
	b, err := websocket.NewPreparedMessage(websocket.TextMessage, text)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for w := range h.subs {
		select {
		case w.ch <- b:
			continue
		default:
		}
		w.lost.Store(true)
		for len(w.ch) > 0 {
			select {
			case <-w.ch:
			default:
			}
		}
		w.ch <- b
	}
}
