// Package assets holds the reference data built into the program. The files
// are mapped from the executable, so only the parts that are read use memory.
package assets

import _ "embed"

var (
	//go:embed aircraft.csv
	Aircraft string // sorted by address
	//go:embed airlines.dat
	Airlines string
	//go:embed airports.csv
	Airports string
	//go:embed runways.csv
	Runways string
	//go:embed wmm.cof
	Magnetic string // World Magnetic Model 2025, NOAA, public domain
	//go:embed navaids.csv
	Navaids string
	//go:embed airport-frequencies.csv
	Frequencies string
)
