// Command dspbench cuts channels out of raw recordings, for work on the
// demodulators with real signals.
//
//	dspbench cut rec.json outdir 118.7e6 121.9e6 ...
package main

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/yegors/co-atc/internal/dsp"
)

func main() {
	if len(os.Args) > 4 && os.Args[1] == "new" {
		speech(os.Args[2:])
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "adsb" {
		adsb(os.Args[2:])
		return
	}
	if len(os.Args) < 5 || os.Args[1] != "cut" {
		fmt.Fprintln(os.Stderr, "usage: dspbench cut recording.json outdir freq...")
		os.Exit(2)
	}
	if err := cut(os.Args[2], os.Args[3], os.Args[4:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func cut(meta, dir string, freqs []string) error {
	b, err := os.ReadFile(meta)
	if err != nil {
		return err
	}
	var m struct {
		Radio, Format string
		Freq, Rate    float64
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	f, err := os.Open(strings.TrimSuffix(meta, "json") + m.Format)
	if err != nil {
		return err
	}
	defer f.Close()
	bank, err := dsp.NewBank(int(m.Rate))
	if err != nil {
		return err
	}
	type out struct {
		s *dsp.Slice
		w *bufio.Writer
	}
	var outs []out
	for _, s := range freqs {
		hz, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return err
		}
		if math.Abs(hz-m.Freq) > m.Rate*.42 {
			continue
		}
		sl, err := dsp.NewSlice(int(m.Rate), dsp.AudioRate, 14000)
		if err != nil {
			return err
		}
		sl.SetOffset(hz - m.Freq)
		w, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s-%.0f.cf32", strings.SplitN(m.Radio, "-", 2)[0], hz/1000)))
		if err != nil {
			return err
		}
		defer w.Close()
		outs = append(outs, out{sl, bufio.NewWriterSize(w, 1<<20)})
	}
	size := 2
	if m.Format == "cs16" {
		size = 4
	}
	buf, iq := make([]byte, size<<16), make([]complex64, 1<<16)
	for {
		n, err := io.ReadFull(f, buf)
		n /= size
		for i := 0; i < n; i++ {
			if size == 4 {
				iq[i] = complex(float32(int16(binary.LittleEndian.Uint16(buf[4*i:])))/32768, float32(int16(binary.LittleEndian.Uint16(buf[4*i+2:])))/32768)
			} else {
				iq[i] = complex(float32(int8(buf[2*i]))/128, float32(int8(buf[2*i+1]))/128)
			}
		}
		bank.Process(iq[:n], func(x []complex64, seq int) {
			for _, o := range outs {
				_ = binary.Write(o.w, binary.LittleEndian, o.s.Take(x, seq))
			}
		})
		if err != nil {
			break
		}
	}
	for _, o := range outs {
		if err := o.w.Flush(); err != nil {
			return err
		}
	}
	return nil
}
