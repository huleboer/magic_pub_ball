package main

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"time"
)

var errPlaceNotFound = errors.New("place not found")

type Place struct {
	Name     string  `json:"name"`
	Lat, Lon float64 `json:"-"`
}

type Pub struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Address    string  `json:"address,omitempty"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Website    string  `json:"website,omitempty"`
	MapsURL    string  `json:"mapsUrl"`
	DistanceKm float64 `json:"distanceKm"`
	Closes     string  `json:"closes,omitempty"` // local time, e.g. "Sat 01:30"

	hours schedule // nil if unknown
	dated schedule // hours for the coming week incl. special days, if known
}

// Provider finds places and pubs.
type Provider interface {
	Name() string
	Geocode(ctx context.Context, query string) (Place, error)
	Pubs(ctx context.Context, lat, lon, radiusKm float64) ([]Pub, error)
}

type PickRequest struct {
	Location string  `json:"location"`
	RadiusKm float64 `json:"radiusKm"`
	When     string  `json:"when"`    // "2006-01-02T15:04" at the pub; empty means now
	Exclude  string  `json:"exclude"` // last answer, avoided if there are others
}

type PickResponse struct {
	Pub         *Pub   `json:"pub"` // nil if nothing is known to be open
	Location    string `json:"location"`
	CheckedAt   string `json:"checkedAt"`
	Open        int    `json:"open"`
	Closed      int    `json:"closed"`
	Unknown     int    `json:"unknown"`
	Source      string `json:"source"`
	HolidayRisk bool   `json:"holidayRisk"`
}

type Picker struct {
	provider Provider
	zone     func(lat, lon float64) (*time.Location, error)
	now      func() time.Time

	places cache[Place]
	pubs   cache[[]Pub]
}

type pubKey struct{ lat, lon, radius float64 }

func (p *Picker) Pick(ctx context.Context, r PickRequest) (*PickResponse, error) {
	now := p.now()
	place, err := p.places.get(strings.ToLower(r.Location), now, 24*time.Hour, func() (Place, error) {
		return p.provider.Geocode(ctx, r.Location)
	})
	if err != nil {
		return nil, err
	}
	loc, err := p.zone(place.Lat, place.Lon)
	if err != nil {
		return nil, err
	}
	at := now.In(loc)
	if r.When != "" {
		if at, err = time.ParseInLocation("2006-01-02T15:04", r.When, loc); err != nil {
			return nil, err
		}
	}
	pubs, err := p.pubs.get(pubKey{place.Lat, place.Lon, r.RadiusKm}, now, 15*time.Minute, func() ([]Pub, error) {
		return p.provider.Pubs(ctx, place.Lat, place.Lon, r.RadiusKm)
	})
	if err != nil {
		return nil, err
	}

	res := &PickResponse{
		Location:  place.Name,
		CheckedAt: at.Format("Mon 2 Jan 2006, 15:04"),
		Source:    p.provider.Name(),
	}
	type candidate struct {
		pub     Pub
		regular bool
	}
	var open []candidate
	for _, pub := range pubs { // pub is a copy: cached values stay untouched
		pub.DistanceKm = distanceKm(place.Lat, place.Lon, pub.Lat, pub.Lon)
		if pub.DistanceKm > r.RadiusKm {
			continue
		}
		hours, regular := pub.hours, true
		if pub.dated != nil && withinDatedWeek(at, now.In(loc)) {
			hours, regular = pub.dated, false
		}
		if hours == nil {
			res.Unknown++
			continue
		}
		isOpen, closes := openAt(hours, at)
		if !isOpen {
			res.Closed++
			continue
		}
		if !closes.IsZero() {
			pub.Closes = closes.Format("Mon 15:04")
		}
		open = append(open, candidate{pub, regular})
	}
	res.Open = len(open)
	if len(open) > 1 && r.Exclude != "" {
		for i, c := range open {
			if c.pub.ID == r.Exclude {
				open = append(open[:i], open[i+1:]...)
				break
			}
		}
	}
	if len(open) > 0 {
		c := open[rand.IntN(len(open))]
		res.Pub = &c.pub
		res.HolidayRisk = c.regular && holidayRisk(at)
	}
	return res, nil
}

// withinDatedWeek reports whether Google's dated hours cover t: from today and
// six days on. The last day is left out as its late periods are cut off.
func withinDatedWeek(t, now time.Time) bool {
	y, m, d := now.Date()
	return !t.Before(now.Add(-time.Minute)) && t.Before(time.Date(y, m, d+6, 0, 0, 0, 0, now.Location()))
}

// holidayRisk flags dates when regular hours are most likely to be wrong.
func holidayRisk(t time.Time) bool {
	switch md := int(t.Month())*100 + t.Day(); md {
	case 101, 1224, 1225, 1226, 1231:
		return true
	}
	return false
}

func distanceKm(lat1, lon1, lat2, lon2 float64) float64 {
	const rad = math.Pi / 180
	a := math.Pow(math.Sin((lat2-lat1)*rad/2), 2) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Pow(math.Sin((lon2-lon1)*rad/2), 2)
	return 2 * 6371 * math.Asin(math.Sqrt(a))
}

// cache keeps answers for a while, to go easy on the map services.
type cache[V any] struct {
	mu sync.Mutex
	m  map[any]cached[V]
}

type cached[V any] struct {
	v       V
	expires time.Time
}

func (c *cache[V]) get(key any, now time.Time, ttl time.Duration, load func() (V, error)) (V, error) {
	c.mu.Lock()
	e, ok := c.m[key]
	c.mu.Unlock()
	if ok && now.Before(e.expires) {
		return e.v, nil
	}
	v, err := load()
	if err != nil {
		return v, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil || len(c.m) >= 500 {
		c.m = map[any]cached[V]{}
	}
	c.m[key] = cached[V]{v, now.Add(ttl)}
	return v, nil
}
