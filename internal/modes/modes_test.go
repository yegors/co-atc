package modes

import (
	"encoding/hex"
	"math"
	"math/rand"
	"testing"
	"time"
)

func msg(t *testing.T, s string) Message {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	f := Frame{Data: b}
	switch b[0] >> 3 {
	case 17, 18, 11:
		if residual(b) != 0 {
			t.Fatalf("%s: parity does not match", s)
		}
		f.Addr = uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	default:
		f.Addr = residual(b)
	}
	return Decode(f)
}

func near(t *testing.T, what string, got *float64, want, tol float64) {
	t.Helper()
	if got == nil {
		t.Errorf("%s missing, want %v", what, want)
	} else if math.Abs(*got-want) > tol {
		t.Errorf("%s = %v, want %v", what, *got, want)
	}
}

// The messages below are worked examples from "The 1090 Megahertz Riddle".
func TestPublishedExamples(t *testing.T) {
	m := msg(t, "8D4840D6202CC371C32CE0576098")
	if m.Callsign != "KLM1023" || m.Addr != 0x4840D6 {
		t.Errorf("ident: %q %06X", m.Callsign, m.Addr)
	}
	m = msg(t, "8D485020994409940838175B284F")
	near(t, "speed", m.Speed, 159.2, .1)
	near(t, "track", m.Track, 182.88, .01)
	if m.BaroRate != nil || m.GeomRate == nil || *m.GeomRate != -832 || *m.GeomDelta != 550 {
		t.Errorf("vertical data: %v %v %v", m.BaroRate, m.GeomRate, m.GeomDelta)
	}
	m = msg(t, "8DA05F219B06B6AF189400CBC33F")
	near(t, "tas", m.TAS, 375, 0)
	near(t, "heading", m.Heading, 243.98, .01)
	if m.BaroRate == nil || *m.BaroRate != -2304 {
		t.Errorf("rate %v", m.BaroRate)
	}
	m = msg(t, "8C4841753A9A153237AEF0F275BE")
	near(t, "ground speed", m.Speed, 17, 0)
	near(t, "ground track", m.Track, 92.8, .1)
	if m.OnGround == nil || !*m.OnGround || m.Altitude != nil {
		t.Error("surface message must be on the ground without an altitude")
	}
	m = msg(t, "A0001839CA3800315800007448D9") // BDS 5,0 / 6,0 style replies
	if m.Addr != 0x400940 {
		t.Errorf("DF20 address %06X", m.Addr)
	}
	m = msg(t, "A02014B400000000000000F9D514")
	if m.Altitude == nil || *m.Altitude != 32300 {
		t.Error("DF20 altitude is not 32300")
	}
	m = msg(t, "2A00516D492B80")
	if m.Squawk != "0356" {
		t.Errorf("squawk %q", m.Squawk)
	}
	m = msg(t, "A000139381951536E024D4CCF6B5") // BDS 5,0
	near(t, "roll", m.Roll, 2.1, .1)
	near(t, "true track", m.Track, 114.258, .001)
	near(t, "gs", m.Speed, 438, 0)
	near(t, "turn rate", m.TrackRate, .125, 0)
	near(t, "tas50", m.TAS, 424, 0)
	m = msg(t, "A00004128F39F91A7E27C46ADC21") // BDS 6,0
	near(t, "mag heading", m.Heading, 42.715, .001)
	near(t, "ias", m.IAS, 252, 0)
	near(t, "mach", m.Mach, .42, .001)
	if m.BaroRate == nil || *m.BaroRate != -1920 {
		t.Error("BDS 6,0 rate is not -1920")
	}
	m = msg(t, "A80004AAA74A072BFDEFC1D5CB4F") // BDS 6,0
	near(t, "mag heading", m.Heading, 110.391, .001)
	near(t, "ias", m.IAS, 259, 0)
	near(t, "mach", m.Mach, .7, .001)
	m = msg(t, "A000029C85E42F313000007047D3") // BDS 4,0
	near(t, "qnh", m.QNH, 1020, .01)
	if m.SelAlt == nil || *m.SelAlt != 3008 {
		t.Errorf("selected altitude %v", m.SelAlt)
	}
}

func TestPositions(t *testing.T) {
	e, o := msg(t, "8D40621D58C382D690C8AC2863A7"), msg(t, "8D40621D58C386435CC412692AD6")
	if *e.Altitude != 38000 {
		t.Errorf("altitude %d", *e.Altitude)
	}
	lat, lon, ok := Global(*e.CPR, *o.CPR, false, 0, 0)
	if !ok || math.Abs(lat-52.2572) > 1e-4 || math.Abs(lon-3.91937) > 1e-4 {
		t.Errorf("airborne %v %v %v", lat, lon, ok)
	}
	lat, lon = Local(*e.CPR, 52.258, 3.918)
	if math.Abs(lat-52.2572) > 1e-4 || math.Abs(lon-3.91937) > 1e-4 {
		t.Errorf("local %v %v", lat, lon)
	}
	e, o = msg(t, "8C4841753AAB238733C8CD4020B1"), msg(t, "8C4841753A8A35323FAEBDAC702D")
	lat, lon, ok = Global(*e.CPR, *o.CPR, true, 51.99, 4.375)
	if !ok || math.Abs(lat-52.32061) > 1e-3 || math.Abs(lon-4.73473) > 1e-3 {
		t.Errorf("surface %v %v %v", lat, lon, ok)
	}
	// All quarters of the globe, both forms.
	for i := 0; i < 20000; i++ {
		lat, lon := rand.Float64()*170-85, rand.Float64()*360-180
		surface := i%2 == 0
		e, o := encode(lat, lon, false, surface), encode(lat, lon, true, surface)
		gl, gn, ok := Global(e, o, i%4 < 2, lat+.2, lon+.2)
		if ok && (math.Abs(gl-lat) > 1e-4 || math.Abs(nearest(gn-lon, 0, 360))*math.Cos(lat*math.Pi/180) > 1e-3) {
			t.Fatalf("global(%v,%v,%v) = %v,%v", lat, lon, surface, gl, gn)
		}
		ll, ln := Local(e, lat+.2, lon+.2)
		if math.Abs(ll-lat) > 1e-4 || math.Abs(nearest(ln-lon, 0, 360))*math.Cos(lat*math.Pi/180) > 1e-3 {
			t.Fatalf("local(%v,%v,%v) = %v,%v", lat, lon, surface, ll, ln)
		}
	}
}

func encode(lat, lon float64, odd, surface bool) CPR {
	span, i := 360.0, 0
	if surface {
		span = 90
	}
	if odd {
		i = 1
	}
	d := span / float64(60-i)
	y := math.Floor(cprMax*mod(lat, d)/d + .5)
	d2 := span / float64(max(zones(d*(y/cprMax+math.Floor(lat/d)))-i, 1))
	x := math.Floor(cprMax*mod(lon, d2)/d2 + .5)
	return CPR{Odd: odd, Surface: surface, Lat: uint32(y) & (cprMax - 1), Lon: uint32(x) & (cprMax - 1)}
}

// Synthesises messages at random sub-sample timing and noise.
func TestDemodulator(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	want, _ := hex.DecodeString("8D4840D6202CC371C32CE0576098")
	const fine = 60 // steps per microsecond
	n := 200
	perMsg := 400 * fine
	sig := make([]float64, n*perMsg)
	pulse := func(at float64, half bool) {
		for k := 0; k < fine/2; k++ {
			sig[int(at*fine)+k] = .3
		}
	}
	for i := 0; i < n; i++ {
		base := float64(i*400) + 20 + r.Float64()*50
		for _, p := range []float64{0, 1, 3.5, 4.5} {
			pulse(base+p, true)
		}
		for b := 0; b < 112; b++ {
			at := base + 8 + float64(b)
			if want[b/8]>>(7-b%8)&1 == 0 {
				at += .5
			}
			pulse(at, true)
		}
	}
	iq := make([]complex64, len(sig)/25)
	for i := range iq { // 60 steps/µs down to 2.4 per µs
		s := 0.0
		for k := 0; k < 25; k++ {
			s += sig[i*25+k] / 25
		}
		iq[i] = complex(float32(s+.03*r.NormFloat64()), float32(.03*r.NormFloat64()))
	}
	got := 0
	d := NewDemod()
	for len(iq) > 0 {
		k := min(len(iq), 5000)
		d.Process(iq[:k], time.Now(), func(f Frame) {
			if string(f.Data) != string(want) {
				t.Errorf("wrong message %x", f.Data)
			}
			got++
		})
		iq = iq[k:]
	}
	if got < n*97/100 {
		t.Errorf("received %d of %d", got, n)
	}
}

func BenchmarkNoise(b *testing.B) {
	iq := make([]complex64, Rate/100)
	for i := range iq {
		iq[i] = complex(float32(rand.NormFloat64()*.03), float32(rand.NormFloat64()*.03))
	}
	d := NewDemod()
	for i := 0; i < b.N; i++ { // one iteration is 10 ms of signal
		d.Process(iq, time.Time{}, func(Frame) {})
	}
}

func TestIntegrity(t *testing.T) {
	for _, v := range []struct {
		tc, version, nic int
		a, b, c          bool
	}{
		{9, 2, 11, false, false, false}, {11, 0, 8, true, true, false}, {11, 1, 9, true, false, false}, {11, 2, 8, true, false, false}, {11, 2, 9, true, true, false},
		{12, 2, 7, false, false, false}, {16, 2, 3, true, true, false}, {16, 2, 2, false, true, false}, {18, 2, 0, false, false, false}, {21, 2, 10, false, false, false},
		{7, 2, 9, true, false, false}, {7, 2, 8, false, false, false}, {7, 2, 8, true, false, true}, {8, 2, 7, true, false, true}, {8, 2, 6, false, false, true}, {8, 1, 0, true, false, false},
	} {
		var m Message
		me := make([]byte, 7)
		me[0] = byte(v.tc << 3)
		if v.b {
			me[0] |= 1
		}
		extended(&m, me)
		if n := Integrity(m, v.version, v.a, v.c); n == nil || *n != v.nic {
			t.Errorf("%+v: got %v", v, n)
		}
	}
}

func TestRepeatedTargets(t *testing.T) {
	// The same position message, relabelled as sent by a ground station.
	b, _ := hex.DecodeString("8D40621D58C382D690C8AC2863A7")
	for cf, want := range map[byte]struct {
		link    string
		foreign bool
	}{2: {"tisb", false}, 5: {"tisb", true}, 6: {"adsr", false}, 1: {"", true}} {
		b[0], b[4] = 18<<3|cf, 0x58
		m := Decode(Frame{Data: b, Addr: 0x40621D})
		if m.Relay != want.link || m.NonICAO != want.foreign || m.CPR == nil || *m.Altitude != 38000 {
			t.Errorf("%d: %+v", cf, m)
		}
	}
	b[0], b[4] = 18<<3|2, 0x59 // the flag for a made-up address
	if m := Decode(Frame{Data: b, Addr: 0x40621D}); !m.NonICAO {
		t.Error("flag ignored")
	}
}
