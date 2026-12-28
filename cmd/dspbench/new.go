package main

import (
	"fmt"
	"os"
	"strconv"

	"github.com/yegors/co-atc/internal/dsp"
)

// speech out.wav amount first.cf32 [second.cf32 seconds-late]
func speech(a []string) {
	z := load(a[2])
	v := dsp.NewAMVoice(0, dsp.Auto)
	v.Clean.Amount, _ = strconv.Atoi(a[1])
	v.SetNoise(quiet(z))
	var y []complex64
	var d *dsp.Detector
	var f dsp.Feed
	late, slope := 0.0, 1.0
	if len(a) > 4 {
		y = load(a[3])
		d = dsp.NewDetector(8000)
		d.SetNoise(quiet(y))
		v.Join([]*dsp.Feed{&f})
		late, _ = strconv.ParseFloat(a[4], 64)
		if len(a) > 5 {
			slope, _ = strconv.ParseFloat(a[5], 64)
		}
	}
	var x []float32
	j := 0
	open, was, share := 0, false, 0.0
	for i := 0; i+16 <= len(z); i += 16 {
		for ; y != nil && j+16 <= len(y) && late+float64(j)/16000*slope <= float64(i)/16000; j += 16 {
			var s dsp.Soft
			d.Process(y[j:j+16], &s)
			f.Write(&s, late+float64(j-dsp.DetectorDelay)/16000*slope)
		}
		var o bool
		x, o = v.Process(z[i:i+16], float64(i)/16000, x)
		if o {
			open++
			share += v.Share[0]
		}
		if o != was && os.Getenv("V") != "" {
			fmt.Printf("%.2f %v cn0 %.1f off %.0f share %.2f\n", float64(i)/16000, o, v.CN0, v.Offset(), v.Share)
		}
		was = o
	}
	fmt.Printf("%s open %.1f s, own share %.2f, fine %.2f\n", a[0], float64(open)/1000, share/float64(open+1), f.Fine())
	save(a[0], x)
}
