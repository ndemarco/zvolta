// Package metrics writes Zvolta's state for Prometheus, as a file read by
// node_exporter's textfile collector.
package metrics

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/ndemarco/zvolta/internal/snapshot"
)

// FileName is the file written to the metrics directory.
const FileName = "zvolta.prom"

// TierStats describes one tier of one dataset.
type TierStats struct {
	Count int
	Last  time.Time // newest snapshot; zero if there is none
}

// Metrics is the state reported to Prometheus.
type Metrics struct {
	Datasets   map[string]map[snapshot.Tier]TierStats
	LastTick   time.Time
	TickErrors int // ticks that had an error since the daemon started
}

// Write replaces the metrics file in dir. It writes a temporary file and
// renames it, so a reader never sees a partial one. The temporary name does not
// end in .prom, so node_exporter ignores it.
func (m *Metrics) Write(dir string) error {
	path := filepath.Join(dir, FileName)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(m.render()), 0644); err != nil {
		return fmt.Errorf("writing metrics: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("writing metrics: %w", err)
	}
	return nil
}

func (m *Metrics) render() string {
	var last, count []string
	for dataset, tiers := range m.Datasets {
		for tier, s := range tiers {
			labels := fmt.Sprintf("{dataset=%q,tier=%q}", dataset, tier)
			count = append(count, fmt.Sprintf("zvolta_snapshot_count%s %d\n", labels, s.Count))
			if !s.Last.IsZero() {
				last = append(last, fmt.Sprintf("zvolta_last_snapshot_timestamp_seconds%s %d\n", labels, s.Last.Unix()))
			}
		}
	}

	var out strings.Builder
	family := func(name, kind, help string, lines ...string) {
		if len(lines) == 0 {
			return
		}
		sort.Strings(lines)
		fmt.Fprintf(&out, "# HELP %s %s\n# TYPE %s %s\n%s", name, help, name, kind, strings.Join(lines, ""))
	}
	family("zvolta_last_snapshot_timestamp_seconds", "gauge", "Unix time of the newest snapshot of a tier.", last...)
	family("zvolta_snapshot_count", "gauge", "Snapshots a tier has.", count...)
	family("zvolta_last_tick_timestamp_seconds", "gauge", "Unix time the daemon last finished checking its datasets.",
		fmt.Sprintf("zvolta_last_tick_timestamp_seconds %d\n", m.LastTick.Unix()))
	family("zvolta_tick_errors_total", "counter", "Checks that had at least one error since the daemon started.",
		fmt.Sprintf("zvolta_tick_errors_total %d\n", m.TickErrors))
	return out.String()
}
