package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func at(s string) time.Time {
	loc, err := time.LoadLocation("Europe/Oslo")
	if err != nil {
		panic(err)
	}
	t, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
	if err != nil {
		panic(err)
	}
	return t
}

func TestOSMHours(t *testing.T) {
	// 2026-12-21 is a Monday.
	for _, c := range []struct {
		spec, when string
		open       bool
		closes     string
	}{
		{"24/7", "2026-12-21 04:00", true, ""},
		{"Mo-Su 12:00-24:00", "2026-12-21 23:59", true, "Tue 00:00"},
		{"Mo-Su 00:00-24:00", "2026-12-21 23:59", true, ""},
		{"Mo-Fr 15:00-01:30", "2026-12-22 01:00", true, "Tue 01:30"},
		{"Mo-Fr 15:00-01:30", "2026-12-22 01:30", false, ""},
		{"Mo-Fr 15:00-01:30", "2026-12-26 01:00", true, "Sat 01:30"}, // Friday night
		{"Mo-Fr 15:00-01:30", "2026-12-21 01:00", false, ""},         // Sunday night
		{"Su-Mo 15:00-01:30; Tu-Fr 15:00-03:30; Sa 13:00-03:30", "2026-12-24 03:00", true, "Thu 03:30"},
		{"Mo-Th 12:00-23:00, Fr,Sa 12:00-02:00", "2026-12-26 20:00", true, "Sun 02:00"},
		{"Mo-Su 12:00-14:00,17:00-23:00", "2026-12-21 15:00", false, ""},
		{"Mo-Su 12:00-14:00,17:00-23:00", "2026-12-21 18:00", true, "Mon 23:00"},
		{"Mo-Su 12:00-23:00; Mo off", "2026-12-21 18:00", false, ""},
		{"Mo-Su 12:00-23:00; Dec 24-26 off", "2026-12-25 18:00", false, ""},
		{"Mo-Su 12:00-23:00; Dec 24-26 off", "2026-12-27 18:00", true, "Sun 23:00"},
		{"Oct-Mar: Mo-Su 16:00-22:00; Apr-Sep: Mo-Su 12:00-23:00", "2026-12-21 13:00", false, ""},
		{"Oct-Mar: Mo-Su 16:00-22:00; Apr-Sep: Mo-Su 12:00-23:00", "2026-07-20 13:00", true, "Mon 23:00"},
		{"Fr-Mo 12:00-20:00; PH off", "2026-12-21 13:00", true, "Mon 20:00"},
		{"18:00+", "2026-12-21 21:00", true, "Tue 00:00"},
		{"18:00+", "2026-12-22 01:00", false, ""},
		{"Mo-Su 18:00-26:00", "2026-12-22 01:00", true, "Tue 02:00"},
	} {
		h, err := parseOSMHours(c.spec)
		if err != nil {
			t.Errorf("%q: %v", c.spec, err)
			continue
		}
		open, closes := openAt(h, at(c.when))
		got := ""
		if !closes.IsZero() {
			got = closes.Format("Mon 15:04")
		}
		if open != c.open || got != c.closes {
			t.Errorf("%q at %s: got %v %q, want %v %q", c.spec, c.when, open, got, c.open, c.closes)
		}
	}
}

func TestOSMHoursUnsupported(t *testing.T) {
	for _, s := range []string{"", "ask at the bar", `"by appointment"`, "sunrise-sunset", "PH off",
		"Mo[1] 12:00-20:00", "week 1-10 Mo 12:00-20:00", "2026 Mo 10:00-12:00",
		`Mo-Su 12:00-20:00 "if the sun is out"`, "12:00", "Mo-Su 25:00-26:00", "Mo-Fr 12:00-20:00 || Sa 10:00-12:00"} {
		if h, err := parseOSMHours(s); err == nil {
			t.Errorf("%q parsed as %+v, want error", s, h)
		}
	}
}

type fakeProvider struct {
	pubs  []Pub
	calls int
}

func (f *fakeProvider) Name() string { return "fake" }
func (f *fakeProvider) Geocode(_ context.Context, q string) (Place, error) {
	if q == "Nowhere" {
		return Place{}, errPlaceNotFound
	}
	return Place{Name: q, Lat: 59.9139, Lon: 10.7522}, nil
}
func (f *fakeProvider) Pubs(context.Context, float64, float64, float64) ([]Pub, error) {
	f.calls++
	return f.pubs, nil
}

func hours(s string) schedule {
	h, err := parseOSMHours(s)
	if err != nil {
		panic(err)
	}
	return h
}

func testPicker(p Provider, now time.Time) *Picker {
	return &Picker{provider: p, now: func() time.Time { return now },
		zone: func(float64, float64) (*time.Location, error) { return time.LoadLocation("Europe/Oslo") }}
}

func TestPick(t *testing.T) {
	f := &fakeProvider{pubs: []Pub{
		{ID: "a", Name: "Evening A", Lat: 59.914, Lon: 10.752, hours: hours("18:00-23:00")},
		{ID: "b", Name: "Evening B", Lat: 59.914, Lon: 10.753, hours: hours("18:00-23:00")},
		{ID: "lunch", Name: "Lunch", Lat: 59.914, Lon: 10.754, hours: hours("11:00-14:00")},
		{ID: "unknown", Name: "Unknown", Lat: 59.914, Lon: 10.755},
		{ID: "far", Name: "Far", Lat: 60.5, Lon: 10.7, hours: hours("24/7")},
	}}
	// 19:00 UTC is 20:00 in Oslo: hours must be read in the pub's time zone.
	p := testPicker(f, time.Date(2026, 12, 21, 19, 0, 0, 0, time.UTC))
	seen := map[string]bool{}
	for range 200 {
		res, err := p.Pick(t.Context(), PickRequest{Location: "Oslo", RadiusKm: 2})
		if err != nil {
			t.Fatal(err)
		}
		if res.Open != 2 || res.Closed != 1 || res.Unknown != 1 {
			t.Fatalf("counts: %+v", res)
		}
		seen[res.Pub.ID] = true
	}
	if len(seen) != 2 || !seen["a"] || !seen["b"] {
		t.Errorf("picked %v, want a and b", seen)
	}
	if f.calls != 1 {
		t.Errorf("provider called %d times, want 1 (cached)", f.calls)
	}
	for range 50 {
		res, _ := p.Pick(t.Context(), PickRequest{Location: "Oslo", RadiusKm: 2, Exclude: "a"})
		if res.Pub.ID != "b" {
			t.Fatal("excluded pub was picked")
		}
	}
	res, err := p.Pick(t.Context(), PickRequest{Location: "Oslo", RadiusKm: 2, When: "2026-12-24T12:00"})
	if err != nil || res.Pub == nil || res.Pub.ID != "lunch" || !res.HolidayRisk {
		t.Errorf("chosen time: %+v, %v", res, err)
	}
	res, err = p.Pick(t.Context(), PickRequest{Location: "Oslo", RadiusKm: 2, When: "2026-12-24T04:00"})
	if err != nil || res.Pub != nil {
		t.Errorf("nothing open: %+v, %v", res, err)
	}
}

func TestHandlerErrors(t *testing.T) {
	h := newHandler(testPicker(&fakeProvider{}, time.Now()))
	for body, want := range map[string]int{
		`nope`: 400, `{"location":" ","radiusKm":2}`: 400, `{"location":"Oslo"}`: 400,
		`{"location":"Oslo","radiusKm":51}`:                          400,
		`{"location":"Oslo","radiusKm":2,"when":"2026-12-24"}`:       400,
		`{"location":"Nowhere","radiusKm":2}`:                        404,
		`{"location":"Oslo","radiusKm":2,"when":"2026-12-24T20:00"}`: 200,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/pick", strings.NewReader(body)))
		if w.Code != want {
			t.Errorf("%s: got %d, want %d", body, w.Code, want)
		}
	}
}

func TestOverpassFallsBackToNextServer(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<html>200 OK, but broken</html>")
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"elements":[
			{"type":"node","id":1,"lat":59.9,"lon":10.7,"tags":{"name":"Node","opening_hours":"24/7"}},
			{"type":"way","id":2,"center":{"lat":59.8,"lon":10.6},"tags":{"name":"Way","addr:street":"Gata","addr:housenumber":"1"}}]}`)
	}))
	defer good.Close()
	p := &osmProvider{client: http.DefaultClient, overpassURLs: []string{bad.URL, good.URL}}
	pubs, err := p.Pubs(t.Context(), 59.9, 10.7, 2)
	if err != nil || len(pubs) != 2 {
		t.Fatalf("%+v, %v", pubs, err)
	}
	if pubs[0].Lat != 59.9 || pubs[0].hours == nil || pubs[1].Lat != 59.8 || pubs[1].hours != nil || pubs[1].Address != "Gata 1" {
		t.Errorf("%+v", pubs)
	}
}

func TestGoogle(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Goog-Api-Key") != "k" || r.Header.Get("X-Goog-FieldMask") == "" {
			t.Error("missing headers")
		}
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if strings.HasSuffix(r.URL.Path, ":searchText") {
			fmt.Fprint(w, `{"places":[{"formattedAddress":"Oslo, Norway","location":{"latitude":59.9139,"longitude":10.7522}}]}`)
			return
		}
		// Normally open Thursdays 15:00-01:00, but shut on 24 December.
		fmt.Fprint(w, `{"places":[
			{"id":"x","displayName":{"text":"Pub X"},"location":{"latitude":59.914,"longitude":10.752},"businessStatus":"OPERATIONAL","googleMapsUri":"https://maps.google.com/x",
			 "regularOpeningHours":{"periods":[{"open":{"day":4,"hour":15,"minute":0},"close":{"day":5,"hour":1,"minute":0}}]},
			 "currentOpeningHours":{"periods":[{"open":{"day":2,"hour":15,"minute":0,"date":{"year":2026,"month":12,"day":22}},"close":{"day":3,"hour":1,"minute":0,"date":{"year":2026,"month":12,"day":23}}}]}},
			{"id":"gone","displayName":{"text":"Gone"},"location":{"latitude":59.914,"longitude":10.752},"businessStatus":"CLOSED_PERMANENTLY"}]}`)
	}))
	defer srv.Close()
	g := newGoogleProvider("k")
	g.baseURL = srv.URL + "/v1/places"
	p := testPicker(g, at("2026-12-23 00:30"))

	for when, open := range map[string]bool{
		"":                 true,  // dated period that began yesterday
		"2026-12-24T20:00": false, // special day beats regular hours
		"2027-01-07T20:00": true,  // beyond the coming week: regular hours
		"2027-01-08T00:30": true,
		"2027-01-08T20:00": false,
	} {
		res, err := p.Pick(t.Context(), PickRequest{Location: "Oslo", RadiusKm: 2, When: when})
		if err != nil {
			t.Fatal(err)
		}
		if (res.Pub != nil) != open || res.Open+res.Closed != 1 {
			t.Errorf("%q: %+v, want open=%v", when, res, open)
		}
	}
}
