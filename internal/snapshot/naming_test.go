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
	tests := []struct {
		name    string
		input   string
		prefix  string
		want    ParsedName
		wantErr bool
	}{
		{
			name:   "new format — no tier in name",
			input:  "zvolta_2026-03-05T14-00-00Z",
			prefix: "zvolta_",
			want: ParsedName{
				Prefix:    "zvolta_",
				Tier:      "", // tier resolved from property by caller
				Timestamp: time.Date(2026, 3, 5, 14, 0, 0, 0, time.UTC),
			},
		},
		{
			name:   "legacy format — hourly",
			input:  "zvolta_hourly_2026-03-05T14-00-00Z",
			prefix: "zvolta_",
			want: ParsedName{
				Prefix:    "zvolta_",
				Tier:      TierHourly,
				Timestamp: time.Date(2026, 3, 5, 14, 0, 0, 0, time.UTC),
			},
		},
		{
			name:   "legacy format — frequent",
			input:  "zvolta_frequent_2026-03-05T14-15-00Z",
			prefix: "zvolta_",
			want: ParsedName{
				Prefix:    "zvolta_",
				Tier:      TierFrequent,
				Timestamp: time.Date(2026, 3, 5, 14, 15, 0, 0, time.UTC),
			},
		},
		{
			name:   "custom prefix new format",
			input:  "mysnaps_2026-01-01T00-00-00Z",
			prefix: "mysnaps_",
			want: ParsedName{
				Prefix:    "mysnaps_",
				Tier:      "",
				Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			},
		},
		{
			name:   "custom prefix legacy format",
			input:  "mysnaps_daily_2026-01-01T00-00-00Z",
			prefix: "mysnaps_",
			want: ParsedName{
				Prefix:    "mysnaps_",
				Tier:      TierDaily,
				Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
			},
		},
		{
			name:    "wrong prefix",
			input:   "other_2026-03-05T14-00-00Z",
			prefix:  "zvolta_",
			wantErr: true,
		},
		{
			name:    "invalid legacy tier",
			input:   "zvolta_biweekly_2026-03-05T14-00-00Z",
			prefix:  "zvolta_",
			wantErr: true,
		},
		{
			name:    "garbage after prefix",
			input:   "zvolta_notatimestamp",
			prefix:  "zvolta_",
			wantErr: true,
		},
		{
			name:    "empty after prefix",
			input:   "zvolta_",
			prefix:  "zvolta_",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseName(tt.input, tt.prefix)
			if tt.wantErr {
				if err == nil {
					t.Errorf("ParseName(%q) expected error, got %+v", tt.input, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseName(%q) unexpected error: %v", tt.input, err)
			}
			if got.Prefix != tt.want.Prefix || got.Tier != tt.want.Tier || !got.Timestamp.Equal(tt.want.Timestamp) {
				t.Errorf("ParseName(%q) = %+v, want %+v", tt.input, got, tt.want)
			}
		})
	}
}

func TestRoundTripNewFormat(t *testing.T) {
	prefix := "zvolta_"
	ts := time.Date(2026, 6, 15, 8, 30, 0, 0, time.UTC)
	name := FormatName(prefix, ts)
	parsed, err := ParseName(name, prefix)
	if err != nil {
		t.Fatalf("round-trip failed: %v", err)
	}
	if parsed.Tier != "" {
		t.Errorf("new-format names should have empty Tier; got %q", parsed.Tier)
	}
	if !parsed.Timestamp.Equal(ts) {
		t.Errorf("timestamp: got %v, want %v", parsed.Timestamp, ts)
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
