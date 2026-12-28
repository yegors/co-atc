package ref

import (
	"math"
	"strings"
	"sync"
	"time"

	"github.com/yegors/co-atc/assets"
)

// The World Magnetic Model of NOAA and the British Geological Survey: a sum of
// spherical harmonics whose coefficients drift in time. The equations are from
// its technical report (public domain).
const magneticDegree = 12

type magnetic struct {
	epoch        float64
	g, h, gt, ht [magneticDegree + 1][magneticDegree + 1]float64
}

var magneticModel = sync.OnceValue(func() (m magnetic) {
	for i, line := range strings.Split(assets.Magnetic, "\n") {
		f := strings.Fields(line)
		if i == 0 {
			m.epoch = num(f[0])
		} else if len(f) == 6 {
			n, k := int(num(f[0])), int(num(f[1]))
			m.g[n][k], m.h[n][k], m.gt[n][k], m.ht[n][k] = num(f[2]), num(f[3]), num(f[4]), num(f[5])
		}
	}
	return
})

// Declination returns the angle from true to magnetic north, east positive.
// The model is made for 2025 to 2030 and slowly loses accuracy after that.
func Declination(lat, lon, altitudeFt float64, at time.Time) float64 {
	year := float64(at.Year()) + float64(at.YearDay()-1)/365.25
	return declination(lat, lon, altitudeFt*.0003048, year)
}

func declination(lat, lon, km, year float64) float64 {
	m := magneticModel()
	dt := year - m.epoch
	lat = math.Max(-89.999, math.Min(89.999, lat)) // the direction is undefined at the poles
	// From the ellipsoid (WGS 84) to a sphere.
	const a, e2, re = 6378.137, 0.00669437999014, 6371.2
	sin, cos := math.Sincos(lat * rad)
	rc := a / math.Sqrt(1-e2*sin*sin)
	p, z := (rc+km)*cos, (rc*(1-e2)+km)*sin
	r := math.Hypot(p, z)
	sp, cp := z/r, p/r // sine and cosine of the geocentric latitude

	// Legendre functions, Schmidt semi-normalised, and their derivatives with
	// respect to latitude.
	var P, D [magneticDegree + 1][magneticDegree + 1]float64
	P[0][0] = 1
	for n := 1; n <= magneticDegree; n++ {
		for k := 0; k <= n; k++ {
			switch {
			case k == n:
				f := 1.0
				if n > 1 {
					f = math.Sqrt(float64(2*n-1) / float64(2*n))
				}
				P[n][n] = f * cp * P[n-1][n-1]
				D[n][n] = f * (cp*D[n-1][n-1] - sp*P[n-1][n-1])
			default:
				q := math.Sqrt(float64(n*n - k*k))
				b, bd := 0.0, 0.0
				if n > 1 {
					w := math.Sqrt(float64((n-1)*(n-1) - k*k))
					b, bd = w*P[n-2][k], w*D[n-2][k]
				}
				P[n][k] = (float64(2*n-1)*sp*P[n-1][k] - b) / q
				D[n][k] = (float64(2*n-1)*(sp*D[n-1][k]+cp*P[n-1][k]) - bd) / q
			}
		}
	}
	var north, east, down float64 // geocentric
	for n := 1; n <= magneticDegree; n++ {
		s := math.Pow(re/r, float64(n+2))
		for k := 0; k <= n; k++ {
			g, h := m.g[n][k]+dt*m.gt[n][k], m.h[n][k]+dt*m.ht[n][k]
			sk, ck := math.Sincos(float64(k) * lon * rad)
			north -= s * (g*ck + h*sk) * D[n][k]
			east += s * float64(k) * (g*sk - h*ck) * P[n][k] / cp
			down -= s * float64(n+1) * (g*ck + h*sk) * P[n][k]
		}
	}
	tilt := math.Asin(sp) - lat*rad
	north = north*math.Cos(tilt) - down*math.Sin(tilt)
	return math.Atan2(east, north) / rad
}
