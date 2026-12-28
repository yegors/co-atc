package weather

import (
	"testing"
	"time"

	"github.com/yegors/co-atc/internal/ref"
)

func TestOutages(t *testing.T) {
	navaids := []ref.Navaid{{Ident: "YTP", KHz: 116550}, {Ident: "YYZ", KHz: 112150}, {Ident: "ZDH", KHz: 385}, {Ident: "YTP", KHz: 113000}, {Ident: "KZ", KHz: 248}}
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	got := Outages([]string{
		"G4225/26 NOTAMR G4208/26\r Q) CZYZ/QNVAS/IV/BO/AE/000/999/4340N07940W025\r A) CYYZ B) 2612011710 C) 2703012359\r E) PEARSON (TORONTO/LBP INTL) VOR YTP 116.55MHZ U/S",
		"D1/26 NOTAMN Q) X A) CYYZ B) 2612142000 C) 2612200000EST E) ZDH NDB 385KHZ UNSERVICEABLE",
		"D2/26 NOTAMN Q) X A) CYYZ B) 2612142000 C) 2612200000 E) NDB KZ U/S", // over
		"D5657/26 NOTAMR D5545/26\r Q) X\r A) CYYZ B) 2612141954 C) 2612282359EST\r E) ILS GP RWY 33L U/S",
		"D5730/26 NOTAMR Q) X A) CYYZ B) 2612252339 C) PERM E) MISSED APCH: 3000 TO INTERCEPT OUTBOUND YYZ RDL\r 189 TO PETVO \r ILS RWY 33L MINIMA TO READ: 1048",
	}, navaids, now)
	if len(got) != 2 || len(got[0]) != 1 || len(got[2]) != 1 {
		t.Fatalf("%+v", got)
	}
	o := got[0][0]
	if o.NOTAM != "G4225/26" || o.Part != "VOR" || !o.From.Equal(time.Date(2026, 12, 1, 17, 10, 0, 0, time.UTC)) || !o.To.Equal(time.Date(2027, 3, 1, 23, 59, 0, 0, time.UTC)) || o.Estimated {
		t.Errorf("%+v", o)
	}
	if o := got[2][0]; !o.Estimated || o.Part != "NDB" {
		t.Errorf("%+v", o)
	}
}
