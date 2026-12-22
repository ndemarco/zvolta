package main

import (
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/policy"
	"github.com/ndemarco/zvolta/internal/snapshot"
)

func TestStatusCell(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	p := &policy.Policy{
		FrequentPeriod: 5,
		Retention: map[snapshot.Tier]int{
			snapshot.TierFrequent: 12, snapshot.TierHourly: 24, snapshot.TierDaily: 0,
		},
	}
	for _, tt := range []struct {
		tier snapshot.Tier
		age  time.Duration // negative: no snapshot
		want string
	}{
		{snapshot.TierFrequent, 3 * time.Minute, "12@5m, 3m ago"},
		{snapshot.TierHourly, 20 * time.Second, "24, 0m ago"},
		{snapshot.TierHourly, 119 * time.Minute, "24, 119m ago"},
		{snapshot.TierHourly, 47 * time.Hour, "24, 47h ago"},
		{snapshot.TierHourly, 50 * time.Hour, "24, 2d ago"},
		{snapshot.TierHourly, -1, "24, none yet"},
		{snapshot.TierDaily, -1, "0"},
		{snapshot.TierWeekly, -1, "-"},
		{snapshot.TierWeekly, 72 * time.Hour, "-, 3d ago"},
	} {
		var last time.Time
		if tt.age >= 0 {
			last = now.Add(-tt.age)
		}
		if got := statusCell(p, tt.tier, last, now); got != tt.want {
			t.Errorf("%s, age %v: got %q, want %q", tt.tier, tt.age, got, tt.want)
		}
	}
}
