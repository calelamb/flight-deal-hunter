package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strings"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
)

// GoogleFlights shells out to the Python sidecar (sidecar/fetch.py,
// powered by the open-source fast-flights library) once per query. The
// sidecar reads one JSON query on stdin and prints a JSON fare list on
// stdout; a non-zero exit is a provider error.
type GoogleFlights struct {
	Python string // interpreter, e.g. sidecar/.venv/bin/python
	Script string // path to fetch.py
}

// Name implements Provider.
func (g *GoogleFlights) Name() string { return "google-flights" }

type sidecarQuery struct {
	Origin      string `json:"origin"`
	Destination string `json:"destination"`
	DepartDate  string `json:"depart_date"`
	ReturnDate  string `json:"return_date"`
}

type sidecarFare struct {
	Airline    string `json:"airline"`
	DepartTime string `json:"depart_time"`
	ReturnTime string `json:"return_time"`
	Price      string `json:"price"`
	Currency   string `json:"currency"`
}

// Fetch implements Provider.
func (g *GoogleFlights) Fetch(ctx context.Context, q plan.Query) ([]Fare, error) {
	payload, err := json.Marshal(sidecarQuery{
		Origin: q.Origin, Destination: q.Destination,
		DepartDate: q.DepartDate, ReturnDate: q.ReturnDate,
	})
	if err != nil {
		return nil, fmt.Errorf("google-flights: encode query: %w", err)
	}

	cmd := exec.CommandContext(ctx, g.Python, g.Script)
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		// Keep the recorded error compact and single-line.
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return nil, fmt.Errorf("google-flights sidecar: %s", msg)
	}
	fares, err := ParseSidecarOutput(stdout.Bytes(), q, g.Name())
	if err != nil {
		return nil, err
	}
	return fares, nil
}

// ParseSidecarOutput converts sidecar JSON into fares for q. Rows with
// an unparseable price are skipped (a malformed row must not fail the
// whole query), but malformed JSON is an error.
func ParseSidecarOutput(data []byte, q plan.Query, source string) ([]Fare, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var raw []sidecarFare
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("google-flights: parse sidecar output: %w", err)
	}
	fares := make([]Fare, 0, len(raw))
	for _, r := range raw {
		price, err := ParsePrice(r.Price)
		if err != nil {
			continue
		}
		currency := r.Currency
		if currency == "" {
			currency = "USD"
		}
		fares = append(fares, Fare{
			Origin: q.Origin, Destination: q.Destination, TripType: q.TripType,
			DepartDate: q.DepartDate, ReturnDate: q.ReturnDate,
			Airline:    strings.TrimSpace(r.Airline),
			DepartTime: strings.TrimSpace(r.DepartTime),
			ReturnTime: strings.TrimSpace(r.ReturnTime),
			PriceUSD:   price, Currency: currency, Source: source,
		})
	}
	return Dedupe(fares), nil
}
