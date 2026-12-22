package metrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/snapshot"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	m := &Metrics{
		Datasets: map[string]map[snapshot.Tier]TierStats{
			"tank/data": {
				snapshot.TierHourly: {Count: 24, Last: time.Unix(1780315200, 0)},
				snapshot.TierDaily:  {},
			},
		},
		LastTick:   time.Unix(1780315260, 0),
		TickErrors: 2,
	}
	if err := m.Write(dir); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "zvolta.prom"))
	if err != nil {
		t.Fatal(err)
	}
	// A tier with no snapshots has a count of 0 and no timestamp.
	want := `# HELP zvolta_last_snapshot_timestamp_seconds Unix time of the newest snapshot of a tier.
# TYPE zvolta_last_snapshot_timestamp_seconds gauge
zvolta_last_snapshot_timestamp_seconds{dataset="tank/data",tier="hourly"} 1780315200
# HELP zvolta_snapshot_count Snapshots a tier has.
# TYPE zvolta_snapshot_count gauge
zvolta_snapshot_count{dataset="tank/data",tier="daily"} 0
zvolta_snapshot_count{dataset="tank/data",tier="hourly"} 24
# HELP zvolta_last_tick_timestamp_seconds Unix time the daemon last finished checking its datasets.
# TYPE zvolta_last_tick_timestamp_seconds gauge
zvolta_last_tick_timestamp_seconds 1780315260
# HELP zvolta_tick_errors_total Checks that had at least one error since the daemon started.
# TYPE zvolta_tick_errors_total counter
zvolta_tick_errors_total 2
`
	if string(got) != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// A reader that opens the file at any moment must see a complete version.
func TestWriteIsAtomic(t *testing.T) {
	dir := t.TempDir()
	m := &Metrics{Datasets: map[string]map[snapshot.Tier]TierStats{}}
	for _, name := range strings.Split(strings.Repeat("tank/a-long-dataset-name,", 200), ",") {
		m.Datasets[name+string(rune('a'+len(m.Datasets)%26))] = map[snapshot.Tier]TierStats{snapshot.TierHourly: {Count: 1}}
	}
	if err := m.Write(dir); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		for {
			select {
			case <-stop:
				done <- nil
				return
			default:
				if err := m.Write(dir); err != nil {
					done <- err
					return
				}
			}
		}
	}()
	for i := 0; i < 2000; i++ {
		got, err := os.ReadFile(filepath.Join(dir, FileName))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(string(got), "zvolta_tick_errors_total 0\n") {
			t.Fatalf("read a partial file of %d bytes", len(got))
		}
	}
	close(stop)
	if err := <-done; err != nil {
		t.Fatal(err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Errorf("files left behind: %v", entries)
	}
}
