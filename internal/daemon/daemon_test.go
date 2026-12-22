package daemon

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/config"
	"github.com/ndemarco/zvolta/internal/snapshot"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

// Midnight on Sunday 1 February 2026 starts an hour, a day, a week and a month.
func TestTickTakesOneSnapshotForAllDueTiers(t *testing.T) {
	fake := &zfstest.Fake{Datasets: map[string]map[string]string{
		"tank/data": {
			"org.zvolta:autosnap":         "on",
			"org.zvolta:autoprune":        "on",
			"org.zvolta:snapshot-hourly":  "24",
			"org.zvolta:snapshot-daily":   "7",
			"org.zvolta:snapshot-weekly":  "4",
			"org.zvolta:snapshot-monthly": "3",
		},
	}}
	cfg := config.Defaults()
	cfg.Datasets = []string{"tank"}
	d := New(cfg, "", slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.ZFS.Cmd = fake

	midnight := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)
	for _, now := range []time.Time{midnight.Add(-time.Hour), midnight, midnight.Add(time.Minute)} {
		if err := d.tick(now); err != nil {
			t.Fatalf("tick at %v: %v", now, err)
		}
	}

	if len(fake.Snapshots) != 2 {
		t.Fatalf("snapshots = %v, want one at 23:00 and one at midnight", fake.Names())
	}
	got := fake.Snapshots[1]
	if got.Name != "tank/data@zvolta_2026-02-01T00-00-00Z" {
		t.Errorf("name = %q", got.Name)
	}
	if tiers := got.Props[snapshot.TierProperty]; tiers != "hourly,daily,weekly,monthly" {
		t.Errorf("tiers = %q, want hourly,daily,weekly,monthly", tiers)
	}
}
