package snapshot

import (
	"io"
	"log/slog"
	"reflect"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/zfs"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

const ds = "tank/data"

func fakeManager() (*Manager, *zfstest.Fake) {
	fake := &zfstest.Fake{}
	return &Manager{
		ZFS:    &zfs.Client{Cmd: fake},
		Prefix: "zvolta_",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, fake
}

func mustCreate(t *testing.T, m *Manager, at time.Time, tiers ...Tier) {
	t.Helper()
	if err := m.Create(ds, tiers, at); err != nil {
		t.Fatal(err)
	}
}

func mustPrune(t *testing.T, m *Manager, retention map[Tier]int) {
	t.Helper()
	if _, err := m.Prune(ds, retention, false); err != nil {
		t.Fatal(err)
	}
}

func wantNames(t *testing.T, fake *zfstest.Fake, want ...string) {
	t.Helper()
	for i := range want {
		want[i] = ds + "@" + want[i]
	}
	if got := fake.Names(); !reflect.DeepEqual(got, want) {
		t.Errorf("snapshots = %v, want %v", got, want)
	}
}

func TestCreateRejectsNoTiers(t *testing.T) {
	m, _ := fakeManager()
	if err := m.Create(ds, nil, time.Now()); err == nil {
		t.Error("expected an error when no tiers are given")
	}
}

func TestPruneKeepsSnapshotWhileAnyTierNeedsIt(t *testing.T) {
	m, fake := fakeManager()
	midnight := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	retention := map[Tier]int{TierHourly: 2, TierDaily: 1}

	mustCreate(t, m, midnight, TierHourly, TierDaily)
	mustCreate(t, m, midnight.Add(1*time.Hour), TierHourly)
	mustCreate(t, m, midnight.Add(2*time.Hour), TierHourly)
	mustPrune(t, m, retention)
	// Midnight is past hourly retention, but it is the newest daily.
	wantNames(t, fake,
		"zvolta_2026-06-01T00-00-00Z", "zvolta_2026-06-01T01-00-00Z", "zvolta_2026-06-01T02-00-00Z")

	mustCreate(t, m, midnight.Add(24*time.Hour), TierHourly, TierDaily)
	mustPrune(t, m, retention)
	// The next daily replaces it, so now no tier needs it.
	wantNames(t, fake, "zvolta_2026-06-01T02-00-00Z", "zvolta_2026-06-02T00-00-00Z")
}

func TestPruneKeepsTierWithoutRetention(t *testing.T) {
	m, fake := fakeManager()
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	mustCreate(t, m, base, TierHourly, TierWeekly)
	mustCreate(t, m, base.Add(time.Hour), TierHourly)

	mustPrune(t, m, map[Tier]int{TierHourly: 1})
	wantNames(t, fake, "zvolta_2026-06-01T00-00-00Z", "zvolta_2026-06-01T01-00-00Z")
}

func TestPruneLeavesOtherSnapshotsAlone(t *testing.T) {
	m, fake := fakeManager()
	others := []string{
		"autosnap_2026-06-01_00:00:00_hourly", // sanoid
		"before-upgrade",                      // taken by hand
		"zvolta_before-upgrade",               // Zvolta prefix, not a Zvolta name
		"zvolta_2026-05-01T00-00-00Z",         // Zvolta name, no tier property
	}
	for _, name := range others {
		if err := m.ZFS.CreateSnapshot(ds, name); err != nil {
			t.Fatal(err)
		}
	}
	// A tier list with one unknown entry must not be pruned on the known one.
	if err := m.ZFS.CreateSnapshotWithProps(ds, "zvolta_2026-05-02T00-00-00Z",
		map[string]string{TierProperty: "hourly,biweekly"}); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	mustCreate(t, m, base, TierHourly)
	mustCreate(t, m, base.Add(time.Hour), TierHourly)

	mustPrune(t, m, map[Tier]int{TierHourly: 1})
	wantNames(t, fake, append(others, "zvolta_2026-05-02T00-00-00Z", "zvolta_2026-06-01T01-00-00Z")...)
}

func TestPruneLegacyNamesUnderTheirTier(t *testing.T) {
	m, fake := fakeManager()
	for _, name := range []string{
		"zvolta_daily_2026-05-30T00-00-00Z",
		"zvolta_daily_2026-05-31T00-00-00Z",
		"zvolta_hourly_2026-05-31T00-00-00Z",
	} {
		if err := m.ZFS.CreateSnapshot(ds, name); err != nil {
			t.Fatal(err)
		}
	}
	mustCreate(t, m, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), TierHourly, TierDaily)

	// Old and new names count towards the same daily limit.
	mustPrune(t, m, map[Tier]int{TierHourly: 5, TierDaily: 2})
	wantNames(t, fake, "zvolta_daily_2026-05-31T00-00-00Z",
		"zvolta_hourly_2026-05-31T00-00-00Z", "zvolta_2026-06-01T00-00-00Z")
}

func TestPruneDryRunDestroysNothing(t *testing.T) {
	m, fake := fakeManager()
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	mustCreate(t, m, base, TierHourly)
	mustCreate(t, m, base.Add(time.Hour), TierHourly)

	removed, err := m.Prune(ds, map[Tier]int{TierHourly: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 1 || len(fake.Snapshots) != 2 {
		t.Errorf("reported %v, %d snapshots left; want 1 reported, 2 left", removed, len(fake.Snapshots))
	}
}
