package radio

import (
	"syscall"
	"time"
)

// clock tells when each sample was taken, and notices samples the radio never
// delivered.
//
// A block can arrive late but never early, so the least delayed blocks of the
// last moments show how the count of samples lines up with the time of day.
// On all three radios that lower edge stays within 0.3 ms. If it moves up and
// stays there, that much signal is missing: a radio on a crowded USB bus skips
// samples without telling.
type clock struct {
	rate   float64
	origin time.Time
	n      float64       // samples since origin, including lost ones
	win    [9]float64    // least delay in each past window; the last is being filled
	from   [9]float64    // n when each window began
	filled int           // complete windows
	begun  time.Duration // start of the current window
}

const (
	clockWindow = 250 * time.Millisecond
	settled     = 4      // windows a delay must last to count as a loss
	skipLimit   = 0.0005 // seconds; shorter losses cannot be told from delays
	// usbDelay is how much later than captured the least delayed block may
	// arrive: buffers in the radio and the USB transfer itself.
	usbDelay = 0.002
)

// arrive records a block of count samples, before which lost samples were
// dropped in this computer. It returns the time of the block's first sample.
// skipped is the number of samples found missing, which happened after sample
// number good.
func (c *clock) arrive(at time.Time, rate uint32, count, lost int) (first time.Time, skipped int, good float64) {
	if c.origin.IsZero() {
		c.rate, c.origin = float64(rate), at.Add(-time.Duration(float64(count)/float64(rate)*1e9))
		c.win[len(c.win)-1] = 1e9
	}
	c.n += float64(count + lost)
	now := at.Sub(c.origin)
	const last = len(c.win) - 1
	if now-c.begun >= clockWindow && c.win[last] < 1e9 {
		copy(c.win[:], c.win[1:])
		copy(c.from[:], c.from[1:])
		c.win[last], c.from[last], c.begun = 1e9, c.n-float64(count), now
		c.filled = min(c.filled+1, last)
	}
	c.win[last] = min(c.win[last], now.Seconds()-c.n/c.rate)
	if c.filled == last {
		before, after := 1e9, 1e9
		for i, v := range c.win[:last] {
			if i < last-settled {
				before = min(before, v)
			} else {
				after = min(after, v)
			}
		}
		if gap := after - before; gap > skipLimit {
			// The loss was in the window before the first one that is late
			// throughout: that one still began on time.
			good = c.from[last-settled-1]
			skipped = int(gap * c.rate)
			c.n += float64(skipped)
			for i := last - settled; i <= last; i++ {
				c.win[i] -= gap
			}
		}
	}
	return c.time(c.n - float64(count)), skipped, good
}

// time returns when sample number n was taken.
func (c *clock) time(n float64) time.Time {
	low := 1e9
	for _, v := range c.win[len(c.win)-1-min(c.filled, settled):] {
		low = min(low, v)
	}
	return c.origin.Add(time.Duration((n/c.rate + low) * 1e9))
}

// ready reports whether enough has arrived for a good estimate.
func (c *clock) ready() bool { return c.filled >= settled }

// clockError is the kernel's bound on how wrong the computer's clock is, in
// seconds. ok is false if no time server is keeping it right.
func clockError() (sec float64, ok bool) {
	var t syscall.Timex
	state, err := syscall.Adjtimex(&t)
	const unsynced = 0x40
	if err != nil || state == 5 || t.Status&unsynced != 0 {
		return 0, false
	}
	return float64(t.Maxerror) / 1e6, true
}
