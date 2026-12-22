package daemon

import (
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/config"
	"github.com/ndemarco/zvolta/internal/metrics"
	"github.com/ndemarco/zvolta/internal/snapshot"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

// newSimulation returns a daemon that manages tank/data on an in-memory ZFS.
func newSimulation(fake *zfstest.Fake) *Daemon {
	cfg := config.Defaults()
	cfg.Datasets = []string{"tank"}
	d := New(cfg, "", slog.New(slog.DiscardHandler))
	d.ZFS.Cmd = fake
	return d
}

// runTicks ticks from start up to and including end.
func runTicks(t *testing.T, d *Daemon, start, end time.Time, every time.Duration) {
	t.Helper()
	for now := start; !now.After(end); now = now.Add(every) {
		if err := d.tick(now); err != nil {
			t.Fatalf("tick at %s: %v", now, err)
		}
	}
}

// A pilot of a few days never reaches a weekly or monthly prune, so this runs
// four months, next to snapshots that belong to sanoid.
func TestFourMonthsOfTicks(t *testing.T) {
	fake := &zfstest.Fake{Datasets: map[string]map[string]string{"tank/data": {
		"org.zvolta:autosnap":         "on",
		"org.zvolta:autoprune":        "on",
		"org.zvolta:snapshot-hourly":  "24",
		"org.zvolta:snapshot-daily":   "7",
		"org.zvolta:snapshot-weekly":  "4",
		"org.zvolta:snapshot-monthly": "3",
	}}}
	d := newSimulation(fake)

	start := time.Date(2026, 3, 10, 9, 15, 0, 0, time.UTC)
	end := time.Date(2026, 7, 10, 14, 30, 0, 0, time.UTC)

	// The daemon ticks every minute. Every quarter hour still hits each boundary
	// and ticks between them, and keeps the test short.
	const step = 15 * time.Minute

	// sanoid keeps adding its own snapshots while Zvolta runs.
	var sanoid []zfstest.Snapshot
	for from := start; !from.After(end); from = from.Add(24 * time.Hour) {
		for _, tier := range []string{"hourly", "daily", "monthly"} {
			s := zfstest.Snapshot{
				Name:  "tank/data@autosnap_" + from.Format("2006-01-02_15:04:05") + "_" + tier,
				Props: map[string]string{"org.example:owner": "sanoid"},
			}
			sanoid = append(sanoid, zfstest.Snapshot{Name: s.Name, Props: maps.Clone(s.Props)})
			fake.Snapshots = append(fake.Snapshots, s)
		}
		to := from.Add(24*time.Hour - step)
		if to.After(end) {
			to = end
		}
		runTicks(t, d, from, to, step)
	}

	date := func(month time.Month, day int) time.Time {
		return time.Date(2026, month, day, 0, 0, 0, 0, time.UTC)
	}
	want := map[snapshot.Tier][]time.Time{
		snapshot.TierDaily: {date(7, 4), date(7, 5), date(7, 6), date(7, 7), date(7, 8), date(7, 9), date(7, 10)},
		// Sundays
		snapshot.TierWeekly:  {date(6, 14), date(6, 21), date(6, 28), date(7, 5)},
		snapshot.TierMonthly: {date(5, 1), date(6, 1), date(7, 1)},
	}
	for h := 23; h >= 0; h-- {
		want[snapshot.TierHourly] = append(want[snapshot.TierHourly],
			time.Date(2026, 7, 10, 14-h, 0, 0, 0, time.UTC))
	}

	// Every tier has its newest snapshots.
	grouped, err := d.Snapshots.ListManaged("tank/data")
	if err != nil {
		t.Fatal(err)
	}
	wantNames := make(map[string]bool)
	for tier, times := range want {
		var got []time.Time
		for _, s := range grouped[tier] {
			got = append(got, s.Timestamp)
		}
		if len(got) < len(times) || !slices.Equal(got[len(got)-len(times):], times) {
			t.Errorf("%s: newest snapshots are\n%v\nwant\n%v", tier, got, times)
		}
		for _, at := range times {
			wantNames["tank/data@"+snapshot.FormatName("zvolta_", at)] = true
		}
	}

	// Nothing else of Zvolta's is left, and nothing of sanoid's changed.
	var gotSanoid []zfstest.Snapshot
	for _, s := range fake.Snapshots {
		if strings.HasPrefix(s.Name, "tank/data@autosnap_") {
			gotSanoid = append(gotSanoid, s)
			continue
		}
		if !wantNames[s.Name] {
			t.Errorf("%s survived, but no tier needs it", s.Name)
		}
		delete(wantNames, s.Name)
	}
	for name := range wantNames {
		t.Errorf("%s is missing", name)
	}
	if !slices.EqualFunc(gotSanoid, sanoid, func(a, b zfstest.Snapshot) bool {
		return a.Name == b.Name && maps.Equal(a.Props, b.Props)
	}) {
		t.Errorf("sanoid's snapshots changed: have %d, want %d", len(gotSanoid), len(sanoid))
	}

	// The reported counts are the retention counts, although some hourly
	// snapshots older than a day survive for the sake of other tiers.
	d.Config.MetricsDir = t.TempDir()
	runTicks(t, d, end.Add(step), end.Add(step), step)
	data, err := os.ReadFile(filepath.Join(d.Config.MetricsDir, metrics.FileName))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		`zvolta_snapshot_count{dataset="tank/data",tier="hourly"} 24`,
		`zvolta_snapshot_count{dataset="tank/data",tier="daily"} 7`,
		`zvolta_snapshot_count{dataset="tank/data",tier="weekly"} 4`,
		`zvolta_snapshot_count{dataset="tank/data",tier="monthly"} 3`,
	} {
		if !strings.Contains(string(data), line+"\n") {
			t.Errorf("missing %q in:\n%s", line, data)
		}
	}
}

func TestOneCatchUpSnapshotAfterDowntime(t *testing.T) {
	stop := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)
	tests := []struct {
		name      string
		restart   time.Time
		wantTiers string
	}{
		{"same day", time.Date(2026, 6, 15, 16, 47, 0, 0, time.UTC), "hourly"},
		{"past midnight", time.Date(2026, 6, 16, 3, 47, 0, 0, time.UTC), "hourly,daily"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &zfstest.Fake{Datasets: map[string]map[string]string{"tank/data": {
				"org.zvolta:autosnap":        "on",
				"org.zvolta:autoprune":       "on",
				"org.zvolta:snapshot-hourly": "24",
				"org.zvolta:snapshot-daily":  "7",
			}}}
			runTicks(t, newSimulation(fake), stop.Add(-2*time.Hour), stop, time.Minute)
			before := fake.Names()

			// A new daemon knows only what ZFS tells it. Run it to the last
			// minute before the next hour, when a regular snapshot is due.
			nextHour := tt.restart.Truncate(time.Hour).Add(time.Hour)
			d := newSimulation(fake)
			runTicks(t, d, tt.restart, nextHour.Add(-time.Minute), time.Minute)

			catchUp := "tank/data@" + snapshot.FormatName("zvolta_", tt.restart)
			if got, want := fake.Names(), append(before, catchUp); !slices.Equal(got, want) {
				t.Fatalf("snapshots = %v\nwant %v", got, want)
			}
			if got := fake.Snapshots[len(fake.Snapshots)-1].Props[snapshot.TierProperty]; got != tt.wantTiers {
				t.Errorf("catch-up tiers = %q, want %q", got, tt.wantTiers)
			}

			runTicks(t, d, nextHour, nextHour, time.Minute)
			regular := "tank/data@" + snapshot.FormatName("zvolta_", nextHour)
			if got := fake.Names(); got[len(got)-1] != regular {
				t.Errorf("newest snapshot = %s, want the schedule to resume with %s", got[len(got)-1], regular)
			}
		})
	}
}
