// Command modestest runs the 1090 MHz demodulator over a recording (cu8,
// 2.4 MS/s) and prints one message per line, for comparison with other
// decoders fed the same file.
package main

import (
	"bufio"
	"fmt"
	"os"
	"time"

	"github.com/yegors/co-atc/internal/modes"
)

func main() {
	raw, err := os.ReadFile(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	iq := make([]complex64, 16384)
	d := modes.NewDemod()
	w := bufio.NewWriter(os.Stdout)
	defer w.Flush()
	begin := time.Now()
	at := time.Unix(0, 0)
	for len(raw) >= 2 {
		n := min(len(iq), len(raw)/2)
		for i := range iq[:n] {
			iq[i] = complex((float32(raw[2*i])-127.5)/128, (float32(raw[2*i+1])-127.5)/128)
		}
		raw = raw[2*n:]
		at = at.Add(time.Duration(n) * time.Second / modes.Rate)
		d.Process(iq[:n], at, func(f modes.Frame) {
			fmt.Fprintf(w, "*%x; %d %d %.1f\n", f.Data, f.Sample, f.Fixed, f.Signal)
		})
	}
	s := d.Stats()
	fmt.Fprintf(os.Stderr, "%.1f s of signal in %.2f s; %d candidates, %d messages, %d repaired\n",
		float64(s.Samples)/modes.Rate, time.Since(begin).Seconds(), s.Candidates, s.Accepted, s.Repaired)
}
