// Package web serves the dashboard and JSON API from the SQLite DB.
// All assets are embedded; no external requests are made at runtime.
package web

import (
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"

	"github.com/calelamb/flight-deal-hunter/internal/config"
	"github.com/calelamb/flight-deal-hunter/internal/store"
)

//go:embed assets
var assets embed.FS

// Server is the dashboard HTTP server.
type Server struct {
	store *store.Store
	cfg   config.Config
	log   *slog.Logger
	mux   *http.ServeMux
}

// New builds a Server.
func New(st *store.Store, cfg config.Config, log *slog.Logger) *Server {
	if log == nil {
		log = slog.Default()
	}
	s := &Server{store: st, cfg: cfg, log: log, mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler returns the root handler.
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		panic(fmt.Sprintf("web assets: %v", err))
	}
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		b, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.Error(w, "dashboard unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
	})
	s.mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServer(http.FS(sub))))
	s.mux.HandleFunc("GET /api/deals", s.handleDeals)
	s.mux.HandleFunc("GET /api/history", s.handleHistory)
	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

type dealJSON struct {
	store.AnnotatedFare
	IsStandout bool                 `json:"is_standout"`
	OriginCity string               `json:"origin_city"`
	DestCity   string               `json:"destination_city"`
	History    []store.HistoryPoint `json:"history"`
}

func (s *Server) handleDeals(w http.ResponseWriter, r *http.Request) {
	deals, err := s.store.BestDeals()
	if err != nil {
		s.log.Error("best deals", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load deals"})
		return
	}
	out := make([]dealJSON, 0, len(deals))
	for _, d := range deals {
		history, err := s.store.RouteHistory(d.Origin, d.Destination)
		if err != nil {
			history = []store.HistoryPoint{}
		}
		if history == nil {
			history = []store.HistoryPoint{}
		}
		out = append(out, dealJSON{
			AnnotatedFare: d,
			IsStandout:    d.PriceUSD <= s.cfg.StandoutThresholdUSD,
			OriginCity:    CityName(d.Origin),
			DestCity:      CityName(d.Destination),
			History:       history,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deals": out, "threshold_usd": s.cfg.StandoutThresholdUSD, "count": len(out),
	})
}

func (s *Server) handleHistory(w http.ResponseWriter, r *http.Request) {
	origin := r.URL.Query().Get("origin")
	destination := r.URL.Query().Get("destination")
	if origin == "" || destination == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "origin and destination are required"})
		return
	}
	points, err := s.store.RouteHistory(origin, destination)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load history"})
		return
	}
	if points == nil {
		points = []store.HistoryPoint{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"origin": origin, "destination": destination, "points": points,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	run, err := s.store.LastRun()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load status"})
		return
	}
	routes, err := s.store.RouteCount()
	if err != nil {
		routes = 0
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"last_run": run, "routes_tracked": routes,
		"threshold_usd": s.cfg.StandoutThresholdUSD,
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// CityName maps an airport code to a display city. Unknown codes fall
// back to the code itself. Display metadata only — never fare data.
func CityName(code string) string {
	if name, ok := cities[code]; ok {
		return name
	}
	return code
}

var cities = map[string]string{
	"PVU": "Provo", "SLC": "Salt Lake City", "LAS": "Las Vegas",
	"AZA": "Phoenix–Mesa", "PHX": "Phoenix", "DEN": "Denver",
	"LAX": "Los Angeles", "SFO": "San Francisco", "OAK": "Oakland",
	"SNA": "Orange County", "SAN": "San Diego", "SEA": "Seattle",
	"PDX": "Portland", "BOI": "Boise", "RNO": "Reno", "TUS": "Tucson",
	"ABQ": "Albuquerque", "AUS": "Austin", "DFW": "Dallas–Fort Worth",
	"DAL": "Dallas Love", "ORD": "Chicago O'Hare", "MDW": "Chicago Midway",
}
