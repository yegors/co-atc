package main

import (
	"encoding/binary"
	"fmt"
	"github.com/yegors/co-atc/internal/modes"
	"io"
	"os"
	"time"
)

func adsb(files []string) {
	type key struct {
		d  string
		ms int64
	}
	var all []map[key]bool
	for _, p := range files {
		f, _ := os.Open(p)
		d := modes.NewDemod()
		b, _ := io.ReadAll(f)
		n := len(b) / 4
		iq := make([]complex64, n)
		for i := range iq {
			iq[i] = complex(float32(int16(binary.LittleEndian.Uint16(b[4*i:])))/32768, float32(int16(binary.LittleEndian.Uint16(b[4*i+2:])))/32768)
		}
		m := map[key]bool{}
		ac := map[uint32]int{}
		c := 0
		es := 0
		for i := 0; i+4800 <= n; i += 4800 {
			d.Process(iq[i:i+4800], time.Now(), func(fr modes.Frame) {
				c++
				m[key{string(fr.Data), 0}] = true
				ac[fr.Addr]++
				if fr.Data[0]>>3 == 17 {
					es++
				}
			})
		}
		fmt.Println(p, "msgs", c, "ES", es, "unique", len(m), "aircraft", len(ac), fmt.Sprintf("%+v", d.Stats()))
		all = append(all, m)
	}
	u := map[key]bool{}
	for _, m := range all {
		for k := range m {
			u[k] = true
		}
	}
	fmt.Println("union unique", len(u))
}
