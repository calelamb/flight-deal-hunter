#!/usr/bin/env python3
"""Google Flights sidecar for flight-deal-hunter.

Reads one JSON query on stdin:
  {"origin": "SLC", "destination": "LAS",
   "depart_date": "2026-01-10", "return_date": "2026-01-10"}

Prints a JSON list of fares on stdout:
  [{"airline": "...", "depart_time": "...", "return_time": "...",
    "price": "$123", "currency": "USD"}]

"No flights" is an empty list with exit 0. Any real failure exits
non-zero with the error on stderr, which the Go adapter records as a
provider error (never as zero fares).
"""

import json
import sys


def _is_not_found(exc: BaseException) -> bool:
    return type(exc).__name__ == "FlightsNotFound"


def main() -> int:
    try:
        query = json.load(sys.stdin)
        origin = query["origin"]
        destination = query["destination"]
        depart_date = query["depart_date"]
        return_date = query["return_date"]
    except Exception as exc:  # bad input is a hard failure
        print(f"invalid query: {exc}", file=sys.stderr)
        return 2

    try:
        from fast_flights import (
            FlightQuery,
            Passengers,
            create_query,
            get_flights,
        )
    except Exception as exc:
        print(f"fast_flights import failed: {exc}", file=sys.stderr)
        return 3

    try:
        q = create_query(
            flights=[
                FlightQuery(date=depart_date, from_airport=origin, to_airport=destination),
                FlightQuery(date=return_date, from_airport=destination, to_airport=origin),
            ],
            trip="round-trip",
            seat="economy",
            passengers=Passengers(adults=1),
            currency="USD",
        )
        result = get_flights(q)
    except Exception as exc:
        if _is_not_found(exc):
            print("[]")
            return 0
        print(f"get_flights failed: {exc}", file=sys.stderr)
        return 1

    # fast-flights result shape: the result itself is the list in v3
    # (older docs describe a `.flights` attribute with .name/.departure/
    # .arrival/.price items). Handle both.
    items = list(result) if isinstance(result, (list, tuple)) else []
    if not items:
        items = list(getattr(result, "flights", []) or [])

    def fmt_dt(value) -> str:
        if value is None:
            return ""
        date = getattr(value, "date", None)
        time = getattr(value, "time", None)
        if date and time:
            try:
                y, mo, d = (list(date) + [1, 1, 1])[:3]
                hh, mm = (list(time) + [0, 0])[:2]
                return f"{int(y):04d}-{int(mo):02d}-{int(d):02d} {int(hh):02d}:{int(mm):02d}"
            except Exception:
                pass
        return str(value)

    fares = []
    for flight in items:
        price = getattr(flight, "price", "")
        if price is None or str(price).strip() == "":
            continue
        # v3.1 shape: .airlines (names) + .flights (legs).
        airline = str(getattr(flight, "name", "") or "")
        if not airline:
            airlines = getattr(flight, "airlines", None) or []
            airline = ", ".join(str(a) for a in airlines)
        depart_time = fmt_dt(getattr(flight, "departure", None))
        return_time = fmt_dt(getattr(flight, "arrival", None))
        legs = getattr(flight, "flights", None) or []
        if legs:
            depart_time = fmt_dt(getattr(legs[0], "departure", None)) or depart_time
            return_time = fmt_dt(getattr(legs[-1], "arrival", None)) or return_time
        fares.append(
            {
                "airline": airline,
                "depart_time": depart_time,
                "return_time": return_time,
                "price": str(price),
                "currency": "USD",
            }
        )
    json.dump(fares, sys.stdout)
    sys.stdout.write("\n")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
