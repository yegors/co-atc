package ref

import (
	"strings"
	"sync"

	"github.com/yegors/co-atc/assets"
)

var airportNames = sync.OnceValue(func() map[string]string {
	m := map[string]string{}
	table(assets.Airports, func(get func(string) string) {
		kind := get("type")
		if kind == "closed" || kind == "balloonport" || kind == "heliport" {
			return
		}
		name := get("municipality")
		if name == "" || kind == "large_airport" {
			name = get("name")
		}
		name = strings.NewReplacer(" International Airport", "", " Airport", "").Replace(name)
		if id := get("ident"); len(id) == 4 {
			m[strings.Clone(id)] = name
		}
		if id := get("iata_code"); len(id) == 3 && (kind == "large_airport" || m[id] == "") {
			m[strings.Clone(id)] = name
		}
	})
	return m
})

// AirportName gives the short name for an ICAO or IATA code, worldwide.
func AirportName(code string) (string, bool) {
	n, ok := airportNames()[code]
	return n, ok
}
