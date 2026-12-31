package acars

import (
	"strings"
	"testing"
	"time"
)

var airports = Reader{Airport: func(c string) (string, bool) {
	n, ok := map[string]string{"CYYZ": "Toronto Pearson", "CYYC": "Calgary", "KRSW": "Fort Myers", "KJFK": "New York JFK", "PANC": "Anchorage", "KORD": "Chicago O'Hare", "EGLL": "London Heathrow", "VHHH": "Hong Kong", "YYZ": "Toronto Pearson", "KBOS": "Boston"}[c]
	return n, ok
}}

// Real messages, received near Toronto.
func TestRead(t *testing.T) {
	for _, c := range []struct {
		label, text, kind, summary string
		facts                      map[string]string
	}{
		{"BA", "/YYZE2YA.AT1.N2497368846047009486", "atc", "Crew: WILCO", map[string]string{"Unit": "Toronto Centre", "Sent": "06:01:07Z", "Answers message": "2"}},
		{"H1", "#M1B/B0 CZYZ.AFN/FMHFLE629,.C-FLQO,,052837/FPON43448W080013,1/FCOATC,01/FCOADS,01D29F", "atc", "Logs on to Toronto Centre for CPDLC and ADS-C", map[string]string{"Flight": "FLE629"}},
		{"H1", "#M1BPOSN43395W079209,SIKBO,054314,330,MIVOK,055301,IPTOS,M58,24890,801,777/TS054314,2712266542", "position", "Over SIKBO at 05:43:14Z FL330, next MIVOK at 05:53:01Z", map[string]string{"Wind": "248°/90 kt", "Outside air": "-58 °C"}},
		{"H1", "#DFBPOSJA16KZ175 KJFKPANC271226053251\n  660ER 606NCAA0315\nWN44 47W 7942905325138000-53254 85178000 533", "position", "KJFK → PANC, 38000 ft at 05:32:51Z", map[string]string{}},
		{"SA", "0LH0532332S", "link", "HF link lost at 05:32:33Z", map[string]string{"Available": "VDL mode 2, Satcom"}},
		{"80", "002N44058W078176250          HI EMILY, CAN YOU MAKE\nSURE WE HAVE A WORKING\nGPU", "company", "HI EMILY, CAN YOU MAKE SURE WE HAVE A WORKING GPU", map[string]string{"Position": "N44°05.8′ W078°17.6′"}},
		{"83", "001PR27063359N4347.2W07929.60301580003", "position", "Position report at 06:33:59Z", map[string]string{"Position": "N43°47.2′ W079°29.6′"}},
		{"4T", "EAA RV1649/26/27 YYZ 0549Z", "movement", "ETA YYZ 05:49Z", map[string]string{"Flight": "RV1649"}},
		{"H1", "#DFBA320,001552,1,1,TB000000/REP002,01,01,1/CCC-GFCH,DEC27,044302,KRSW,CYYZ,1667/C0SC055048550007/C106,55701,5000,42,0010,0,0100,42,X/CEN224,36982,259,799,5296,258,C32055/CNN234,37004,259,799,5296,258/EC697465,", "performance", "Cruise performance report, KRSW → CYYZ, 36982 ft, Mach .799, 53.0 t", map[string]string{"Report": "002"}},
		{"H1", "#T1B-\nMSG 3100802 A 0512 27DEC26 ES H\nOC 0512 27DEC26 : - -\nMSG 3113830 A 0512 27DEC26 ES H\nOC 0512 27DEC26 : - -\nMSG 3457901 A 0512 27DEC26 ES H\nOC 0512 27DEC26 : - -\nMSG 3457902 A 0512 27DEC26 ES H\nOC", "maintenance", "4 maintenance messages: Instruments and recording, Navigation", map[string]string{}},
	} {
		m := airports.Read(c.label, c.text, true)
		if m.Kind != c.kind || m.Summary != c.summary {
			t.Errorf("%s %.30q: got %s %q, want %s %q", c.label, c.text, m.Kind, m.Summary, c.kind, c.summary)
		}
		for k, v := range c.facts {
			got := ""
			for _, f := range m.Facts {
				if f.Name == k {
					got = f.Value
				}
			}
			if got != v {
				t.Errorf("%.30q: %s is %q, want %q", c.text, k, got, v)
			}
		}
	}
}

func TestDamagedControllerMessage(t *testing.T) {
	if m := airports.Read("BA", "/YYZE2YA.AT1.N2497368846047009487", true); !strings.Contains(m.Summary, "checksum") {
		t.Error(m.Summary)
	}
}

// A message in three parts, one heard twice and out of order, and compressed.
func TestJoin(t *testing.T) {
	parts := map[string]string{
		"U83A": "T32!<</8/hTIB9NY-;!'s.16q5oeo!AAs|D,Sbr*&.m\"Q$oj!*QdlTh*13IV=tPDE=F5YgQ@.%BJ4>cs67VMOcj5kCjBV<O)-Hu6NEA1UAV2rZu=`Lh8)X]+FVq_FC'ffB9\"^Z]Nd+mDK_0H@^E\"i9nGqnM9^\\jit`u2gY6)Qcg>m+S)$uD%YO[E.[f>8ES4^J7@9`/anM^^hnu)Fl",
		"U83B": ">XCc4T6D94WI57ro*Zp\\9i[P3f],mm9l*fM-sS%9]Zp!7%]<)1I.sl2A*3<8BZd86X5Jd+[DfX2A+%?8SCX%c.!>R7HT>LcZ3Wo%ihD^8)!\\J`'.\"oG:N&PksuuG4^%MiTp`J=^M:>-D-<BbPb(m%(Am8l1uI/<qm\\WBC0]Y2Eq>0TO_^3ii&m#M]C@Y_O),[d?B[jKE[@XEJ=11HQ",
		"U83C": "!C<L'KM:3Y$nT,R!n,0P]:P9:FESP/UPFd,Naib]P/'Z.OsT!2s9OuEH-\"7g>)6]@`3%p*c%WZ1UIo8XBAd+9J1'0IA<g]43iCV<;K;gf.=&$p);s\\gSn]f]NF87gTW3\"$_.fI[Zo^?S;s6A!<<*\"",
	}
	var j Joiner
	now := time.Now()
	add := func(n string, more bool, id int64) (int64, string, bool, bool) {
		first, text, _, missing, again := j.Add(Part{Reg: "B-LXP", Number: n, Text: parts[n], More: more, Time: now}, id)
		return first, text, missing, again
	}
	add("U83A", true, 1)
	if _, _, missing, _ := add("U83C", false, 2); !missing {
		t.Error("the hole was not noticed")
	}
	if _, _, _, again := add("U83A", true, 3); !again {
		t.Error("the repetition was not noticed")
	}
	first, text, missing, _ := add("U83B", true, 4)
	if first != 1 || missing {
		t.Error("the message is not complete", first, missing)
	}
	m := airports.Read("MA", text, true)
	if m.Summary != "Normal Landing Gear Retraction, CYYZ → VHHH" || !strings.HasPrefix(m.Open, "A350,000884,") {
		t.Errorf("%q %.60q", m.Summary, m.Open)
	}
}

// Controller messages with parameters, written by the encoder below.
func TestPhrases(t *testing.T) {
	var b bits
	b.put(1, 1).put(0, 1).put(0, 1).put(5, 6)                // more phrases, no reference, no time, number 5
	b.put(20, 8).put(6, 3).put(370-30, 10)                   // CLIMB TO AND MAINTAIN FL370
	b.put(0, 2).put(130, 8).put(0, 3).put(4, 3).str("SIKBO") // one more: REPORT PASSING SIKBO
	c, ok := readCPDLC(b.bytes(), false)
	if got := strings.Join(c.phrases, " / "); !ok || c.id != 5 || got != "CLIMB TO AND MAINTAIN FL370 / REPORT PASSING SIKBO" {
		t.Error(ok, c.id, got)
	}
	b = bits{}
	b.put(0, 3).put(1, 6).put(117, 8).put(0, 1).str("CZUL").put(0, 3).put(1, 2).put(132525-117000, 15)
	if c, ok = readCPDLC(b.bytes(), false); !ok || c.phrases[0] != "CONTACT CZUL CENTER 132.525" {
		t.Error(ok, c.phrases)
	}
}

type bits []byte

func (b *bits) put(v, n int) *bits {
	for n--; n >= 0; n-- {
		*b = append(*b, byte(v>>n&1))
	}
	return b
}
func (b *bits) str(s string) *bits {
	for _, c := range s {
		b.put(int(c), 7)
	}
	return b
}
func (b bits) bytes() []byte {
	out := make([]byte, (len(b)+7)/8)
	for i, v := range b {
		out[i/8] |= v << (7 - i%8)
	}
	return out
}

func TestPlaces(t *testing.T) {
	for in, want := range map[string]string{"N43395W079209": "N43°39.5′ W079°20.9′", "N4335.86 W07922.00": "N43°35.9′ W079°22.0′", "4339.2N 7959.2W": "N43°39.2′ W079°59.2′", "N 43.306 W 79.361": "N43°18.4′ W079°21.7′"} {
		lat, lon, ok := place(in)
		if got := spot(lat, lon); !ok || got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// The answer to a compressed message is a header alone. Nothing is missing.
func TestCompressedReceipt(t *testing.T) {
	if m := airports.Read("MA", `T.0&HDeF/k7Kq=$ff(zZV+uf|`, false); m.Summary != "Receipt for a compressed message" {
		t.Error(m.Summary)
	}
}
