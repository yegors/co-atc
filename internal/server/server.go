// Package server offers co-atc to the local network: a JSON API, live
// WebSocket feeds, raw IQ over HTTP, and the web interface.
package server

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/yegors/co-atc/internal/core"
	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/radio"
)

type Server struct {
	log    *slog.Logger
	app    *core.App
	radios *radio.Manager
	hub    *hub
	up     websocket.Upgrader
}

func New(app *core.App, web fs.FS, log *slog.Logger) http.Handler {
	m := app.Radios
	s := &Server{log: log, app: app, radios: m, hub: newHub(), up: websocket.Upgrader{
		ReadBufferSize: 1024, WriteBufferSize: 64 << 10, EnableCompression: true,
		CheckOrigin: func(*http.Request) bool { return true }, // open on the LAN by design
	}}
	m.OnReceiver = func(r radio.ReceiverStatus) { s.hub.publish("receiver", r) }
	app.Publish = s.hub.publish
	go s.publishStatus()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/radios", func(w http.ResponseWriter, r *http.Request) { reply(w, m.Radios(), nil) })
	mux.HandleFunc("GET /api/radios/{id}", func(w http.ResponseWriter, r *http.Request) {
		rad, err := m.Radio(r.PathValue("id"))
		if err != nil {
			reply(w, nil, err)
			return
		}
		reply(w, rad.Status(), nil)
	})
	mux.HandleFunc("PATCH /api/radios/{id}", s.tune)
	mux.HandleFunc("POST /api/radios/{id}/reservation", s.reserve)
	mux.HandleFunc("DELETE /api/radios/{id}/reservation", func(w http.ResponseWriter, r *http.Request) {
		st, err := m.Release(r.PathValue("id"))
		reply(w, st, err)
	})
	mux.HandleFunc("GET /api/radios/{id}/spectrum", s.spectrum)
	mux.HandleFunc("GET /api/receivers", func(w http.ResponseWriter, r *http.Request) { reply(w, m.Receivers(), nil) })
	mux.HandleFunc("POST /api/receivers", s.saveReceiver)
	mux.HandleFunc("PUT /api/receivers/{id}", s.saveReceiver)
	mux.HandleFunc("DELETE /api/receivers/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		reply(w, struct{}{}, m.DeleteReceiver(id))
	})
	s.routes(mux)
	mux.HandleFunc("GET /api/iq", s.iq)
	mux.HandleFunc("GET /api/audio", s.audio)
	mux.HandleFunc("GET /api/audio.wav", s.wav)
	mux.HandleFunc("GET /api/live", s.live)
	mux.HandleFunc("GET /api/", func(w http.ResponseWriter, r *http.Request) { reply(w, nil, radio.ErrNotFound) })
	mux.Handle("/", noCache(http.FileServerFS(web)))
	return cors(compress(mux))
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func cors(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Expose-Headers", "X-Radio, X-Center-Freq, X-Sample-Rate, X-Format")
		if r.Method == http.MethodOptions {
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func reply(w http.ResponseWriter, v any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		code := http.StatusBadRequest
		var held *radio.ReservedError
		switch {
		case errors.Is(err, radio.ErrNotFound):
			code = http.StatusNotFound
		case errors.As(err, &held):
			code = http.StatusConflict
		}
		w.WriteHeader(code)
		v = map[string]string{"error": err.Error()}
	}
	_ = json.NewEncoder(w).Encode(v)
}

func decode(r *http.Request, v any) error {
	d := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	d.DisallowUnknownFields() // a misspelt field should not be silently ignored
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("invalid request: %w", err)
	}
	return nil
}

func (s *Server) tune(w http.ResponseWriter, r *http.Request) {
	var c radio.Change
	if err := decode(r, &c); err != nil {
		reply(w, nil, err)
		return
	}
	st, err := s.radios.Tune(r.PathValue("id"), c)
	if err == nil {
		s.hub.publish("radios", s.radios.Radios())
	}
	reply(w, st, err)
}

func (s *Server) reserve(w http.ResponseWriter, r *http.Request) {
	var q struct {
		Who     string  `json:"who"`
		Minutes float64 `json:"minutes"`
	}
	if err := decode(r, &q); err != nil {
		reply(w, nil, err)
		return
	}
	st, err := s.radios.Reserve(r.PathValue("id"), q.Who, time.Duration(q.Minutes*float64(time.Minute)))
	reply(w, st, err)
}

func (s *Server) saveReceiver(w http.ResponseWriter, r *http.Request) {
	var c radio.ReceiverConfig
	if err := decode(r, &c); err != nil {
		reply(w, nil, err)
		return
	}
	c.ID = 0
	if p := r.PathValue("id"); p != "" {
		id, err := strconv.Atoi(p)
		if err != nil || id < 1 {
			reply(w, nil, radio.ErrNotFound)
			return
		}
		c.ID = id
	}
	st, err := s.radios.SaveReceiver(c)
	reply(w, st, err)
}

// iq streams raw samples as an endless HTTP body, so that curl, a pipe or any
// HTTP library is a complete client.
func (s *Server) iq(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	num := func(name string) uint64 {
		v, _ := strconv.ParseFloat(q.Get(name), 64) // accepts 1090e6
		if v < 0 || v > 1e10 || math.IsNaN(v) {
			return 0
		}
		return uint64(v)
	}
	req := radio.IQRequest{Radio: q.Get("radio"), Freq: num("freq"), Rate: uint32(num("rate")), Format: q.Get("format")}
	st, err := s.radios.OpenIQ(req)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer st.Close()
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Radio", st.Radio)
	h.Set("X-Center-Freq", strconv.FormatUint(st.Center, 10))
	h.Set("X-Sample-Rate", strconv.FormatUint(uint64(st.Rate), 10))
	h.Set("X-Format", st.Format)
	var end <-chan time.Time
	if n := num("seconds"); n > 0 { // a recording of limited length
		end = time.After(time.Duration(min(n, 3600)) * time.Second)
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%d_%d.%s"`, st.Radio, st.Center, st.Rate, st.Format))
	}
	rc := http.NewResponseController(w)
	if rc.Flush() != nil {
		return
	}
	s.log.Info("iq client connected", "client", r.RemoteAddr, "radio", st.Radio, "freq", st.Center, "rate", st.Rate, "format", st.Format)
	defer func() { s.log.Info("iq client left", "client", r.RemoteAddr, "dropped_samples", st.Dropped()) }()
	idle := time.NewTimer(30 * time.Second)
	for {
		idle.Reset(30 * time.Second)
		select {
		case <-r.Context().Done():
			return
		case <-end:
			return
		case <-idle.C: // the radio went away or moved elsewhere
			return
		case b := <-st.C:
			_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := w.Write(b); err != nil {
				return
			}
		}
	}
}

// spectrum sends binary frames, little-endian: float64 lowest and highest
// frequency shown, float64 centre and rate of the radio, uint32 number of
// bins, the bins, and 512 bins of the whole window. Bins are bytes, lowest
// frequency first, in half dB above -140 dBFS. {"lo":…,"hi":…} zooms.
func (s *Server) spectrum(w http.ResponseWriter, r *http.Request) {
	view, err := s.radios.WatchSpectrum(r.PathValue("id"))
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer view.Close()
	c, gone := s.socket(w, r, func(b []byte) {
		var q struct{ Lo, Hi float64 }
		if json.Unmarshal(b, &q) == nil {
			view.Zoom(q.Lo, q.Hi)
		}
	})
	if c == nil {
		return
	}
	defer c.Close()
	for {
		select {
		case <-gone:
			return
		case f := <-view.C:
			b := make([]byte, 0, 36+len(f.Bins)+len(f.Overview))
			for _, v := range []float64{f.Lo, f.Hi, float64(f.Center), float64(f.Rate)} {
				b = binary.LittleEndian.AppendUint64(b, math.Float64bits(v))
			}
			b = binary.LittleEndian.AppendUint32(b, uint32(len(f.Bins)))
			b = append(append(b, f.Bins...), f.Overview...)
			if write(c, websocket.BinaryMessage, b) != nil {
				return
			}
		}
	}
}

const writeWait = 5 * time.Second

func write(c *websocket.Conn, kind int, b []byte) error {
	_ = c.SetWriteDeadline(time.Now().Add(writeWait))
	return c.WriteMessage(kind, b)
}

// socket upgrades a request and reads from it until it closes. Each socket
// has exactly one writer: the handler that opened it.
func (s *Server) socket(w http.ResponseWriter, r *http.Request, onMessage func([]byte)) (*websocket.Conn, <-chan struct{}) {
	c, err := s.up.Upgrade(w, r, nil)
	if err != nil {
		return nil, nil
	}
	c.EnableWriteCompression(false) // sound and spectra do not shrink
	_ = c.SetCompressionLevel(1)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		c.SetReadLimit(64 << 10)
		for {
			_, b, err := c.ReadMessage()
			if err != nil {
				return
			}
			if onMessage != nil {
				onMessage(b)
			}
		}
	}()
	return c, gone
}

// live sends JSON events: {"type": ..., "data": ...}. It starts with a
// snapshot of everything, and repeats it if the client could not keep up.
func (s *Server) live(w http.ResponseWriter, r *http.Request) {
	c, gone := s.socket(w, r, nil)
	if c == nil {
		return
	}
	defer c.Close()
	sub := s.hub.subscribe()
	defer s.hub.unsubscribe(sub)
	c.EnableWriteCompression(true)
	for {
		select {
		case <-gone:
			return
		case b := <-sub.ch:
			if sub.lost.Swap(false) {
				for _, m := range s.snapshot() {
					_ = c.SetWriteDeadline(time.Now().Add(writeWait))
					if c.WriteJSON(m) != nil {
						return
					}
				}
			}
			if b != nil && write(c, websocket.TextMessage, b) != nil {
				return
			}
		}
	}
}

func (s *Server) publishStatus() {
	for i := 0; ; i++ {
		if s.hub.watched() {
			s.hub.publish("receivers", s.radios.Receivers())
			if i%4 == 0 {
				s.hub.publish("radios", s.radios.Radios())
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// audio carries any number of receivers on one socket. The client sends
// {"listen":[1,2]} whenever its choice changes. Each binary message is a
// uint32 receiver id and 20 ms of 16 kHz signed 16-bit mono PCM. Nothing is
// sent while a receiver is silent.
func (s *Server) audio(w http.ResponseWriter, r *http.Request) {
	merged := make(chan radio.Audio, 100)
	quit := make(chan struct{})
	var mu sync.Mutex
	stops := map[int]func(){}
	listen := func(b []byte) {
		var q struct{ Listen []int }
		if json.Unmarshal(b, &q) != nil {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		want := map[int]bool{}
		for _, id := range q.Listen {
			want[id] = true
			if stops[id] != nil {
				continue
			}
			rx, err := s.radios.Receiver(id)
			if err != nil {
				continue
			}
			ch, stop := rx.Listen()
			end := make(chan struct{})
			stops[id] = sync.OnceFunc(func() { stop(); close(end) })
			go func() {
				for {
					select {
					case a := <-ch:
						if !a.Open {
							continue
						}
						select {
						case merged <- a:
						default:
						}
					case <-end:
						return
					case <-quit:
						return
					}
				}
			}()
		}
		for id, stop := range stops {
			if !want[id] {
				stop()
				delete(stops, id)
			}
		}
	}
	c, gone := s.socket(w, r, listen)
	if c == nil {
		return
	}
	defer func() {
		c.Close()
		<-gone // no more listen calls after this
		close(quit)
		for _, stop := range stops {
			stop()
		}
	}()
	for {
		select {
		case <-gone:
			return
		case a := <-merged:
			buf := make([]byte, 4+2*len(a.PCM))
			binary.LittleEndian.PutUint32(buf, uint32(a.Receiver))
			for i, v := range a.PCM {
				binary.LittleEndian.PutUint16(buf[4+2*i:], uint16(v))
			}
			if write(c, websocket.BinaryMessage, buf) != nil {
				return
			}
		}
	}
}

// wav is a continuous mix for ordinary players: ?rx=1,2 or ?group=Tower.
func (s *Server) wav(w http.ResponseWriter, r *http.Request) {
	var chans []<-chan radio.Audio
	want := strings.Split(r.URL.Query().Get("rx"), ",")
	group := r.URL.Query().Get("group")
	for _, st := range s.radios.Receivers() {
		pick := group != "" && strings.EqualFold(st.Group, group)
		for _, id := range want {
			pick = pick || id == strconv.Itoa(st.ID)
		}
		if rx, err := s.radios.Receiver(st.ID); pick && err == nil {
			ch, stop := rx.Listen()
			defer stop()
			chans = append(chans, ch)
		}
	}
	if len(chans) == 0 {
		reply(w, nil, errors.New("no matching receiver; use ?rx=1,2 or ?group=name"))
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	hdr := []byte("RIFF\xff\xff\xff\xffWAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	hdr = binary.LittleEndian.AppendUint32(hdr, dsp.AudioRate)
	hdr = binary.LittleEndian.AppendUint32(hdr, dsp.AudioRate*2)
	hdr = append(hdr, "\x02\x00\x10\x00data\xff\xff\xff\xff"...)
	rc := http.NewResponseController(w)
	if _, err := w.Write(hdr); err != nil {
		return
	}
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	mix := make([]int32, radio.AudioFrame)
	out := make([]byte, 2*radio.AudioFrame)
	for {
		select {
		case <-r.Context().Done():
			return
		case <-tick.C:
		}
		clear(mix)
		for _, ch := range chans {
			for len(ch) > 6 { // stay close to live
				<-ch
			}
			select {
			case a := <-ch:
				for i, v := range a.Speech() {
					mix[i] += int32(v)
				}
			default:
			}
		}
		for i, v := range mix {
			binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(max(-32768, min(32767, v)))))
		}
		_ = rc.SetWriteDeadline(time.Now().Add(writeWait))
		if _, err := w.Write(out); err != nil || rc.Flush() != nil {
			return
		}
	}
}
