package cloud

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAircraft(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ac":[{"hex":"c01234","flight":"ACA1    ","alt_baro":"ground","lat":43.6,"lon":-79.6,"seen":1.5,"seen_pos":2},
			{"hex":"~29a1b2","alt_baro":100},{"hex":"abcdef","alt_baro":3200}]}`)
	}))
	defer srv.Close()
	base = srv.URL + "/%.3f/%.3f/%d"
	l, err := Aircraft(context.Background(), 43, -79, 50)
	if err != nil || len(l) != 2 {
		t.Fatal(l, err)
	}
	if a := l[0]; a.Callsign != "ACA1" || !*a.OnGround || a.Alt != nil || a.PosAt.After(a.Seen) {
		t.Errorf("%+v", a)
	}
	if a := l[1]; *a.Alt != 3200 || *a.OnGround || a.Lat != nil {
		t.Errorf("%+v", a)
	}
}
