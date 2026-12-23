package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// googleProvider uses the Google Places API (New).
type googleProvider struct {
	client  *http.Client
	baseURL string
	key     string
}

func newGoogleProvider(key string) *googleProvider {
	return &googleProvider{
		client:  &http.Client{Timeout: 15 * time.Second},
		baseURL: "https://places.googleapis.com/v1/places",
		key:     key,
	}
}

func (g *googleProvider) Name() string { return "Google Maps" }

type googleDate struct{ Year, Month, Day int }

type googlePoint struct {
	Day, Hour, Minute int
	Date              *googleDate
}

type googlePeriod struct {
	Open  googlePoint
	Close *googlePoint
}

type googleHours struct{ Periods []googlePeriod }

type googlePlace struct {
	ID               string
	FormattedAddress string
	BusinessStatus   string
	WebsiteURI       string
	GoogleMapsURI    string
	DisplayName      struct{ Text string }
	Location         struct{ Latitude, Longitude float64 }

	RegularOpeningHours *googleHours
	CurrentOpeningHours *googleHours
}

func (g *googleProvider) call(ctx context.Context, method, fields string, body any) ([]googlePlace, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", g.baseURL+":"+method, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", g.key)
	req.Header.Set("X-Goog-FieldMask", fields)
	var res struct{ Places []googlePlace }
	if err := doJSON(g.client, req, &res); err != nil {
		return nil, fmt.Errorf("google places: %w", err)
	}
	return res.Places, nil
}

func (g *googleProvider) Geocode(ctx context.Context, query string) (Place, error) {
	places, err := g.call(ctx, "searchText", "places.formattedAddress,places.location",
		map[string]any{"textQuery": query, "pageSize": 1})
	if err != nil {
		return Place{}, err
	}
	if len(places) == 0 {
		return Place{}, errPlaceNotFound
	}
	p := places[0]
	return Place{Name: p.FormattedAddress, Lat: p.Location.Latitude, Lon: p.Location.Longitude}, nil
}

func (g *googleProvider) Pubs(ctx context.Context, lat, lon, radiusKm float64) ([]Pub, error) {
	const fields = "places.id,places.displayName,places.formattedAddress,places.location," +
		"places.businessStatus,places.websiteUri,places.googleMapsUri," +
		"places.regularOpeningHours,places.currentOpeningHours"
	var pubs []Pub
	seen := map[string]bool{}
	// Nearby Search returns at most 20 places and has no paging. Asking in
	// both rankings gives a wider mix than only the most popular ones.
	for _, rank := range []string{"POPULARITY", "DISTANCE"} {
		places, err := g.call(ctx, "searchNearby", fields, map[string]any{
			"includedTypes":  []string{"pub"},
			"maxResultCount": 20,
			"rankPreference": rank,
			"locationRestriction": map[string]any{"circle": map[string]any{
				"center": map[string]float64{"latitude": lat, "longitude": lon},
				"radius": radiusKm * 1000,
			}},
		})
		if err != nil {
			return nil, err
		}
		for _, p := range places {
			if seen[p.ID] || p.BusinessStatus != "" && p.BusinessStatus != "OPERATIONAL" {
				continue
			}
			seen[p.ID] = true
			pub := Pub{
				ID: p.ID, Name: p.DisplayName.Text, Address: p.FormattedAddress,
				Lat: p.Location.Latitude, Lon: p.Location.Longitude,
				Website: p.WebsiteURI, MapsURL: p.GoogleMapsURI,
			}
			if p.RegularOpeningHours != nil && len(p.RegularOpeningHours.Periods) > 0 {
				pub.hours = weeklyHours(p.RegularOpeningHours.Periods)
			}
			if p.CurrentOpeningHours != nil {
				pub.dated = datedHours(p.CurrentOpeningHours.Periods)
			}
			pubs = append(pubs, pub)
		}
		if len(places) < 20 {
			break // that was all of them
		}
	}
	return pubs, nil
}

// weeklyHours are Google's regular hours, repeating every week.
type weeklyHours []googlePeriod

func (w weeklyHours) spansOn(day time.Time) []span {
	// A single period with no close means always open.
	if len(w) == 1 && w[0].Close == nil {
		return []span{{0, 1440}}
	}
	var out []span
	for _, p := range w {
		if p.Close == nil || p.Open.Day != int(day.Weekday()) {
			continue
		}
		start := p.Open.Hour*60 + p.Open.Minute
		end := (p.Close.Day-p.Open.Day+7)%7*1440 + p.Close.Hour*60 + p.Close.Minute
		if end <= start {
			end += 7 * 1440
		}
		out = append(out, span{start, end})
	}
	return out
}

// datedHours are Google's hours for the next seven days, which include
// holidays and other special days.
type datedHours []googlePeriod

func (h datedHours) spansOn(day time.Time) []span {
	var out []span
	for _, p := range h {
		if p.Open.Date == nil || p.Close == nil || p.Close.Date == nil {
			continue
		}
		o, c := p.Open.Date, p.Close.Date
		if o.Year != day.Year() || o.Month != int(day.Month()) || o.Day != day.Day() {
			continue
		}
		days := time.Date(c.Year, time.Month(c.Month), c.Day, 0, 0, 0, 0, time.UTC).
			Sub(time.Date(o.Year, time.Month(o.Month), o.Day, 0, 0, 0, 0, time.UTC)).Hours() / 24
		out = append(out, span{p.Open.Hour*60 + p.Open.Minute,
			int(days)*1440 + p.Close.Hour*60 + p.Close.Minute})
	}
	return out
}
