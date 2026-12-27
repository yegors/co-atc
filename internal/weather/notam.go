package weather

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/yegors/co-atc/internal/ref"
)

const (
	navaidKind = `(VOR/DME|VOR-DME|VORTAC|VOR|DME|NDB|TACAN|LOC|ILS)`
	outOfUse   = `(?:U/S|UNSERVICEABLE|OUT OF SERVICE|NOT AVBL|NOT AVAILABLE|INOP|OFF THE AIR|DECOMMISSIONED|WITHDRAWN)`
)

var (
	// "VOR YTP 116.55MHZ U/S", "YTP VOR U/S", "NDB (ZDH) 385KHZ UNSERVICEABLE"
	outageAfter  = regexp.MustCompile(`\b` + navaidKind + `\b[ (:']{1,3}([A-Z]{1,4})\b([^;]{0,40}?)(?:\b|\s)` + outOfUse)
	outageBefore = regexp.MustCompile(`\b([A-Z]{1,4})\b[ )(:']{1,3}` + navaidKind + `\b([^;]{0,40}?)(?:\b|\s)` + outOfUse)
	notamID      = regexp.MustCompile(`^\s*([A-Z]\d+/\d+)`)
	notamItem    = regexp.MustCompile(`(?:^|\s)([A-G])\) `)
	megahertz    = regexp.MustCompile(`(\d{3}\.\d+) ?MHZ|(\d{3,4}) ?KHZ`)
)

func notamTime(s string) time.Time {
	if len(s) < 10 {
		return time.Time{}
	}
	t, _ := time.Parse("0601021504", s[:10])
	return t
}

// Outages finds the navaids that notices declare out of service. Navaids are
// told apart by identifier and, where the notice gives it, frequency. Notices
// that have ended are left out.
func Outages(notams []string, navaids []ref.Navaid, now time.Time) map[int][]ref.Outage {
	out := map[int][]ref.Outage{}
	for _, raw := range notams {
		text := strings.ToUpper(strings.Join(strings.Fields(raw), " "))
		items := map[string]string{}
		marks := notamItem.FindAllStringSubmatchIndex(text, -1)
		for i, m := range marks {
			end := len(text)
			if i+1 < len(marks) {
				end = marks[i+1][0]
			}
			if k := text[m[2]:m[3]]; items[k] == "" {
				items[k] = strings.TrimSpace(text[m[1]:end])
			}
		}
		o := ref.Outage{Text: items["E"], From: notamTime(items["B"])}
		if m := notamID.FindStringSubmatch(text); m != nil {
			o.NOTAM = m[1]
		}
		switch end := items["C"]; {
		case strings.HasPrefix(end, "PERM"):
			o.Permanent = true
		default:
			o.To, o.Estimated = notamTime(end), strings.HasSuffix(end, "EST")
			if !o.To.IsZero() && !o.Estimated && now.After(o.To) {
				continue // an estimated end needs a new notice to take effect
			}
		}
		found := outageAfter.FindAllStringSubmatch(o.Text, -1)
		for _, m := range outageBefore.FindAllStringSubmatch(o.Text, -1) {
			found = append(found, []string{m[0], m[2], m[1], m[3]})
		}
		for _, m := range found {
			khz := 0.0
			if f := megahertz.FindStringSubmatch(m[3]); f != nil {
				if khz, _ = strconv.ParseFloat(f[1]+f[2], 64); f[1] != "" {
					khz *= 1000
				}
			}
			for i, n := range navaids {
				if n.Ident != m[2] || khz != 0 && math.Abs(n.KHz-khz) > 1 {
					continue
				}
				known := false
				for _, have := range out[i] {
					known = known || have.NOTAM == o.NOTAM && have.Part == m[1]
				}
				if !known {
					o.Part = m[1]
					out[i] = append(out[i], o)
				}
			}
		}
	}
	return out
}
