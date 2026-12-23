// Magic Pub Ball: shake the bottle, get a pub that is open.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/ringsaturn/tzf"
)

//go:embed static
var staticFiles embed.FS

const maxRadiusKm = 50 // Google's limit, and plenty to walk home from

func main() {
	var provider Provider = newOSMProvider()
	if key := os.Getenv("GOOGLE_MAPS_API_KEY"); key != "" {
		provider = newGoogleProvider(key)
	}
	finder, err := tzf.NewDefaultFinder()
	if err != nil {
		log.Fatal(err)
	}
	picker := &Picker{
		provider: provider,
		now:      time.Now,
		zone: func(lat, lon float64) (*time.Location, error) {
			return time.LoadLocation(finder.GetTimezoneName(lon, lat))
		},
	}
	addr := firstNonEmpty(os.Getenv("ADDR"), "localhost:8080")
	srv := &http.Server{Addr: addr, Handler: newHandler(picker), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("Using %s. Open http://%s", provider.Name(), addr)
	log.Fatal(srv.ListenAndServe())
}

func newHandler(picker *Picker) http.Handler {
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServerFS(static))
	mux.HandleFunc("POST /api/pick", func(w http.ResponseWriter, r *http.Request) {
		var req PickRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "That request made no sense.")
			return
		}
		req.Location = strings.TrimSpace(req.Location)
		if req.Location == "" {
			writeError(w, http.StatusBadRequest, "Enter a city or an address first.")
			return
		}
		if !(req.RadiusKm >= 0.1 && req.RadiusKm <= maxRadiusKm) {
			writeError(w, http.StatusBadRequest, "The range must be between 0.1 and 50 km.")
			return
		}
		if req.When != "" {
			if _, err := time.Parse("2006-01-02T15:04", req.When); err != nil {
				writeError(w, http.StatusBadRequest, "Pick both a date and a time.")
				return
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
		defer cancel()
		res, err := picker.Pick(ctx, req)
		switch {
		case errors.Is(err, errPlaceNotFound):
			writeError(w, http.StatusNotFound, "Couldn't find that place. Check the spelling, or add a city or country.")
		case err != nil:
			log.Printf("pick: %v", err)
			writeError(w, http.StatusBadGateway, "The map service isn't answering. Wait a moment and shake again.")
		default:
			writeJSON(w, http.StatusOK, res)
		}
	})
	return mux
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("write response: %v", err)
	}
}
