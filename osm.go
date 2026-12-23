package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const userAgent = "magic-pub-ball/1.0"

// osmProvider uses OpenStreetMap: Nominatim for geocoding and Overpass for
// finding pubs. No API key needed.
type osmProvider struct {
	client       *http.Client
	nominatimURL string
	overpassURLs []string
	retryDelay   time.Duration
}

func newOSMProvider() *osmProvider {
	return &osmProvider{
		client:       &http.Client{Timeout: 30 * time.Second},
		nominatimURL: "https://nominatim.openstreetmap.org/search",
		overpassURLs: []string{
			"https://overpass-api.de/api/interpreter",
			"https://overpass.kumi.systems/api/interpreter",
			"https://overpass.private.coffee/api/interpreter",
		},
		retryDelay: time.Second,
	}
}

func (p *osmProvider) Name() string { return "OpenStreetMap" }

func (p *osmProvider) Geocode(ctx context.Context, query string) (Place, error) {
	q := url.Values{"q": {query}, "format": {"jsonv2"}, "limit": {"1"}}
	req, err := http.NewRequestWithContext(ctx, "GET", p.nominatimURL+"?"+q.Encode(), nil)
	if err != nil {
		return Place{}, err
	}
	var res []struct {
		Lat         string `json:"lat"`
		Lon         string `json:"lon"`
		DisplayName string `json:"display_name"`
	}
	if err := doJSON(p.client, req, &res); err != nil {
		return Place{}, fmt.Errorf("nominatim: %w", err)
	}
	if len(res) == 0 {
		return Place{}, errPlaceNotFound
	}
	lat, err1 := strconv.ParseFloat(res[0].Lat, 64)
	lon, err2 := strconv.ParseFloat(res[0].Lon, 64)
	return Place{Name: res[0].DisplayName, Lat: lat, Lon: lon}, errors.Join(err1, err2)
}

func (p *osmProvider) Pubs(ctx context.Context, lat, lon, radiusKm float64) ([]Pub, error) {
	query := fmt.Sprintf(`[out:json][timeout:25];nwr[amenity=pub][name](around:%.0f,%f,%f);out tags center;`,
		radiusKm*1000, lat, lon)

	// The public servers are often briefly overloaded, so go round them twice.
	var lastErr error
	for i := 0; i < 2*len(p.overpassURLs); i++ {
		if i > 0 {
			select {
			case <-ctx.Done():
				return nil, errors.Join(ctx.Err(), lastErr)
			case <-time.After(p.retryDelay):
			}
		}
		pubs, err := p.overpass(ctx, p.overpassURLs[i%len(p.overpassURLs)], query)
		if err == nil {
			return pubs, nil
		}
		lastErr = err
	}
	return nil, fmt.Errorf("overpass: %w", lastErr)
}

func (p *osmProvider) overpass(ctx context.Context, server, query string) ([]Pub, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", server,
		strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	type point struct{ Lat, Lon float64 }
	var res struct {
		Remark   string
		Elements []struct {
			Type string
			ID   int64
			point
			Center *point
			Tags   map[string]string
		}
	}
	if err := doJSON(p.client, req, &res); err != nil {
		return nil, err
	}
	// Overpass reports timeouts as a remark next to partial data.
	if strings.Contains(res.Remark, "error") {
		return nil, errors.New(res.Remark)
	}
	pubs := make([]Pub, 0, len(res.Elements))
	for _, e := range res.Elements {
		pt := e.point
		if e.Center != nil {
			pt = *e.Center
		}
		pub := Pub{
			ID:      fmt.Sprintf("%s/%d", e.Type, e.ID),
			Name:    e.Tags["name"],
			Address: osmAddress(e.Tags),
			Lat:     pt.Lat,
			Lon:     pt.Lon,
			Website: firstNonEmpty(e.Tags["website"], e.Tags["contact:website"]),
			MapsURL: "https://www.google.com/maps/search/?api=1&query=" +
				url.QueryEscape(fmt.Sprintf("%s %f,%f", e.Tags["name"], pt.Lat, pt.Lon)),
		}
		if h, err := parseOSMHours(e.Tags["opening_hours"]); err == nil {
			pub.hours = h
		}
		pubs = append(pubs, pub)
	}
	return pubs, nil
}

func osmAddress(t map[string]string) string {
	street := strings.TrimSpace(t["addr:street"] + " " + t["addr:housenumber"])
	if t["addr:street"] == "" {
		street = ""
	}
	if street != "" && t["addr:city"] != "" {
		return street + ", " + t["addr:city"]
	}
	return firstNonEmpty(street, t["addr:city"])
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// doJSON sends req and decodes a JSON response of at most 32 MB.
func doJSON(c *http.Client, req *http.Request, out any) error {
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %.200s", resp.Status, body)
	}
	return json.Unmarshal(body, out)
}
