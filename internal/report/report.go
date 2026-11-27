// Package report renders hunt results as a compact ranked text report.
package report

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
	"github.com/calelamb/flight-deal-hunter/internal/store"
)

// Print writes the ranked report for one hunt result.
func Print(w io.Writer, fares []store.AnnotatedFare, statuses []store.ProviderStatus, threshold float64, queries int) {
	sorted := make([]store.AnnotatedFare, len(fares))
	copy(sorted, fares)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].PriceUSD < sorted[j].PriceUSD })

	fmt.Fprintf(w, "\n=== Flight Deal Hunter ===\n")
	fmt.Fprintf(w, "Queries: %d   Fares found: %d   Standout threshold: $%.0f\n\n", queries, len(fares), threshold)

	if len(sorted) == 0 {
		fmt.Fprintln(w, "No fares found in this run. Provider status below shows why.")
	} else {
		fmt.Fprintln(w, "-- Top deals --")
		limit := min(15, len(sorted))
		for _, f := range sorted[:limit] {
			fmt.Fprintln(w, FormatDeal(f, threshold))
		}

		fmt.Fprintln(w, "\n-- Cheapest per origin --")
		best := map[string]store.AnnotatedFare{}
		order := []string{}
		for _, f := range sorted { // cheapest first, so first per origin wins
			if _, ok := best[f.Origin]; !ok {
				best[f.Origin] = f
				order = append(order, f.Origin)
			}
		}
		sort.Strings(order)
		for _, origin := range order {
			f := best[origin]
			fmt.Fprintf(w, "  %s: %s  %s  %s..%s  $%.0f\n",
				origin, f.Destination, plan.Label(f.TripType), f.DepartDate, f.ReturnDate, f.PriceUSD)
		}

		fmt.Fprintln(w, "\n-- Movement (vs prior sightings) --")
		drops := []store.AnnotatedFare{}
		recordLows := []store.AnnotatedFare{}
		for _, f := range fares {
			if f.DeltaUSD != nil && *f.DeltaUSD < 0 {
				drops = append(drops, f)
			}
			if f.IsRecordLow {
				recordLows = append(recordLows, f)
			}
		}
		sort.Slice(drops, func(i, j int) bool { return *drops[i].DeltaUSD < *drops[j].DeltaUSD })
		if len(drops) == 0 && len(recordLows) == 0 {
			fmt.Fprintln(w, "  No drops or record lows (first sightings have no history yet).")
		}
		for _, f := range drops[:min(10, len(drops))] {
			fmt.Fprintf(w, "  DROP $%.0f (was $%.0f): %s->%s %s..%s now $%.0f\n",
				-*f.DeltaUSD, *f.PreviousPrice, f.Origin, f.Destination, f.DepartDate, f.ReturnDate, f.PriceUSD)
		}
		for _, f := range recordLows[:min(10, len(recordLows))] {
			fmt.Fprintf(w, "  RECORD LOW: %s->%s %s..%s $%.0f\n",
				f.Origin, f.Destination, f.DepartDate, f.ReturnDate, f.PriceUSD)
		}
	}

	fmt.Fprintln(w, "\n-- Provider status --")
	if len(statuses) == 0 {
		fmt.Fprintln(w, "  (no providers ran)")
	}
	for _, s := range statuses {
		line := fmt.Sprintf("  %s: queries=%d ok=%d failed=%d fares=%d circuit=%s",
			s.Name, s.Queries, s.Successes, s.Failures, s.Fares, s.CircuitState)
		if s.LastError != "" {
			line += "  last_error=" + s.LastError
		}
		fmt.Fprintln(w, line)
	}
}

// FormatDeal renders one deal line, flagging standouts.
func FormatDeal(f store.AnnotatedFare, threshold float64) string {
	flags := []string{}
	if f.PriceUSD <= threshold {
		flags = append(flags, "★ STANDOUT")
	}
	if f.IsRecordLow {
		flags = append(flags, "RECORD LOW")
	}
	if f.DeltaUSD != nil && *f.DeltaUSD < 0 {
		flags = append(flags, fmt.Sprintf("▼ $%.0f", -*f.DeltaUSD))
	}
	suffix := ""
	if len(flags) > 0 {
		suffix = "  [" + strings.Join(flags, " · ") + "]"
	}
	times := strings.TrimSpace(f.DepartTime + " → " + f.ReturnTime)
	if times == "→" {
		times = "times as returned"
	}
	return fmt.Sprintf("  %s → %s  %-8s  %s → %s  %-18s  %-22s  $%.0f  (%s)%s",
		f.Origin, f.Destination, plan.Label(f.TripType), f.DepartDate, f.ReturnDate,
		airlineOrDash(f.Airline), times, f.PriceUSD, f.Source, suffix)
}

func airlineOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "—"
	}
	return s
}
