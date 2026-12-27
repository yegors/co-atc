// Package ref answers questions about things that do not move: airports,
// runways, navaids, airlines and aircraft registrations.
package ref

import "math"

const (
	earthNM = 3440.065
	rad     = math.Pi / 180
)

// Distance returns nautical miles between two points.
func Distance(lat1, lon1, lat2, lon2 float64) float64 {
	a := math.Sin((lat2 - lat1) * rad / 2)
	b := math.Sin((lon2 - lon1) * rad / 2)
	h := a*a + math.Cos(lat1*rad)*math.Cos(lat2*rad)*b*b
	return 2 * earthNM * math.Asin(math.Min(1, math.Sqrt(h)))
}

// Bearing returns the initial true course from the first point to the second.
func Bearing(lat1, lon1, lat2, lon2 float64) float64 {
	d := (lon2 - lon1) * rad
	y := math.Sin(d) * math.Cos(lat2*rad)
	x := math.Cos(lat1*rad)*math.Sin(lat2*rad) - math.Sin(lat1*rad)*math.Cos(lat2*rad)*math.Cos(d)
	return Wrap(math.Atan2(y, x) / rad)
}

// Project returns the point a distance away along a course.
func Project(lat, lon, course, nm float64) (float64, float64) {
	d, c, la := nm/earthNM, course*rad, lat*rad
	la2 := math.Asin(math.Sin(la)*math.Cos(d) + math.Cos(la)*math.Sin(d)*math.Cos(c))
	lo2 := lon*rad + math.Atan2(math.Sin(c)*math.Sin(d)*math.Cos(la), math.Cos(d)-math.Sin(la)*math.Sin(la2))
	return la2 / rad, math.Mod(lo2/rad+540, 360) - 180
}

// Wrap brings an angle into 0..360.
func Wrap(deg float64) float64 {
	deg = math.Mod(deg, 360)
	if deg < 0 {
		deg += 360
	}
	return deg
}

// Turn returns the smallest signed angle from a to b, -180..180.
func Turn(a, b float64) float64 { return math.Mod(b-a+540+360, 360) - 180 }
