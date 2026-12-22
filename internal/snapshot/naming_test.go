package snapshot

import (
	"testing"
	"time"
)

func TestFormatName(t *testing.T) {
	ts := time.Date(2026, 3, 5, 14, 0, 0, 0, time.UTC)
	got := FormatName("zvolta_", ts)
	want := "zvolta_2026-03-05T14-00-00Z"
	if got != want {
		t.Errorf("FormatName = %q, want %q", got, want)
	}
}

func TestFormatNameConvertsToUTC(t *testing.T) {
	est := time.FixedZone("EST", -5*3600)
	ts := time.Date(2026, 3, 5, 9, 0, 0, 0, est) // 09:00 EST = 14:00 UTC
	got := FormatName("zvolta_", ts)
	want := "zvolta_2026-03-05T14-00-00Z"
	if got != want {
		t.Errorf("FormatName = %q, want %q", got, want)
	}
}

func TestParseName(t *testing.T) {
	got, err := ParseName("mysnaps_2026-03-05T14-15-00Z", "mysnaps_")
	if want := time.Date(2026, 3, 5, 14, 15, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
	for _, name := range []string{
		"other_2026-03-05T14-00-00Z",
		"zvolta_hourly_2026-03-05T14-00-00Z",
		"zvolta_notatimestamp",
		"zvolta_",
	} {
		if _, err := ParseName(name, "zvolta_"); err == nil {
			t.Errorf("ParseName(%q) should fail", name)
		}
	}
}

func TestParseTier(t *testing.T) {
	for _, tier := range AllTiers() {
		got, err := ParseTier(string(tier))
		if err != nil {
			t.Errorf("ParseTier(%q) unexpected error: %v", tier, err)
		}
		if got != tier {
			t.Errorf("ParseTier(%q) = %q, want %q", tier, got, tier)
		}
	}

	_, err := ParseTier("invalid")
	if err == nil {
		t.Error("ParseTier(\"invalid\") expected error")
	}
}
