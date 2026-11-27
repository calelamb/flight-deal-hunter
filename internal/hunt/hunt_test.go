package hunt

import "testing"

func TestParseDisplayTime(t *testing.T) {
	for _, s := range []string{"2026-11-30 08:05", "8:05 AM", "15:04"} {
		if _, ok := ParseDisplayTime(s); !ok {
			t.Errorf("ParseDisplayTime(%q) should parse", s)
		}
	}
	for _, s := range []string{"", "not a time"} {
		if _, ok := ParseDisplayTime(s); ok {
			t.Errorf("ParseDisplayTime(%q) should not parse", s)
		}
	}
}
