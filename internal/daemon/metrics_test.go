package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/config"
	"github.com/ndemarco/zvolta/internal/metrics"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

func TestTickWritesMetrics(t *testing.T) {
	props := map[string]string{
		"org.zvolta:autosnap":        "on",
		"org.zvolta:snapshot-hourly": "24",
		"org.zvolta:snapshot-daily":  "0",
	}
	fake := &zfstest.Fake{Datasets: map[string]map[string]string{"tank/data": props}}
	cfg := config.Defaults()
	cfg.Datasets = []string{"tank"}
	cfg.MetricsDir = t.TempDir()
	d := New(cfg, "", slog.New(slog.DiscardHandler))

	noon := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	const (
		hourly = `zvolta_snapshot_count{dataset="tank/data",tier="hourly"} `
		daily  = `zvolta_snapshot_count{dataset="tank/data",tier="daily"} 0`
		last   = `zvolta_last_snapshot_timestamp_seconds{dataset="tank/data",tier="hourly"} 1780315200`
	)
	check := func(step string, at time.Time, want, wantNot []string) {
		t.Helper()
		_ = d.tick(at)
		data, err := os.ReadFile(filepath.Join(cfg.MetricsDir, metrics.FileName))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range want {
			if !strings.Contains(string(data), line+"\n") {
				t.Errorf("%s: missing %q in:\n%s", step, line, data)
			}
		}
		for _, text := range wantNot {
			if strings.Contains(string(data), text) {
				t.Errorf("%s: unexpected %q in:\n%s", step, text, data)
			}
		}
	}

	d.ZFS.Cmd = fake
	check("first tick", noon, []string{hourly + "1", daily, last, "zvolta_tick_errors_total 0"}, nil)

	d.ZFS.Cmd = failFor{fake, "tank/data"}
	check("unreadable dataset keeps its values", noon.Add(time.Hour),
		[]string{hourly + "1", last, "zvolta_tick_errors_total 1"}, nil)

	d.ZFS.Cmd = fake
	props["org.zvolta:autosnap"] = "off"
	check("unmanaged dataset is dropped", noon.Add(2*time.Hour),
		[]string{"zvolta_tick_errors_total 1"}, []string{"tank/data"})
}
