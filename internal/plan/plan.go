// Package plan builds the set of trip queries for a hunt: day trips and
// weekend trips inside a rolling window starting today (local time).
package plan

import (
	"fmt"
	"sort"
	"time"
)

// TripType classifies a trip shape.
type TripType string

const (
	TripDay     TripType = "day"
	TripWeekend TripType = "weekend"
	TripOther   TripType = "other"
)

// Query is one origin/destination/date combination to price.
type Query struct {
	Origin      string
	Destination string
	TripType    TripType
	DepartDate  string // YYYY-MM-DD
	ReturnDate  string // YYYY-MM-DD
}

const dateLayout = "2006-01-02"

// Classify returns the trip shape for a depart/return pair. A same-day
// pair is a day trip; Fri/Sat out with Sun/Mon back is a weekend trip.
func Classify(depart, ret time.Time) TripType {
	d := depart.Format(dateLayout)
	r := ret.Format(dateLayout)
	if d == r {
		return TripDay
	}
	outOK := depart.Weekday() == time.Friday || depart.Weekday() == time.Saturday
	backOK := ret.Weekday() == time.Sunday || ret.Weekday() == time.Monday
	if outOK && backOK && ret.After(depart) {
		return TripWeekend
	}
	return TripOther
}

// Build generates every day-trip and weekend-trip query in the window
// (today, today+windowDays] — departures start tomorrow: same-day
// departures are mostly already gone, return empty result sets, and
// poison provider health checks. For each origin x destination (origin !=
// destination). Results are interleaved round-robin across routes so a
// query cap still samples every route and both shapes broadly.
func Build(now time.Time, origins, destinations []string, windowDays, maxQueries int) []Query {
	if windowDays < 1 {
		return nil
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())

	// Per-route query lists, each sorted by depart date then shape.
	perRoute := [][]Query{}
	for _, origin := range origins {
		for _, dest := range destinations {
			if origin == dest {
				continue
			}
			route := []Query{}
			for i := 1; i <= windowDays; i++ {
				depart := today.AddDate(0, 0, i)
				// Day trip: out and back the same day.
				route = append(route, Query{
					Origin: origin, Destination: dest, TripType: TripDay,
					DepartDate: depart.Format(dateLayout), ReturnDate: depart.Format(dateLayout),
				})
				// Weekend trips: this depart date to each later
				// Sun/Mon still inside the window.
				if depart.Weekday() == time.Friday || depart.Weekday() == time.Saturday {
					for j := 1; j <= 3; j++ {
						ret := depart.AddDate(0, 0, j)
						if !ret.Before(today.AddDate(0, 0, windowDays)) {
							continue
						}
						if ret.Weekday() == time.Sunday || ret.Weekday() == time.Monday {
							route = append(route, Query{
								Origin: origin, Destination: dest, TripType: TripWeekend,
								DepartDate: depart.Format(dateLayout), ReturnDate: ret.Format(dateLayout),
							})
						}
					}
				}
			}
			sort.Slice(route, func(a, b int) bool {
				if route[a].DepartDate != route[b].DepartDate {
					return route[a].DepartDate < route[b].DepartDate
				}
				return route[a].ReturnDate < route[b].ReturnDate
			})
			perRoute = append(perRoute, route)
		}
	}

	// Round-robin interleave across routes.
	out := []Query{}
	for {
		progressed := false
		for i, route := range perRoute {
			if len(route) > 0 {
				out = append(out, route[0])
				perRoute[i] = route[1:]
				progressed = true
			}
		}
		if !progressed {
			break
		}
	}
	if maxQueries > 0 && len(out) > maxQueries {
		out = out[:maxQueries]
	}
	return out
}

// Label is a human-readable shape label for display.
func Label(t TripType) string {
	switch t {
	case TripDay:
		return "DAY TRIP"
	case TripWeekend:
		return "WEEKEND"
	default:
		return "TRIP"
	}
}

// String renders a query for logs.
func (q Query) String() string {
	return fmt.Sprintf("%s->%s %s %s..%s", q.Origin, q.Destination, q.TripType, q.DepartDate, q.ReturnDate)
}

// ParseDate parses a YYYY-MM-DD date in local time.
func ParseDate(s string) (time.Time, error) {
	t, err := time.ParseInLocation(dateLayout, s, time.Local)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse date %q: %w", s, err)
	}
	return t, nil
}
