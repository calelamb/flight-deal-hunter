package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/calelamb/flight-deal-hunter/internal/plan"
	"github.com/calelamb/flight-deal-hunter/internal/providers"
)

func fare(price float64) providers.Fare {
	return providers.Fare{
		Origin: "SLC", Destination: "LAS", TripType: plan.TripDay,
		DepartDate: "2026-11-30", ReturnDate: "2026-11-30",
		Airline: "Delta", DepartTime: "2026-11-30 08:00",
		ReturnTime: "2026-11-30 08:35", PriceUSD: price,
		Currency: "USD", Source: "test-source",
	}
}

func TestMovementMathAgainstTempDB(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

	first, err := st.InsertAnnotated(fare(200), now)
	if err != nil {
		t.Fatal(err)
	}
	if first.PreviousPrice != nil || first.IsRecordLow {
		t.Errorf("first sighting should have no previous price and not be a record low: %+v", first)
	}

	second, err := st.InsertAnnotated(fare(150), now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if second.PreviousPrice == nil || *second.PreviousPrice != 200 {
		t.Errorf("previous price should be 200: %+v", second)
	}
	if second.DeltaUSD == nil || *second.DeltaUSD != -50 {
		t.Errorf("delta should be -50: %+v", second)
	}
	if !second.IsRecordLow {
		t.Error("150 below all prior prices should be a record low")
	}

	third, err := st.InsertAnnotated(fare(160), now.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if third.DeltaUSD == nil || *third.DeltaUSD != 10 || third.IsRecordLow {
		t.Errorf("third sighting should be +10 and not a record low: %+v", third)
	}

	best, err := st.BestDeals()
	if err != nil {
		t.Fatal(err)
	}
	if len(best) != 1 || best[0].PriceUSD != 150 {
		t.Errorf("best deal should be the $150 sighting: %+v", best)
	}

	cheapest, err := st.CheapestEverPerRoute()
	if err != nil {
		t.Fatal(err)
	}
	if len(cheapest) != 1 || cheapest[0].Price != 150 {
		t.Errorf("cheapest ever: %+v", cheapest)
	}

	history, err := st.RouteHistory("SLC", "LAS")
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 3 {
		t.Errorf("expected 3 history points, got %d", len(history))
	}

	runID, err := st.StartRun(now, 3)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.FinishRun(runID, now.Add(time.Minute), 3,
		[]ProviderStatus{{Name: "test-source", Queries: 3, Successes: 3, CircuitState: "closed"}}); err != nil {
		t.Fatal(err)
	}
	run, err := st.LastRun()
	if err != nil || run == nil {
		t.Fatalf("last run: %v %+v", err, run)
	}
	if run.FaresFound != 3 || len(run.Providers) != 1 || run.Providers[0].Name != "test-source" {
		t.Errorf("run status round-trip: %+v", run)
	}
}
