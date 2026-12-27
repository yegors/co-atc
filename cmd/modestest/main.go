// Command modestest runs the 1090 MHz demodulator over a recording (cu8,
// 2.4 MS/s) and prints one message per line, for comparison with other
// decoders fed the same file. With -aircraft it prints the final picture of
// all aircraft as JSON instead.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/yegors/co-atc/internal/modes"
	"github.com/yegors/co-atc/internal/traffic"
)

func main() {
	picture := flag.Bool("aircraft", false, "print the aircraft seen, as JSON")
	lat := flag.Float64("lat", 43.6777, "antenna latitude")
	lon := flag.Float64("lon", -79.6248, "antenna longitude")
	flag.Parse()
	raw, err := os.ReadFile(flag.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	iq := make([]complex64, 16384)
	d := modes.NewDemod()
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	begin := time.Now()
	tr := traffic.New(traffic.Station{Lat: *lat, Lon: *lon})
	at := begin.Add(-time.Duration(len(raw)/2) * time.Second / modes.Rate)
	for len(raw) >= 2 {
		n := min(len(iq), len(raw)/2)
		for i := range iq[:n] {
			iq[i] = complex((float32(raw[2*i])-127.5)/128, (float32(raw[2*i+1])-127.5)/128)
		}
		raw = raw[2*n:]
		at = at.Add(time.Duration(n) * time.Second / modes.Rate)
		d.Process(iq[:n], at, func(f modes.Frame) {
			if *picture {
				tr.Handle(f, "file")
				return
			}
			fmt.Fprintf(w, "*%x; %d %d %.1f\n", f.Data, f.Sample, f.Fixed, f.Signal)
		})
	}
	if *picture {
		_ = json.NewEncoder(w).Encode(tr.All())
		_, good, bad := tr.Counts()
		fmt.Fprintf(os.Stderr, "%d positions, %d rejected\n", good, bad)
	}
	s := d.Stats()
	fmt.Fprintf(os.Stderr, "%.1f s of signal in %.2f s; %d candidates, %d messages, %d repaired\n",
		float64(s.Samples)/modes.Rate, time.Since(begin).Seconds(), s.Candidates, s.Accepted, s.Repaired)
}
