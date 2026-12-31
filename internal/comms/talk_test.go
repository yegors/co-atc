package comms

import (
	"io"
	"log/slog"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/dsp"
	"github.com/yegors/co-atc/internal/history"
	"github.com/yegors/co-atc/internal/radio"
)

type call struct{ from, to, hz, cn0 float64 } // seconds, hertz, dB-Hz

// hear sends transmissions through the real demodulator and returns the turns.
func hear(calls []call, seconds float64) (out []turn) {
	r := rand.New(rand.NewSource(5))
	v := dsp.NewAMVoice(0, dsp.Auto)
	v.SetNoise(1.0 / dsp.AudioRate)
	s := splitter{done: func(t turn) { out = append(out, t) }}
	base := time.Unix(1000, 0)
	var pcm []float32
	var marks []dsp.Mark
	open := false
	for i := 0; i < int(seconds*1000); i++ {
		z := make([]complex64, msLen)
		for j := range z {
			t := float64(i*msLen+j) / dsp.AudioRate
			re, im := r.NormFloat64()*math.Sqrt(.5), r.NormFloat64()*math.Sqrt(.5)
			for _, c := range calls {
				if t >= c.from && t < c.to {
					a := math.Sqrt(math.Pow(10, c.cn0/10)/dsp.AudioRate) * (1 + .5*math.Sin(2*math.Pi*700*t)*math.Sin(2*math.Pi*2.3*t))
					sn, cs := math.Sincos(2 * math.Pi * c.hz * t)
					re, im = re+a*cs, im+a*sn
				}
			}
			z[j] = complex(float32(re), float32(im))
		}
		had := len(pcm)
		var o bool
		pcm, o = v.Process(z, float64(i)/1000, pcm)
		open = open || o
		if len(pcm) > had {
			marks = append(marks, v.Marks...)
		}
		for len(pcm) >= radio.AudioFrame {
			a := radio.Audio{Open: open, PCM: make([]int16, radio.AudioFrame), Marks: append([]dsp.Mark(nil), marks[:20]...)}
			for j := range a.PCM {
				a.PCM[j] = int16(pcm[j] * 32000)
			}
			s.add(a, base.Add(time.Duration(i+1)*time.Millisecond))
			pcm, marks, open = append(pcm[:0], pcm[radio.AudioFrame:]...), append(marks[:0], marks[20:]...), false
		}
	}
	s.flush()
	return
}

func TestTurns(t *testing.T) {
	for name, c := range map[string]struct {
		calls []call
		want  []float64 // offsets
	}{
		"answer after 80 ms":           {[]call{{.5, 2.5, 30, 60}, {2.58, 4, 110, 52}}, []float64{30, 110}},
		"answer after 400 ms":          {[]call{{.5, 2.5, 30, 60}, {2.9, 4, -85, 50}}, []float64{30, -85}},
		"answer much weaker":           {[]call{{.5, 2.5, 30, 72}, {2.6, 4.5, 95, 46}}, []float64{30, 95}},
		"no pause at all":              {[]call{{.5, 2.5, 30, 60}, {2.5, 4.5, 140, 60}}, []float64{30, 140}},
		"the same one, short break":    {[]call{{.5, 2.5, 30, 60}, {2.6, 4, 30, 60}}, []float64{30}},
		"the same one, twice":          {[]call{{.5, 2.5, 30, 60}, {3, 4.5, 30, 60}}, []float64{30, 30}},
		"three in a row":               {[]call{{.5, 2, 30, 55}, {2.1, 3.5, 90, 50}, {3.6, 5, 30, 55}}, []float64{30, 90, 30}},
		"same offset, other strength":  {[]call{{.5, 2.5, 30, 70}, {2.6, 4, 31, 50}}, []float64{30, 31}},
		"a click is no transmission":   {[]call{{.5, .7, 30, 60}, {2, 3.5, 30, 60}}, []float64{30}},
		"one long one is not divided":  {[]call{{.5, 5.5, -200, 45}}, []float64{-200}},
		"weak but steady, not divided": {[]call{{.5, 5.5, 12, 41}}, []float64{12}},
	} {
		got := hear(c.calls, 6.5)
		if len(got) != len(c.want) {
			t.Errorf("%s: %d turns, want %d", name, len(got), len(c.want))
			for _, g := range got {
				hz, _, _ := typical(g.marks)
				t.Logf("  %.2f + %.2f s, %.1f Hz", g.start.Sub(time.Unix(1000, 0)).Seconds(), float64(len(g.marks))/1000, hz)
			}
			continue
		}
		for i, g := range got {
			if hz, _, _ := typical(g.marks); math.Abs(hz-c.want[i]) > 4 {
				t.Errorf("%s: turn %d at %.1f Hz, want %.1f", name, i, hz, c.want[i])
			}
			if d := len(g.pcm)/msLen - len(g.marks); d != 0 {
				t.Errorf("%s: turn %d has %d ms of sound too much", name, i, d)
			}
		}
	}
}

// chat feeds a conversation; the aircraft are named by a word in the text.
type chat struct {
	k  talk
	id int64
	at time.Time
	t  map[int64]history.Transmission
}

func words(text string) (w Words) {
	f := strings.Fields(strings.ToLower(text))
	for i, x := range f {
		if x == "porter1" || x == "jazz2" || x == "delta3" {
			w.Named = append(w.Named, Mention{Hex: x[len(x)-1:], Callsign: strings.ToUpper(x), First: i == 0, Last: i == len(f)-1})
		}
		w.Order = w.Order || x == "turn" || x == "descend" || x == "contact"
	}
	w.Calls = len(f) > 0 && f[0] == "tower"
	return
}

func (c *chat) say(hz, db float64, text string) int64 {
	if c.t == nil {
		c.t, c.at = map[int64]history.Transmission{}, time.Unix(5000, 0)
	}
	c.id++
	t := history.Transmission{ID: c.id, At: c.at, Seconds: 2, Offset: hz, Signal: db, Freq: 118e6, Radio: "r"}
	c.at = c.at.Add(3 * time.Second)
	for _, o := range c.k.add(t) {
		c.t[o.ID] = o
	}
	if text != "" {
		n := c.t[c.id]
		n.Text = text
		for _, o := range c.k.heard(n, words(text)) {
			c.t[o.ID] = o
		}
	}
	return c.id
}

func (c *chat) pause(d time.Duration) { c.at = c.at.Add(d) }

func (c *chat) want(t *testing.T, id int64, role, from, to, how string) {
	t.Helper()
	if g := c.t[id]; g.Role != role || g.From != from || g.To != to || g.How != how {
		t.Errorf("%d %q: %s from %q to %q by %q, want %s from %q to %q by %q", id, g.Text, g.Role, g.From, g.To, g.How, role, from, to, how)
	}
}

func TestWhoSpoke(t *testing.T) {
	c := &chat{}
	a := c.say(30.1, 20, "Porter1 turn left heading 240")
	b := c.say(95, 28, "left 240")
	d := c.say(29.9, 20, "Jazz2 descend 3000")
	e := c.say(-60, 15, "3000 Jazz2")
	c.pause(20 * time.Second)
	f := c.say(30.2, 20, "Porter1 contact tower")
	g := c.say(99, 28, "so long")
	c.pause(20 * time.Second)
	h := c.say(-58, 15, "request lower")
	i := c.say(30.1, 20, "stand by")
	j := c.say(210, 9, "tower Delta3 with you")
	c.pause(time.Minute)
	l := c.say(150, 20, "hello")

	c.want(t, a, Controller, "", "1", Said) // known only after the second one
	c.want(t, b, Aircraft, "1", "", Order)
	c.want(t, d, Controller, "", "2", Said)
	c.want(t, e, Aircraft, "2", "", Said)
	c.want(t, f, Controller, "", "1", Said)
	c.want(t, g, Aircraft, "1", "", Order)
	c.want(t, h, Aircraft, "2", "", Carrier)
	c.want(t, i, Controller, "", "2", Order)
	c.want(t, j, Aircraft, "3", "", Said)
	c.want(t, l, "", "", "", "") // nobody said who this is

	if s := c.k.now(-57, 15, "r", 118e6, c.at); s.From != "2" || s.How != Carrier {
		t.Errorf("speaking now: %+v", s)
	}
	if s := c.k.now(30, 20, "r", 118e6, c.at); s.Role != Controller || s.From != "" {
		t.Errorf("speaking now: %+v", s)
	}
	if s := c.k.now(400, 20, "r", 118e6, c.at.Add(time.Minute)); s.Role != "" || s.From != "" {
		t.Errorf("a stranger must stay unknown: %+v", s)
	}
}

// An aircraft whose offset comes close to the controller's is not taken for it,
// nor the other way round.
func TestNearTheController(t *testing.T) {
	c := &chat{}
	for range 3 {
		c.say(24.5, 9, "Porter1 turn left")
		c.pause(20 * time.Second)
		c.say(24.6, 9, "Jazz2 descend")
		c.pause(20 * time.Second)
	}
	a := c.say(29.3, 23, "left Porter1")
	b := c.say(25.1, 9, "roger")
	d := c.say(29.4, 23, "roger")
	c.want(t, a, Aircraft, "1", "", Said)
	c.want(t, b, Controller, "", "1", Order)
	c.want(t, d, Aircraft, "1", "", Carrier)
}

// The oscillator of the radio warms up. What busy channels show helps on one
// where nobody has spoken for a while.
func TestClockDrift(t *testing.T) {
	clock := map[string]float64{}
	busy, other := &chat{k: talk{clock: clock}}, &chat{k: talk{clock: clock}}
	for range 6 {
		other.say(30, 20, "Porter1 turn left")
		other.pause(17 * time.Second)
		other.say(30, 20, "Jazz2 turn left")
		other.pause(17 * time.Second)
	}
	hz := 20.0
	for range 60 {
		busy.say(hz, 15, "Jazz2 turn left")
		busy.pause(7 * time.Second)
		hz += .2
	}
	other.at = busy.at.Add(2 * time.Minute)
	if x := busy.k.now(hz, 15, "r", 118e6, busy.at); x.TX != 1 {
		t.Errorf("lost while it moved: %+v", x)
	}
	if x := other.k.now(41.5, 20, "r", 118e6, other.at); x.Role != Controller {
		t.Errorf("not followed: %+v, clock %.1f Hz", x, clock["r"]*118e6)
	}
}

// Right after a start everything drifts, and no channel can tell yet.
func TestWarmingUp(t *testing.T) {
	c := &chat{k: talk{clock: map[string]float64{}}}
	at := func() float64 { return c.at.Sub(time.Unix(5000, 0)).Minutes() * 4 }
	c.say(30, 16, "Porter1 turn left")
	for range 12 {
		c.pause(12 * time.Second)
		c.say(30+at(), 16, "turn right")
		c.say(120+at(), 34, "right")
	}
	if n := len(c.k.tx); n > 2 {
		t.Errorf("%d transmitters, want 2", n)
	}
	if x := c.t[c.id-1]; x.Role != Controller {
		t.Errorf("controller not recognised: %+v", x)
	}
	if x := c.t[c.id]; x.Role == Controller {
		t.Errorf("taken for the controller: %+v", x)
	}
}

// Of a callsign only the number came through, and it fits somebody else.
func TestNumberAgainstCarrier(t *testing.T) {
	c := &chat{}
	c.say(30, 20, "Porter1 turn left")
	c.say(30, 20, "Jazz2 turn left")
	c.say(90, 30, "left Jazz2")
	c.pause(10 * time.Second)
	c.id++
	x := history.Transmission{ID: c.id, At: c.at, Seconds: 2, Offset: 91, Signal: 30, Freq: 118e6, Radio: "r"}
	c.k.add(x)
	out := c.k.heard(c.k.list[c.k.index(c.id)].t, Words{Named: []Mention{{Hex: "3", Callsign: "DELTA3", Last: true, Number: true}}})
	if x = out[len(out)-1]; x.From != "2" || x.How != Carrier {
		t.Errorf("%+v", x)
	}
}

// An aircraft turns, and its carrier moves by a hundred hertz.
func TestDopplerFollowed(t *testing.T) {
	shift := -50.0
	c := &chat{k: talk{shift: func(hex string, _ uint64) (float64, bool) { return shift, hex == "1" }}}
	c.say(30.1, 20, "Porter1 turn left")
	c.say(30, 20, "Jazz2 turn left")
	c.say(-20, 28, "left Porter1")
	c.pause(40 * time.Second)
	shift = 50
	c.want(t, c.say(81, 28, "level at 3000"), Aircraft, "1", "", Carrier)
	c.pause(40 * time.Second)
	c.want(t, c.say(-20, 28, "and us"), "", "", "", "") // where it was before the turn
}

func TestLikeness(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	say := func() []int16 {
		out := make([]int16, 3*dsp.AudioRate)
		level := 0.0
		for i := range out {
			if i%1600 == 0 {
				level = math.Max(0, r.Float64()-.3) * 9000
			}
			out[i] = int16(level * r.NormFloat64())
		}
		return out
	}
	a, b := say(), say()
	late := append(make([]int16, 260*msLen), a...)
	for i := range late {
		late[i] = late[i]/2 + int16(300*r.NormFloat64())
	}
	if s := likeness(outline(a), outline(late[:len(a)])); s < alike {
		t.Errorf("the same words, later and noisy: %.2f", s)
	}
	if s := likeness(outline(a), outline(b)); s > .7 {
		t.Errorf("different words: %.2f", s)
	}
}

// A crew on one channel is repeated on another by the ground station there.
func TestLinkedChannels(t *testing.T) {
	r := rand.New(rand.NewSource(2))
	say := func() []int16 {
		out := make([]int16, 3*dsp.AudioRate)
		level := 0.0
		for i := range out {
			if i%1600 == 0 {
				level = math.Max(0, r.Float64()-.3) * 9000
			}
			out[i] = int16(level * r.NormFloat64())
		}
		return out
	}
	last := map[int64]history.Transmission{}
	l := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	l.Words = words
	l.Changed = func(x history.Transmission) { last[x.ID] = x }
	at, id := time.Now().Add(-10*time.Minute), int64(0)
	send := func(freq uint64, hz, db float64, late time.Duration, pcm []int16) (int64, bool) {
		id++
		out, ask := l.enter(history.Transmission{ID: id, At: at.Add(late), Seconds: 3, Freq: freq, Offset: hz, Signal: db, Radio: "r", State: "pending"}, pcm)
		for _, x := range out {
			l.Changed(x)
		}
		return id, ask
	}
	text := func(id int64, s string) { l.settle(last[id], s, "") }
	const a, b = 124925000, 127000000
	for _, s := range []string{"Porter1 turn left", "Jazz2 descend 3000", "Delta3 contact tower", "Porter1 descend 5000", "Jazz2 turn right"} {
		pcm := say()
		x, ask := send(a, 25, 19, 0, pcm)
		y, again := send(b, 16, 18, 10*time.Millisecond, pcm)
		if !ask || again {
			t.Errorf("the same words must be transcribed once: %v %v", ask, again)
		}
		text(x, s)
		if last[y].Text != s || last[y].Same != x {
			t.Errorf("not shared: %+v", last[y])
		}
		at = at.Add(20 * time.Second)
	}
	for _, order := range []bool{true, false} { // whichever ends first
		pcm := say()
		var crew, relay int64
		if order {
			crew, _ = send(a, 430, 38, 0, pcm)
			relay, _ = send(b, 16, 18, 260*time.Millisecond, pcm)
			text(crew, "with you Delta3")
		} else {
			relay, _ = send(b, 16, 18, 260*time.Millisecond, pcm)
			crew, _ = send(a, 430, 38, 0, pcm)
			text(relay, "with you Delta3")
		}
		if x := last[crew]; x.Role != Aircraft || x.From != "3" || x.Same != 0 || x.Text == "" {
			t.Errorf("crew: %+v", x)
		}
		if x := last[relay]; x.Role != Aircraft || x.From != "3" || x.Same != crew || x.Text == "" {
			t.Errorf("the ground station only repeats: %+v", x)
		}
		at = at.Add(30 * time.Second)
	}
	pcm := say()
	x, _ := send(b, 16, 18, 0, pcm)
	if last[x].Role != Controller || last[x].Same != 0 {
		t.Errorf("its own controller again: %+v", last[x])
	}

	// After a start the conversation goes on.
	n := New(nil, l.log)
	n.Words = func(string) Words { return Words{} } // nobody is in range yet
	n.Before = func() (out []history.Transmission) {
		for i := id; i > 0; i-- {
			out = append(out, last[i])
		}
		return
	}
	n.recall()
	if s := n.talk(a).now(25, 19, "r", a, at); s.Role != Controller {
		t.Errorf("controller forgotten: %+v", s)
	}
	if s := n.talk(a).now(431, 38, "r", a, at); s.From != "3" || s.How != Carrier {
		t.Errorf("aircraft forgotten: %+v", s)
	}
}
