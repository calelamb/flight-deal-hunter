// Package store persists sightings and hunt runs in SQLite (pure-Go
// modernc.org/sqlite driver, no cgo).
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
	"github.com/calelamb/flight-deal-hunter/internal/providers"

	_ "modernc.org/sqlite"
)

// AnnotatedFare is a fare plus its movement vs prior sightings of the
// same origin+destination+depart_date+return_date trip.
type AnnotatedFare struct {
	providers.Fare
	PreviousPrice *float64 `json:"previous_price,omitempty"`
	DeltaUSD      *float64 `json:"delta_usd,omitempty"`
	IsRecordLow   bool     `json:"is_record_low"`
	SeenAt        string   `json:"seen_at,omitempty"`
}

// ProviderStatus is the per-provider outcome of a run.
type ProviderStatus struct {
	Name         string `json:"name"`
	Queries      int    `json:"queries"`
	Successes    int    `json:"successes"`
	Failures     int    `json:"failures"`
	Fares        int    `json:"fares"`
	CircuitState string `json:"circuit_state"`
	LastError    string `json:"last_error,omitempty"`
}

// Run is one hunt execution.
type Run struct {
	ID         int64            `json:"id"`
	StartedAt  string           `json:"started_at"`
	FinishedAt string           `json:"finished_at,omitempty"`
	Queries    int              `json:"queries"`
	FaresFound int              `json:"fares_found"`
	Providers  []ProviderStatus `json:"providers"`
}

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

// Open opens (creating if needed) the database at path and migrates it.
func Open(path string) (*Store, error) {
	if dir := filepath.Dir(path); dir != "." && dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create db dir: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS sightings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			seen_at TEXT NOT NULL,
			origin TEXT NOT NULL,
			destination TEXT NOT NULL,
			trip_type TEXT NOT NULL,
			depart_date TEXT NOT NULL,
			return_date TEXT NOT NULL,
			airline TEXT NOT NULL DEFAULT '',
			depart_time TEXT NOT NULL DEFAULT '',
			return_time TEXT NOT NULL DEFAULT '',
			price REAL NOT NULL,
			currency TEXT NOT NULL DEFAULT 'USD',
			source TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_sightings_trip
			ON sightings(origin, destination, depart_date, return_date)`,
		`CREATE INDEX IF NOT EXISTS idx_sightings_route
			ON sightings(origin, destination, seen_at)`,
		`CREATE TABLE IF NOT EXISTS runs (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			started_at TEXT NOT NULL,
			finished_at TEXT NOT NULL DEFAULT '',
			queries INTEGER NOT NULL DEFAULT 0,
			fares_found INTEGER NOT NULL DEFAULT 0,
			provider_status TEXT NOT NULL DEFAULT '[]'
		)`,
	}
	for _, q := range stmts {
		if _, err := s.db.Exec(q); err != nil {
			return fmt.Errorf("migrate: %w", err)
		}
	}
	return nil
}

func tripKey(f providers.Fare) (string, string, string, string) {
	return f.Origin, f.Destination, f.DepartDate, f.ReturnDate
}

// Annotate computes movement for f against sightings already stored
// (i.e. prior runs / earlier inserts), without inserting f.
func (s *Store) Annotate(f providers.Fare) (AnnotatedFare, error) {
	o, d, dep, ret := tripKey(f)
	var prev, min sql.NullFloat64
	err := s.db.QueryRow(
		`SELECT price FROM sightings
		 WHERE origin=? AND destination=? AND depart_date=? AND return_date=?
		 ORDER BY seen_at DESC, id DESC LIMIT 1`, o, d, dep, ret).Scan(&prev)
	if err != nil && err != sql.ErrNoRows {
		return AnnotatedFare{}, fmt.Errorf("previous price lookup: %w", err)
	}
	err = s.db.QueryRow(
		`SELECT MIN(price) FROM sightings
		 WHERE origin=? AND destination=? AND depart_date=? AND return_date=?`, o, d, dep, ret).Scan(&min)
	if err != nil && err != sql.ErrNoRows {
		return AnnotatedFare{}, fmt.Errorf("record-low lookup: %w", err)
	}
	out := AnnotatedFare{Fare: f}
	if prev.Valid {
		p := prev.Float64
		out.PreviousPrice = &p
		delta := f.PriceUSD - p
		out.DeltaUSD = &delta
	}
	if min.Valid && f.PriceUSD < min.Float64 {
		out.IsRecordLow = true
	}
	return out, nil
}

// InsertAnnotated annotates f against prior sightings, inserts it, and
// returns the annotation. This is the movement-math entry point used
// by the hunt orchestrator for every fare found.
func (s *Store) InsertAnnotated(f providers.Fare, seenAt time.Time) (AnnotatedFare, error) {
	ann, err := s.Annotate(f)
	if err != nil {
		return AnnotatedFare{}, err
	}
	ann.SeenAt = seenAt.UTC().Format(time.RFC3339)
	_, err = s.db.Exec(
		`INSERT INTO sightings
		 (seen_at, origin, destination, trip_type, depart_date, return_date,
		  airline, depart_time, return_time, price, currency, source)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ann.SeenAt, f.Origin, f.Destination, string(f.TripType),
		f.DepartDate, f.ReturnDate, f.Airline, f.DepartTime, f.ReturnTime,
		f.PriceUSD, f.Currency, f.Source)
	if err != nil {
		return AnnotatedFare{}, fmt.Errorf("insert sighting: %w", err)
	}
	return ann, nil
}

// StartRun records the start of a hunt and returns its id.
func (s *Store) StartRun(started time.Time, queries int) (int64, error) {
	res, err := s.db.Exec(
		`INSERT INTO runs (started_at, queries) VALUES (?, ?)`,
		started.UTC().Format(time.RFC3339), queries)
	if err != nil {
		return 0, fmt.Errorf("start run: %w", err)
	}
	return res.LastInsertId()
}

// FinishRun records the outcome of a hunt.
func (s *Store) FinishRun(id int64, finished time.Time, faresFound int, providers []ProviderStatus) error {
	if providers == nil {
		providers = []ProviderStatus{}
	}
	b, err := json.Marshal(providers)
	if err != nil {
		return fmt.Errorf("encode provider status: %w", err)
	}
	_, err = s.db.Exec(
		`UPDATE runs SET finished_at=?, fares_found=?, provider_status=? WHERE id=?`,
		finished.UTC().Format(time.RFC3339), faresFound, string(b), id)
	if err != nil {
		return fmt.Errorf("finish run: %w", err)
	}
	return nil
}

// LastRun returns the most recent run, or (nil, nil) if none exists.
func (s *Store) LastRun() (*Run, error) {
	var r Run
	var status string
	err := s.db.QueryRow(
		`SELECT id, started_at, finished_at, queries, fares_found, provider_status
		 FROM runs ORDER BY id DESC LIMIT 1`).Scan(
		&r.ID, &r.StartedAt, &r.FinishedAt, &r.Queries, &r.FaresFound, &status)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("last run: %w", err)
	}
	if status != "" {
		_ = json.Unmarshal([]byte(status), &r.Providers)
	}
	if r.Providers == nil {
		r.Providers = []ProviderStatus{}
	}
	return &r, nil
}

// BestDeals returns the cheapest sighting for every distinct trip
// (origin+destination+dates+shape). Movement compares that best price
// to the most recent sighting of the same trip at a different price.
func (s *Store) BestDeals() ([]AnnotatedFare, error) {
	// Cheapest sighting per trip, picked in Go from a price-ordered
	// scan: first row seen for each trip key is its cheapest.
	rows, err := s.db.Query(
		`SELECT origin, destination, trip_type, depart_date, return_date,
		        airline, depart_time, return_time, price, currency, source, seen_at
		 FROM sightings ORDER BY price ASC, seen_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("best deals: %w", err)
	}
	deals := []AnnotatedFare{}
	seenTrip := map[string]bool{}
	for rows.Next() {
		var f providers.Fare
		var tripType, seenAt string
		if err := rows.Scan(&f.Origin, &f.Destination, &tripType, &f.DepartDate, &f.ReturnDate,
			&f.Airline, &f.DepartTime, &f.ReturnTime, &f.PriceUSD, &f.Currency, &f.Source, &seenAt); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan deal: %w", err)
		}
		key := f.Origin + "|" + f.Destination + "|" + f.DepartDate + "|" + f.ReturnDate
		if seenTrip[key] {
			continue
		}
		seenTrip[key] = true
		f.TripType = plan.TripType(tripType)
		deals = append(deals, AnnotatedFare{Fare: f, SeenAt: seenAt})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	// Movement after the scan (no queries while rows are open):
	// previous price is the latest sighting of the same trip priced
	// differently; a best price below it is the trip's record low.
	for i := range deals {
		f := deals[i].Fare
		var prev sql.NullFloat64
		err := s.db.QueryRow(
			`SELECT price FROM sightings
			 WHERE origin=? AND destination=? AND depart_date=? AND return_date=? AND price != ?
			 ORDER BY seen_at DESC, id DESC LIMIT 1`,
			f.Origin, f.Destination, f.DepartDate, f.ReturnDate, f.PriceUSD).Scan(&prev)
		if err == nil && prev.Valid {
			p := prev.Float64
			deals[i].PreviousPrice = &p
			delta := f.PriceUSD - p
			deals[i].DeltaUSD = &delta
			if f.PriceUSD < p {
				deals[i].IsRecordLow = true
			}
		}
	}
	return deals, nil
}

// RouteHistory returns sightings for one route, cheapest first per
// sighting time ascending (for sparklines / charts).
type HistoryPoint struct {
	SeenAt string  `json:"seen_at"`
	Price  float64 `json:"price"`
}

// RouteHistory returns the per-sighting price series for a route.
func (s *Store) RouteHistory(origin, destination string) ([]HistoryPoint, error) {
	rows, err := s.db.Query(
		`SELECT seen_at, MIN(price) FROM sightings
		 WHERE origin=? AND destination=?
		 GROUP BY seen_at ORDER BY seen_at ASC`, origin, destination)
	if err != nil {
		return nil, fmt.Errorf("route history: %w", err)
	}
	defer rows.Close()
	points := []HistoryPoint{}
	for rows.Next() {
		var p HistoryPoint
		if err := rows.Scan(&p.SeenAt, &p.Price); err != nil {
			return nil, fmt.Errorf("scan history: %w", err)
		}
		points = append(points, p)
	}
	return points, rows.Err()
}

// RouteCount returns the number of distinct routes tracked.
func (s *Store) RouteCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM (SELECT 1 FROM sightings GROUP BY origin, destination)`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("route count: %w", err)
	}
	return n, nil
}

// CheapestEver is the cheapest fare ever seen for one route.
type CheapestEver struct {
	Origin      string  `json:"origin"`
	Destination string  `json:"destination"`
	TripType    string  `json:"trip_type"`
	DepartDate  string  `json:"depart_date"`
	ReturnDate  string  `json:"return_date"`
	Airline     string  `json:"airline"`
	Price       float64 `json:"price"`
	Source      string  `json:"source"`
	SeenAt      string  `json:"seen_at"`
}

// CheapestEverPerRoute returns the cheapest-ever fare per route.
func (s *Store) CheapestEverPerRoute() ([]CheapestEver, error) {
	rows, err := s.db.Query(
		`SELECT origin, destination, trip_type, depart_date, return_date,
		        airline, price, source, seen_at
		 FROM sightings ORDER BY price ASC, seen_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("cheapest ever: %w", err)
	}
	defer rows.Close()
	out := []CheapestEver{}
	seen := map[string]bool{}
	for rows.Next() {
		var c CheapestEver
		if err := rows.Scan(&c.Origin, &c.Destination, &c.TripType, &c.DepartDate,
			&c.ReturnDate, &c.Airline, &c.Price, &c.Source, &c.SeenAt); err != nil {
			return nil, fmt.Errorf("scan cheapest ever: %w", err)
		}
		key := c.Origin + "|" + c.Destination
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
	}
	return out, rows.Err()
}
