// Command sdrtest checks radios without the rest of co-atc: delivered sample
// rate, lost samples, signal level, and whether tuning moves the spectrum the
// right way (a mirrored spectrum is the classic driver mistake).
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/sdr"
)

func main() {
	id := flag.String("id", "", "radio id or driver name; empty lists radios")
	freq := flag.Float64("freq", 100, "MHz")
	shift := flag.Float64("shift", 0.5, "MHz to retune by for the mirror check")
	rate := flag.Float64("rate", 0, "MS/s, 0 = fastest")
	gains := flag.String("gain", "", "name=value,...")
	secs := flag.Float64("secs", 5, "seconds to stream")
	flag.Parse()

	list, err := sdr.List()
	if err != nil {
		log.Fatal(err)
	}
	for _, in := range list {
		if *id == "" {
			fmt.Printf("%-28s %-24s port %s\n", in.ID, in.Name, in.Port)
			continue
		}
		if in.ID == *id || in.Driver == *id {
			if err := run(in, *freq*1e6, *shift*1e6, *rate*1e6, *gains, *secs); err != nil {
				log.Fatalf("%s: %v", in.ID, err)
			}
			return
		}
	}
	if *id != "" {
		log.Fatalf("no radio %q", *id)
	}
}

func run(in sdr.Info, freq, shift, rate float64, gains string, secs float64) error {
	d, err := sdr.Open(in)
	if err != nil {
		return err
	}
	defer d.Close()
	caps := d.Caps()
	if rate == 0 {
		for _, r := range caps.Rates {
			rate = max(rate, float64(r))
		}
	}
	if err := d.SetRate(uint32(rate)); err != nil {
		return err
	}
	for _, g := range caps.Gains {
		if err := d.SetGain(g.Name, g.Default); err != nil {
			return err
		}
	}
	for _, kv := range strings.Split(gains, ",") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			n, _ := strconv.Atoi(v)
			if err := d.SetGain(k, n); err != nil {
				return err
			}
		}
	}
	fmt.Printf("%s rates=%v\n", in.ID, caps.Rates)
	a, err := capture(d, freq, rate, secs, true)
	if err != nil {
		return err
	}
	b, err := capture(d, freq+shift, rate, 1, false)
	if err != nil {
		return err
	}
	// Best alignment of the two spectra tells how far signals really moved.
	n := len(a)
	step := rate / float64(n)
	bestScore, best := math.Inf(-1), 0
	for lag := -n / 4; lag <= n/4; lag++ {
		s, c := 0.0, 0
		for i := n / 8; i < n*7/8; i++ {
			if j := i + lag; j >= n/8 && j < n*7/8 && abs(i-n/2) > 6 && abs(j-n/2) > 6 {
				s += a[i] * b[j]
				c++
			}
		}
		if s /= float64(c); s > bestScore {
			bestScore, best = s, lag
		}
	}
	moved := float64(best) * step
	verdict := "MIRRORED OR WRONG"
	if math.Abs(moved+shift) < 3*step {
		verdict = "correct"
	}
	fmt.Printf("retuned by %+.3f MHz, signals moved %+.3f MHz: %s\n", shift/1e6, moved/1e6, verdict)
	return nil
}

func abs(i int) int { return max(i, -i) }

// capture streams for a while and returns the averaged spectrum in dB above
// its median, lowest frequency first.
func capture(d sdr.Device, freq, rate, secs float64, report bool) ([]float64, error) {
	if err := d.SetFreq(uint64(freq)); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration((secs+.3)*float64(time.Second)))
	defer cancel()
	const n = 4000
	fft, _ := dsp.NewFFT(n)
	buf := make([]complex64, n)
	power := make([]float64, n)
	var total, lost, clipped, measured int
	var energy float64
	var dc complex128
	begin := time.Now()
	var first, last time.Time
	err := d.Stream(ctx, func(iq []complex64, l int, _ time.Time) {
		if time.Since(begin) < 300*time.Millisecond { // let the tuner settle
			return
		}
		if first.IsZero() {
			first = time.Now()
			return
		}
		last = time.Now()
		total += len(iq) + l
		lost += l
		if len(iq) < n {
			return
		}
		for i, v := range iq[:n] {
			energy += float64(real(v)*real(v) + imag(v)*imag(v))
			dc += complex128(v)
			if real(v) > .98 || real(v) < -.98 {
				clipped++
			}
			w := float32(.5 - .5*math.Cos(2*math.Pi*float64(i)/n))
			buf[i] = v * complex(w, 0)
		}
		measured += n
		fft.Forward(buf)
		for i, v := range buf {
			power[(i+n/2)%n] += float64(real(v)*real(v) + imag(v)*imag(v))
		}
	})
	if err != nil && ctx.Err() == nil {
		return nil, err
	}
	el := last.Sub(first).Seconds()
	db := make([]float64, n)
	sorted := make([]float64, n)
	for i, p := range power {
		db[i] = 10 * math.Log10(p+1e-20)
	}
	copy(sorted, db)
	for i := range sorted { // partial selection is enough for a median
		for j := i + 1; j < n && i <= n/2; j++ {
			if sorted[j] < sorted[i] {
				sorted[i], sorted[j] = sorted[j], sorted[i]
			}
		}
	}
	med := sorted[n/2]
	for i := range db {
		db[i] = max(db[i]-med, 0)
	}
	if report {
		fmt.Printf("delivered %.4f of %.4f MS/s, lost %d, level %.1f dBFS, clipped %.3f%%, dc %.4f\n",
			float64(total)/el/1e6, rate/1e6, lost, 10*math.Log10(energy/float64(measured)), 100*float64(clipped)/float64(measured),
			math.Hypot(real(dc), imag(dc))/float64(measured))
		seen := append([]float64(nil), db...)
		for k := 0; k < 6; k++ {
			b := 0
			for i, v := range seen {
				if v > seen[b] {
					b = i
				}
			}
			fmt.Printf("  %.3f MHz  +%.1f dB\n", (freq+(float64(b)-n/2)*rate/n)/1e6, seen[b])
			for i := max(0, b-n/50); i < min(n, b+n/50); i++ {
				seen[i] = 0
			}
		}
	}
	return db, nil
}
