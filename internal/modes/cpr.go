package modes

import "math"

const cprMax = 1 << 17

// zones returns the number of longitude zones at a latitude.
func zones(lat float64) int {
	lat = math.Abs(lat)
	switch {
	case lat == 0:
		return 59
	case lat > 87:
		return 1
	}
	c := math.Cos(math.Pi / 180 * lat)
	return int(2 * math.Pi / math.Acos(1-(1-math.Cos(math.Pi/30))/(c*c)))
}

func mod(a, b float64) float64 { return a - b*math.Floor(a/b) }

// Global resolves a position from an even and an odd message. newestOdd says
// which arrived last. Surface positions repeat every 90 degrees, so they also
// need a reference location to pick the right one.
func Global(even, odd CPR, newestOdd bool, refLat, refLon float64) (lat, lon float64, ok bool) {
	if even.Surface != odd.Surface {
		return 0, 0, false
	}
	span := 360.0
	if even.Surface {
		span = 90
	}
	ye, yo := float64(even.Lat)/cprMax, float64(odd.Lat)/cprMax
	xe, xo := float64(even.Lon)/cprMax, float64(odd.Lon)/cprMax
	j := math.Floor(59*ye - 60*yo + 0.5)
	latE := span / 60 * (mod(j, 60) + ye)
	latO := span / 59 * (mod(j, 59) + yo)
	if even.Surface {
		latE, latO = nearest(latE, refLat, 90), nearest(latO, refLat, 90)
	} else {
		latE, latO = nearest(latE, 0, 360), nearest(latO, 0, 360)
	}
	if math.Abs(latE) > 90 || math.Abs(latO) > 90 || zones(latE) != zones(latO) {
		return 0, 0, false
	}
	nl := zones(latE)
	m := math.Floor(xe*float64(nl-1) - xo*float64(nl) + 0.5)
	if newestOdd {
		n := float64(max(nl-1, 1))
		lat, lon = latO, span/n*(mod(m, n)+xo)
	} else {
		n := float64(max(nl, 1))
		lat, lon = latE, span/n*(mod(m, n)+xe)
	}
	if even.Surface {
		lon = nearest(lon, refLon, 90)
	}
	return lat, nearest(lon, 0, 360), true
}

// Local resolves a single message against a location known to be within half
// a zone: about 180 nautical miles in the air, 45 on the ground.
func Local(c CPR, refLat, refLon float64) (lat, lon float64) {
	span, i := 360.0, 0
	if c.Surface {
		span = 90
	}
	if c.Odd {
		i = 1
	}
	y, x := float64(c.Lat)/cprMax, float64(c.Lon)/cprMax
	d := span / float64(60-i)
	lat = d * (math.Floor(refLat/d-y+0.5) + y)
	d = span / float64(max(zones(lat)-i, 1))
	lon = d * (math.Floor(refLon/d-x+0.5) + x)
	return lat, nearest(lon, 0, 360)
}

// nearest shifts v by whole periods to be as close to ref as possible.
func nearest(v, ref, period float64) float64 {
	return v - period*math.Round((v-ref)/period)
}
