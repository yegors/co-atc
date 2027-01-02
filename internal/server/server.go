// Package server offers co-atc to the local network: a JSON API, live
// WebSocket feeds, raw IQ over HTTP, and the web interface.
package server

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/yegors/co-atc/internal/comms"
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
	gear := func(w http.ResponseWriter, err error) {
		list, listErr := m.Gear()
		if err == nil {
			err = listErr
		}
		if err == nil {
			s.hub.publish("gear", list)
			s.hub.publish("radios", m.Radios())
		}
		reply(w, list, err)
	}
	mux.HandleFunc("GET /api/gear", func(w http.ResponseWriter, r *http.Request) {
		list, err := m.Gear()
		reply(w, list, err)
	})
	mux.HandleFunc("PUT /api/gear/{name}", func(w http.ResponseWriter, r *http.Request) {
		var g radio.Gear
		err := decode(r, &g)
		if err == nil {
			err = m.SaveGear(r.PathValue("name"), g)
		}
		gear(w, err)
	})
	mux.HandleFunc("DELETE /api/gear/{name}", func(w http.ResponseWriter, r *http.Request) {
		gear(w, m.RemoveGear(r.PathValue("name")))
	})
	mux.HandleFunc("DELETE /api/radios/{id}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, struct{}{}, s.app.RemoveRadio(r.PathValue("id")))
	})
	mux.HandleFunc("POST /api/radios/{id}/reservation", s.reserve)
	mux.HandleFunc("DELETE /api/radios/{id}/reservation", func(w http.ResponseWriter, r *http.Request) {
		who := r.URL.Query().Get("who")
		if who == "" && r.ContentLength != 0 {
			var q struct {
				Who string `json:"who"`
			}
			if err := decode(r, &q); err != nil {
				reply(w, nil, err)
				return
			}
			who = q.Who
		}
		st, err := m.Release(r.PathValue("id"), who)
		reply(w, st, err)
	})
	mux.HandleFunc("GET /api/radios/{id}/spectrum", s.spectrum)
	mux.HandleFunc("GET /api/receivers", func(w http.ResponseWriter, r *http.Request) { reply(w, m.Receivers(), nil) })
	mux.HandleFunc("POST /api/receivers", s.saveReceiver)
	mux.HandleFunc("PUT /api/receivers/{id}", s.saveReceiver)
	mux.HandleFunc("DELETE /api/receivers/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.Atoi(r.PathValue("id"))
		err := m.DeleteReceiver(id)
		s.hub.publish("receivers", m.Receivers())
		reply(w, struct{}{}, err)
	})
	s.routes(mux)
	mux.HandleFunc("GET /api/iq", s.iq)
	mux.HandleFunc("GET /api/audio", s.audio)
	mux.HandleFunc("GET /api/audio.wav", s.wav)
	mux.HandleFunc("GET /api/live", s.live)
	mux.HandleFunc("GET /api/decode", s.meaning)
	mux.HandleFunc("GET /api/messages/live", s.feed)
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
		w.Header().Set("Access-Control-Expose-Headers", "X-Radio, X-Center-Freq, X-Sample-Rate, X-Format, X-Scale, X-Start-Time, X-Start-Accuracy")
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
	s.hub.publish("receivers", s.radios.Receivers())
	reply(w, st, err)
}

func number(s string) (float64, error) {
	if s == "" {
		return 0, nil
	}
	v, err := strconv.ParseFloat(s, 64) // accepts 1090e6
	if err != nil || !(v >= 0 && v <= 1e10) {
		return 0, fmt.Errorf("%q is not a usable number", s)
	}
	return v, nil
}

func iqRequest(q url.Values) (req radio.IQRequest, err error) {
	req = radio.IQRequest{Radio: q.Get("radio"), Format: q.Get("format")}
	var v [4]float64
	for i, name := range []string{"freq", "rate", "seconds", "scale"} {
		s := q.Get(name)
		if name == "scale" && s == "auto" {
			v[i] = -1
			continue
		}
		if v[i], err = number(s); err != nil {
			return req, fmt.Errorf("%s: %w", name, err)
		}
	}
	req.Freq, req.Rate, req.Seconds, req.Scale = uint64(v[0]), uint32(min(v[1], 4e9)), v[2], v[3]
	switch q.Get("strict") {
	case "", "0", "false":
	case "1", "true":
		req.Strict = true
	default:
		return req, errors.New("strict must be 1 or 0")
	}
	return req, nil
}

// iq streams raw samples as an HTTP body, so that curl, a pipe or any HTTP
// library is a complete client.
//
// Missing samples are never hidden. A strict stream ends at the first one; if
// it was to have a certain length, that length is announced, so every client
// reports the early end as an error. Other streams tell in their trailers.
func (s *Server) iq(w http.ResponseWriter, r *http.Request) {
	req, err := iqRequest(r.URL.Query())
	if err != nil {
		reply(w, nil, err)
		return
	}
	st, err := s.radios.OpenIQ(req)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer st.Close()
	patience := 30 * time.Second // the radio may come back
	if req.Strict {
		patience = 3 * time.Second
	}
	var first []byte
	select { // the headers say when the first sample was taken
	case <-r.Context().Done():
		return
	case b, ok := <-st.C:
		if !ok {
			reply(w, nil, errors.New("samples were lost at once; try again"))
			return
		}
		first = b
	case <-time.After(10 * time.Second):
		reply(w, nil, errors.New("the radio delivers no samples"))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Radio", st.Radio)
	h.Set("X-Center-Freq", strconv.FormatUint(st.Center, 10))
	h.Set("X-Sample-Rate", strconv.FormatUint(uint64(st.Rate), 10))
	h.Set("X-Format", st.Format)
	h.Set("X-Scale", strconv.FormatFloat(st.Scale, 'g', -1, 64))
	at, off, synced := st.Start()
	h.Set("X-Start-Time", at.UTC().Format("2006-01-02T15:04:05.000000Z"))
	if synced {
		h.Set("X-Start-Accuracy", strconv.FormatFloat(off, 'f', 4, 64))
	} else {
		h.Set("X-Start-Accuracy", "unknown")
	}
	if st.Count() > 0 {
		h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s_%d_%d.%s"`, st.Radio, st.Center, st.Rate, st.Format))
	}
	fixed := req.Strict && st.Count() > 0
	if fixed {
		h.Set("Content-Length", strconv.FormatUint(st.Count()*uint64(st.Bytes), 10))
	} else {
		h.Set("Trailer", "X-End, X-Samples, X-Good-Samples, X-Lost-Samples")
	}
	s.log.Info("iq client connected", "client", r.RemoteAddr, "radio", st.Radio, "freq", st.Center, "rate", st.Rate, "format", st.Format, "strict", req.Strict)
	sent, end := uint64(0), ""
	defer func() {
		gaps, lost := st.Gaps()
		good := sent
		if len(gaps) > 0 {
			good = min(good, gaps[0].Sample)
			if req.Strict && end == "complete" {
				end = "gap: " + gaps[0].Why
			}
		}
		if !fixed {
			h.Set("X-End", end)
			h.Set("X-Samples", strconv.FormatUint(sent, 10))
			h.Set("X-Good-Samples", strconv.FormatUint(good, 10))
			h.Set("X-Lost-Samples", strconv.FormatUint(lost, 10))
		}
		s.log.Info("iq client left", "client", r.RemoteAddr, "end", end, "samples", sent, "lost_samples", lost, "gaps", len(gaps))
	}()
	rc := http.NewResponseController(w)
	write := func(b []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
		if _, err := w.Write(b); err != nil {
			end = "the client left"
			return false
		}
		sent += uint64(len(b) / st.Bytes)
		return true
	}
	if !write(first) || rc.Flush() != nil {
		return
	}
	idle := time.NewTimer(patience)
	for {
		idle.Reset(patience)
		select {
		case <-r.Context().Done():
			end = "the client left"
			return
		case <-idle.C: // the radio went away or moved elsewhere
			end = "no samples"
			return
		case b, ok := <-st.C:
			if !ok {
				end = "complete"
				return
			}
			if !write(b) {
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
	if r.URL.Query().Get("bins") == "0" {
		view.Coarse()
	}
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

// meaning streams what a signal means, as JSON, until the client leaves.
func (s *Server) meaning(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	freq, _ := strconv.ParseFloat(q.Get("freq"), 64)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	c, gone := s.socket(w, r, nil)
	if c == nil {
		return
	}
	defer c.Close()
	out := make(chan any, 8)
	failed := make(chan error, 1)
	go func() {
		emit := func(v any) {
			select {
			case out <- v:
			default:
			}
		}
		if q.Get("kind") == "level" {
			c := radio.ReceiverConfig{Freq: uint64(freq), Mode: dsp.Mode(q.Get("mode")), Squelch: dsp.Auto}
			c.Width, _ = strconv.ParseFloat(q.Get("width"), 64)
			if v, err := strconv.ParseFloat(q.Get("squelch"), 64); err == nil {
				c.Squelch = v
			}
			failed <- s.radios.Measure(ctx, q.Get("radio"), c, func(l radio.Level) { emit(l) })
			return
		}
		failed <- s.app.Decode(ctx, q.Get("kind"), q.Get("radio"), uint64(freq), emit)
	}()
	for {
		select {
		case <-gone:
			return
		case err := <-failed:
			if err != nil {
				_ = c.WriteJSON(map[string]string{"error": err.Error()})
			}
			return
		case v := <-out:
			_ = c.SetWriteDeadline(time.Now().Add(writeWait))
			if c.WriteJSON(v) != nil {
				return
			}
		}
	}
}

// feed streams 1090 MHz messages: {"list": [...]}. A client that sends
// {"open": id} gets {"detail": ...} with the signal and the bits.
func (s *Server) feed(w http.ResponseWriter, r *http.Request) {
	addr, _ := strconv.ParseUint(r.URL.Query().Get("hex"), 16, 32)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	open := make(chan int64, 4)
	c, gone := s.socket(w, r, func(b []byte) {
		var q struct{ Open int64 }
		if json.Unmarshal(b, &q) == nil && q.Open > 0 {
			select {
			case open <- q.Open:
			default:
			}
		}
	})
	if c == nil {
		return
	}
	defer c.Close()
	c.EnableWriteCompression(true)
	go func() { <-gone; cancel() }()
	send := func(v any) {
		_ = c.SetWriteDeadline(time.Now().Add(writeWait))
		if c.WriteJSON(v) != nil {
			cancel()
		}
	}
	s.app.Feed(ctx, uint32(addr), open,
		func(l []core.Heard) { send(map[string]any{"list": l}) },
		func(d core.Anatomy) { send(map[string]any{"detail": d}) })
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
			if b == nil {
				continue
			}
			_ = c.SetWriteDeadline(time.Now().Add(writeWait))
			if c.WritePreparedMessage(b) != nil {
				return
			}
		}
	}
}

// voice is an open channel and who speaks on it.
type voice struct {
	radio.Voice
	*comms.Speaking
}

func (s *Server) speaking() []voice {
	out := []voice{}
	for _, v := range s.radios.Voices() {
		who, followed := s.app.Comms.Speaking(v.ID)
		if followed && who == nil {
			continue // the button was released; the squelch needs a moment longer
		}
		if who != nil && who.Offset != 0 {
			v.Offset = who.Offset // of this speaker, not an average with the one before
		}
		out = append(out, voice{v, who})
	}
	return out
}

func (s *Server) publishStatus() {
	go func() { // who is speaking, ten times a second
		some := false
		for {
			if s.hub.watched() {
				v := s.speaking()
				if len(v) > 0 || some {
					s.hub.publish("voices", v)
				}
				some = len(v) > 0
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	// Channels that open or close are told at once, and how loud they are comes
	// with the voices, so the long list of all channels need not come often.
	for {
		if s.hub.watched() {
			s.hub.publish("receivers", s.radios.Receivers())
			s.hub.publish("radios", s.radios.Radios())
		}
		time.Sleep(time.Second)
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
