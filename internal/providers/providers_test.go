package providers

import (
	"testing"
	"time"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
)

func TestParsePrice(t *testing.T) {
	cases := []struct {
		in   string
		want float64
	}{
		{"$123", 123}, {"$1,234", 1234}, {"123", 123}, {" $89 ", 89},
	}
	for _, c := range cases {
		got, err := ParsePrice(c.in)
		if err != nil || got != c.want {
			t.Errorf("ParsePrice(%q) = %v, %v; want %v", c.in, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "$", "abc", "$-5"} {
		if _, err := ParsePrice(bad); err == nil {
			t.Errorf("ParsePrice(%q) should error", bad)
		}
	}
}

func TestParseSidecarOutput(t *testing.T) {
	q := plan.Query{Origin: "SLC", Destination: "LAS", TripType: plan.TripDay,
		DepartDate: "2026-11-30", ReturnDate: "2026-11-30"}
	data := []byte(`[
		{"airline":"Delta","depart_time":"2026-11-30 08:00","return_time":"2026-11-30 08:35","price":"$1,234","currency":"USD"},
		{"airline":"Delta","depart_time":"2026-11-30 08:00","return_time":"2026-11-30 08:35","price":"$1,234","currency":"USD"},
		{"airline":"Broken","depart_time":"","return_time":"","price":"not-a-price","currency":"USD"}
	]`)
	fares, err := ParseSidecarOutput(data, q, "google-flights")
	if err != nil {
		t.Fatal(err)
	}
	if len(fares) != 1 {
		t.Fatalf("expected deduped single fare, got %d: %+v", len(fares), fares)
	}
	f := fares[0]
	if f.PriceUSD != 1234 || f.Airline != "Delta" || f.Source != "google-flights" || f.TripType != plan.TripDay {
		t.Errorf("fare mismatch: %+v", f)
	}
	empty, err := ParseSidecarOutput([]byte(`[]`), q, "google-flights")
	if err != nil || len(empty) != 0 {
		t.Errorf("empty list should be no-flights, got %v %v", empty, err)
	}
	if _, err := ParseSidecarOutput([]byte(`{oops`), q, "google-flights"); err == nil {
		t.Error("malformed JSON should error")
	}
}

func TestDedupe(t *testing.T) {
	f := Fare{Origin: "SLC", Destination: "LAS", Airline: "Delta", PriceUSD: 100}
	if got := Dedupe([]Fare{f, f, {Origin: "SLC", Destination: "LAS", Airline: "Delta", PriceUSD: 90}}); len(got) != 2 {
		t.Errorf("expected 2 after dedupe, got %d", len(got))
	}
}

func TestCircuitBreakerTransitions(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	b := NewCircuitBreaker(2, time.Minute)
	b.now = func() time.Time { return now }

	if !b.Allow() || b.State() != BreakerClosed {
		t.Fatal("new breaker should be closed and allow calls")
	}
	b.RecordFailure()
	if b.State() != BreakerClosed {
		t.Errorf("one failure below threshold should stay closed, got %s", b.State())
	}
	b.RecordFailure()
	if b.State() != BreakerOpen {
		t.Fatalf("threshold failures should open, got %s", b.State())
	}
	if b.Allow() {
		t.Error("open breaker must not allow calls during cooldown")
	}
	now = now.Add(2 * time.Minute)
	if b.State() != BreakerHalfOpen {
		t.Errorf("after cooldown state should be half-open, got %s", b.State())
	}
	if !b.Allow() {
		t.Error("half-open should allow one trial")
	}
	if b.Allow() {
		t.Error("half-open should allow only one trial")
	}
	b.RecordFailure()
	if b.State() != BreakerOpen {
		t.Errorf("failed trial should re-open, got %s", b.State())
	}
	now = now.Add(2 * time.Minute)
	if !b.Allow() {
		t.Fatal("second trial should be allowed after cooldown")
	}
	b.RecordSuccess()
	if b.State() != BreakerClosed || b.Failures() != 0 {
		t.Errorf("success should close and reset, got %s failures=%d", b.State(), b.Failures())
	}
}
