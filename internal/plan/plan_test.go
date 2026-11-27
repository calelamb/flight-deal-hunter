package plan

import (
	"testing"
	"time"
)

func TestBuildDayAndWeekendInsideWindow(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.Local) // a Friday
	queries := Build(now, []string{"SLC"}, []string{"LAS"}, 14, 0)
	if len(queries) == 0 {
		t.Fatal("expected queries")
	}
	// Departures start tomorrow (Nov 28): same-day departures are
	// mostly gone and return empty result sets.
	start := time.Date(2026, 11, 28, 0, 0, 0, 0, time.Local)
	end := start.AddDate(0, 0, 14)
	day, weekend := 0, 0
	for _, q := range queries {
		dep, err := ParseDate(q.DepartDate)
		if err != nil {
			t.Fatalf("depart date: %v", err)
		}
		ret, err := ParseDate(q.ReturnDate)
		if err != nil {
			t.Fatalf("return date: %v", err)
		}
		if dep.Before(start) || !dep.Before(end) || ret.Before(start) || !ret.Before(end) {
			t.Errorf("query outside window: %v", q)
		}
		switch q.TripType {
		case TripDay:
			day++
			if q.DepartDate != q.ReturnDate {
				t.Errorf("day trip must be same-day: %v", q)
			}
		case TripWeekend:
			weekend++
			if !(dep.Weekday() == time.Friday || dep.Weekday() == time.Saturday) {
				t.Errorf("weekend depart must be Fri/Sat: %v (%s)", q, dep.Weekday())
			}
			if !(ret.Weekday() == time.Sunday || ret.Weekday() == time.Monday) {
				t.Errorf("weekend return must be Sun/Mon: %v (%s)", q, ret.Weekday())
			}
			if !ret.After(dep) {
				t.Errorf("weekend return must be after depart: %v", q)
			}
		default:
			t.Errorf("unexpected trip type in plan: %v", q)
		}
		if Classify(dep, ret) != q.TripType {
			t.Errorf("Classify disagrees with Build for %v", q)
		}
	}
	if day != 14 {
		t.Errorf("expected 14 day trips, got %d", day)
	}
	if weekend != 6 {
		t.Errorf("expected 6 weekend trips, got %d", weekend)
	}
}

func TestBuildSkipsOriginEqualsDestinationAndCaps(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.Local)
	queries := Build(now, []string{"SLC"}, []string{"SLC", "LAS", "DEN"}, 14, 5)
	if len(queries) != 5 {
		t.Fatalf("expected cap of 5, got %d", len(queries))
	}
	dests := map[string]bool{}
	for _, q := range queries {
		if q.Origin == q.Destination {
			t.Errorf("origin==destination query: %v", q)
		}
		dests[q.Destination] = true
	}
	if len(dests) < 2 {
		t.Errorf("capped plan should sample multiple routes, got %v", dests)
	}
}

func TestClassify(t *testing.T) {
	fri := time.Date(2026, 11, 27, 0, 0, 0, 0, time.Local)
	sun := fri.AddDate(0, 0, 2)
	wed := time.Date(2026, 11, 25, 0, 0, 0, 0, time.Local)
	if got := Classify(fri, fri); got != TripDay {
		t.Errorf("same day: got %s want day", got)
	}
	if got := Classify(fri, sun); got != TripWeekend {
		t.Errorf("Fri->Sun: got %s want weekend", got)
	}
	if got := Classify(wed, wed.AddDate(0, 0, 1)); got != TripOther {
		t.Errorf("Wed->Thu: got %s want other", got)
	}
}
