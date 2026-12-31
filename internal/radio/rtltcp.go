package radio

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
)

func newSliceCheck(in, out int, pass float64) (*dsp.Slice, error) { return dsp.NewSlice(in, out, pass) }

// serveRTLTCP offers a radio over the rtl_tcp protocol, which GQRX, SDR++,
// GNU Radio and most other SDR programs speak.
//
// Each client gets its own slice, so it can tune freely inside the radio's
// window without affecting anyone. Tuning outside the window moves the radio
// itself, unless it is reserved. The protocol (a 12-byte greeting, then 8-bit
// samples one way and 5-byte commands the other) was introduced by osmocom
// rtl-sdr; this implementation is our own.
func (m *Manager) serveRTLTCP(r *Radio) {
	for r.life.Err() == nil {
		port := r.Status().TCPPort
		if port == 0 {
			sleep(r.life, time.Second)
			continue
		}
		ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
		if err != nil {
			r.log.Error("rtl_tcp server", "port", port, "error", err)
			sleep(r.life, 10*time.Second)
			continue
		}
		done := make(chan struct{})
		go func() { // close the listener when the port changes or we stop
			defer close(done)
			for r.life.Err() == nil && r.Status().TCPPort == port {
				sleep(r.life, time.Second)
			}
			ln.Close()
		}()
		for {
			c, err := ln.Accept()
			if err != nil {
				break
			}
			go m.rtlTCPClient(r, c)
		}
		<-done
	}
}

func sleep(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

func (m *Manager) rtlTCPClient(r *Radio, c net.Conn) {
	defer c.Close()
	who := "rtl_tcp " + c.RemoteAddr().String()
	r.log.Info("rtl_tcp client connected", "client", c.RemoteAddr())
	defer r.log.Info("rtl_tcp client left", "client", c.RemoteAddr())

	type cmd struct {
		op  byte
		arg uint32
	}
	cmds := make(chan cmd, 64)
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		br := bufio.NewReader(c)
		var b [5]byte
		for {
			if _, err := io.ReadFull(br, b[:]); err != nil {
				return
			}
			select {
			case cmds <- cmd{b[0], binary.BigEndian.Uint32(b[1:])}:
			default:
			}
		}
	}()
	// Tuner type 5 is an R820T with 29 gain steps.
	if _, err := c.Write([]byte{'R', 'T', 'L', '0', 0, 0, 0, 5, 0, 0, 0, 29}); err != nil {
		return
	}

	rate, freq := uint32(2400000), r.Status().Freq
	var s *IQStream
	open := func() {
		if s != nil {
			s.Close()
			s = nil
		}
		if !r.Covers(float64(freq), 0) {
			if _, err := m.Tune(r.ID, Change{Freq: &freq, Who: who}); err != nil {
				r.log.Warn("rtl_tcp client could not tune", "error", err)
				return
			}
		}
		var err error
		if s, err = m.OpenIQ(IQRequest{Radio: r.ID, Freq: freq, Rate: min(rate, r.Status().Rate), Format: "cu8", Scale: -1, brief: true}); err != nil {
			r.log.Warn("rtl_tcp stream", "error", err)
			s = nil
		}
	}
	open()
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	for {
		var data <-chan []byte
		if s != nil {
			data = s.C
		}
		select {
		case <-m.ctx.Done():
			return
		case <-gone:
			return
		case b := <-data:
			if b == nil {
				return
			}
			c.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if _, err := c.Write(b); err != nil {
				return
			}
		case k := <-cmds:
			switch k.op {
			case 1: // frequency
				freq = uint64(k.arg)
				if s == nil || !s.Move(freq) {
					open()
				}
			case 2: // sample rate; slices come in whole kHz
				if v := (k.arg + 500) / 1000 * 1000; v != rate && v >= 1000 {
					rate = v
					open()
				}
			}
			// Gain and correction commands are ignored: they would affect
			// everyone else using the radio.
		}
	}
}
