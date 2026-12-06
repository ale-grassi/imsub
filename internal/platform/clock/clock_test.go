package clock

import (
	"testing"
	"time"
)

func TestNowDefaultsToUTCAndSupportsOverride(t *testing.T) {
	before := time.Now().UTC().Add(-time.Second)
	got := Now()
	after := time.Now().UTC().Add(time.Second)
	if got.Location() != time.UTC {
		t.Fatalf("Now().Location() = %v, want UTC", got.Location())
	}
	if got.Before(before) || got.After(after) {
		t.Fatalf("Now() = %v, want between %v and %v", got, before, after)
	}

	fixed := time.Date(2026, time.May, 1, 12, 30, 0, 0, time.FixedZone("CEST", 2*3600))
	restore := Override(func() time.Time { return fixed })
	defer restore()

	if gotOverride := Now(); !gotOverride.Equal(fixed) || gotOverride.Location() != time.UTC {
		t.Fatalf("Now() with override = %v (%v), want %v (UTC)", gotOverride, gotOverride.Location(), fixed.UTC())
	}

	restore()
	if gotRestored := Now(); gotRestored.Equal(fixed) {
		t.Fatalf("Now() after restore still returned fixed time %v", gotRestored)
	}
}
