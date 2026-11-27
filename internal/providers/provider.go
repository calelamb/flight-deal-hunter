// Package providers defines the fare-provider adapter interface and
// shared fare types. Adding a provider means adding one file that
// implements Provider; the orchestrator never changes.
package providers

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
)

// Fare is one priced itinerary returned by a provider.
type Fare struct {
	Origin      string        `json:"origin"`
	Destination string        `json:"destination"`
	TripType    plan.TripType `json:"trip_type"`
	DepartDate  string        `json:"depart_date"`
	ReturnDate  string        `json:"return_date"`
	Airline     string        `json:"airline"`
	DepartTime  string        `json:"depart_time"` // as returned by the source, e.g. "8:05 AM"
	ReturnTime  string        `json:"return_time"`
	PriceUSD    float64       `json:"price_usd"`
	Currency    string        `json:"currency"`
	Source      string        `json:"source"`
}

// Provider is a fare source adapter.
type Provider interface {
	// Name is the stable source label stored on every fare.
	Name() string
	// Fetch returns fares for one query. An empty slice with a nil
	// error means "no flights found"; a non-nil error is a provider
	// failure and must never be silently treated as zero fares by
	// callers.
	Fetch(ctx context.Context, q plan.Query) ([]Fare, error)
}

// ParsePrice parses display prices such as "$123", "$1,234" or "123".
func ParsePrice(s string) (float64, error) {
	cleaned := strings.TrimSpace(s)
	cleaned = strings.TrimPrefix(cleaned, "$")
	cleaned = strings.ReplaceAll(cleaned, ",", "")
	cleaned = strings.TrimSpace(cleaned)
	if cleaned == "" {
		return 0, fmt.Errorf("empty price")
	}
	v, err := strconv.ParseFloat(cleaned, 64)
	if err != nil {
		return 0, fmt.Errorf("parse price %q: %w", s, err)
	}
	if v < 0 {
		return 0, fmt.Errorf("negative price %q", s)
	}
	return v, nil
}

// Dedupe removes exact duplicate fares (same airline, times and price
// for the same trip), preserving first-seen order.
func Dedupe(fares []Fare) []Fare {
	seen := map[string]bool{}
	out := make([]Fare, 0, len(fares))
	for _, f := range fares {
		key := strings.Join([]string{
			f.Origin, f.Destination, f.DepartDate, f.ReturnDate,
			f.Airline, f.DepartTime, f.ReturnTime,
			strconv.FormatFloat(f.PriceUSD, 'f', 2, 64),
		}, "|")
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, f)
	}
	return out
}

// SortByPrice returns a copy sorted cheapest first, then by date.
func SortByPrice(fares []Fare) []Fare {
	out := append([]Fare(nil), fares...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].PriceUSD != out[j].PriceUSD {
			return out[i].PriceUSD < out[j].PriceUSD
		}
		if out[i].DepartDate != out[j].DepartDate {
			return out[i].DepartDate < out[j].DepartDate
		}
		return out[i].Airline < out[j].Airline
	})
	return out
}
