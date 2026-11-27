# Flight Deal Hunter

A product-grade flight deal hunting system in Go. It hunts the cheapest
flights out of configurable home airports (default **PVU** and **SLC**) for
day trips and weekend trips, tracks every price it sees in SQLite, detects
drops and record lows against that history, and serves a web dashboard of
the deals it actually found.

Every fare shown anywhere — CLI report, JSON API, dashboard — comes from a
live provider response in a hunt run. There are no sample, hardcoded, or
fallback fares anywhere in the system.

## The dashboard

Dark, self-contained (all assets embedded in the binary, no CDNs, works
offline), and built only from real database contents:

- **Header summary strip** — cheapest deal overall, cheapest per origin,
  routes tracked, last hunt time, and per-source status chips (a provider
  whose circuit is open is visibly flagged, not hidden).
- **Deal cards ranked by price** — big airport codes with city names,
  dates, airline, times as returned, a DAY TRIP / WEEKEND badge, standout
  (≤ threshold) and record-low / price-drop badges from the data, and a
  per-route price-history sparkline drawn from SQLite sightings.
- **Filters** — search, origin, trip shape, sort (price / date / biggest
  drop), standouts only.
- **Empty state** — with an empty database the UI says so and shows the
  `flight-hunter hunt` command instead of inventing placeholder deals.

## Install

```sh
# 1. Build the binary (Go 1.27+, pure Go — no cgo)
go build -o flight-hunter ./cmd/flight-hunter

# 2. Set up the Google Flights sidecar (creates sidecar/.venv)
./scripts/setup-sidecar.sh
```

## Usage

```sh
# Hunt with defaults (PVU+SLC, 20 destinations, 14-day window)
./flight-hunter hunt

# Reduced hunt
./flight-hunter hunt --origins PVU,SLC --destinations LAS,AZA,DEN,SFO,LAX

# Machine-readable hunt output
./flight-hunter hunt --json

# Dashboard on http://localhost:8420
./flight-hunter serve
./flight-hunter serve --addr :8420

# Cheapest-ever fare per route
./flight-hunter history
./flight-hunter history --json
```

## How it works

```
            ┌─────────────┐   queries    ┌──────────────────┐
 today ───▶ │ plan        │ ───────────▶ │ hunt orchestrator│
 window     │ day/weekend │              │ worker pool ·    │
            └─────────────┘              │ timeouts · retry │
                                         │ circuit breaker  │
                                         └───────┬──────────┘
                                                 │ Provider interface
                                    ┌────────────▼────────────┐
                                    │ GoogleFlights adapter   │
                                    │ stdin/stdout JSON       │
                                    └────────────┬────────────┘
                                    ┌────────────▼────────────┐
                                    │ sidecar/fetch.py        │
                                    │ fast-flights (Google)   │
                                    └─────────────────────────┘
                                                 │ every fare
                                         ┌───────▼──────────┐
                                         │ SQLite store     │──▶ report (CLI)
                                         │ sightings · runs │──▶ web dashboard + API
                                         └──────────────────┘
```

- **Planning** (`internal/plan`) — rolling window from today (local time).
  Day trips: out and back the same day. Weekend trips: out Fri/Sat, back
  Sun/Mon. Queries are interleaved across routes so the configurable query
  cap still samples every route.
- **Orchestrator** (`internal/hunt`) — bounded worker pool, per-query and
  per-provider timeouts via `context`, retry with backoff on transient
  errors, and a per-provider circuit breaker: after N consecutive failures
  the provider is skipped for a cooldown and its run status reports
  `circuit open`. A dead provider degrades gracefully — it appears in the
  run status with its last error, never as zero fares.
- **Providers** (`internal/providers`) — a small interface:
  `Name()` + `Fetch(ctx, query) ([]Fare, error)`. The first provider is
  Google Flights via the Python sidecar. **Adding a second provider
  (e.g. Duffel or Amadeus) is one new file** implementing that interface
  plus one line appending it to the provider list in
  `cmd/flight-hunter/main.go`; the orchestrator, store, report, and web
  layers do not change.
- **Sidecar** (`sidecar/fetch.py`) — reads one JSON query on stdin
  (`origin`, `destination`, `depart_date`, `return_date`), prints a JSON
  fare list on stdout, exits non-zero with an error on stderr on failure.
  `FlightsNotFound` from fast-flights is "no flights" (empty list);
  anything else is a provider error. Prices are parsed defensively on the
  Go side (`$`, commas stripped); fare rows with unparseable prices are
  skipped, malformed JSON fails the query.
- **Store** (`internal/store`) — SQLite via `modernc.org/sqlite`.
  `sightings` holds every fare from every hunt; `runs` holds per-run
  query/fare counts and per-provider status JSON. Each fare is annotated
  against prior sightings of the same origin+destination+dates: previous
  price, delta, and a record-low flag.
- **Web** (`internal/web`) — embedded assets, JSON API:
  `GET /api/deals` (current best per trip + movement + route history),
  `GET /api/history?origin=&destination=` (sightings series for charts),
  `GET /api/status` (last run + provider health).

## Configuration

Built-in defaults, overlaid by an optional JSON config file (`--config`),
overlaid by explicitly-set CLI flags. See
[config.example.json](config.example.json).

| Setting | Flag | Default |
| --- | --- | --- |
| Origins | `--origins` | `PVU,SLC` |
| Destinations | `--destinations` | LAS, AZA, PHX, DEN, LAX, SFO, OAK, SNA, SAN, SEA, PDX, BOI, RNO, TUS, ABQ, AUS, DFW, DAL, ORD, MDW |
| Window days | `--days` | 14 |
| Max queries / run | `--max-queries` | 80 |
| Standout threshold | `--threshold` | $120 |
| DB path | `--db` | `data/flight-hunter.db` |
| Server address | `--addr` (serve) | `:8420` |
| Log level | `--log-level` | `info` |

Further knobs (provider timeout, concurrency, retries, request delay,
circuit-breaker threshold/cooldown, sidecar paths) are config-file only;
see `internal/config/config.go`.

## Limitations

- Google Flights is scraped via the open-source `fast-flights` library;
  scraping is inherently fragile and results can change or break upstream.
- Prices are snapshots at hunt time, for one adult in economy, and may
  differ at booking. This is a hunting/tracking tool, **not a booking
  tool** — always verify the fare before buying.
- Day-trip "time at destination" cannot be derived from a round-trip
  search result alone (the source returns outbound legs with the
  round-trip price), so day trips are accepted with times as returned;
  nonsensical rows (arrival not after departure) are rejected.
- Only fares a provider actually returned are stored or shown. Routes
  that error are reported in the run status, never filled in.

## Roadmap

- Second provider (Duffel / Amadeus) behind the same `Provider` interface.
- Scheduled hunts and standout alerts.
- Price-drop notifications.

## Development

```sh
make build   # go build -o flight-hunter ./cmd/flight-hunter
make test    # go test ./...
make vet     # go vet ./...
```

Tests cover non-network logic only: date planning and weekday
correctness, trip classification, dedupe, price/sidecar parsing,
movement math against a temporary SQLite database, config precedence,
and circuit-breaker open/half-open/close transitions.

## License

MIT — see [LICENSE](LICENSE). Copyright (c) 2026 Cale Lamb.
