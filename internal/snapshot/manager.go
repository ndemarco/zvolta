package snapshot

import (
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"time"

	"github.com/ndemarco/zvolta/internal/zfs"
)

// TierProperty is the ZFS user property that records which tiers a snapshot
// serves, as a comma-separated list (D18).
const TierProperty = "org.zvolta:tier"

// Manager handles snapshot creation, listing, and pruning.
type Manager struct {
	ZFS    *zfs.Client
	Prefix string
	Logger *slog.Logger
}

// Create takes one snapshot of the given dataset that serves every listed tier.
// The tiers are recorded in the org.zvolta:tier user property in the same
// atomic ZFS transaction as snapshot creation.
func (m *Manager) Create(dataset string, tiers []Tier, t time.Time) error {
	if len(tiers) == 0 {
		return errors.New("creating snapshot: no tiers given")
	}
	name := FormatName(m.Prefix, t)
	value := FormatTiers(tiers)
	m.Logger.Info("creating snapshot", "dataset", dataset, "name", name, "tiers", value)
	if err := m.ZFS.CreateSnapshot(dataset, name, map[string]string{TierProperty: value}); err != nil {
		return fmt.Errorf("creating snapshot %s@%s: %w", dataset, name, err)
	}
	return nil
}

// ListManaged returns all Zvolta-managed snapshots for a dataset, grouped by
// tier and sorted oldest first. A snapshot that serves several tiers appears
// under each of them.
func (m *Manager) ListManaged(dataset string) (map[Tier][]ManagedSnapshot, error) {
	snaps, err := m.listManaged(dataset)
	if err != nil {
		return nil, err
	}
	return groupByTier(snaps), nil
}

// listManaged returns each Zvolta-managed snapshot once, sorted oldest first.
func (m *Manager) listManaged(dataset string) ([]ManagedSnapshot, error) {
	snaps, err := m.ZFS.ListSnapshots(dataset)
	if err != nil {
		return nil, fmt.Errorf("listing snapshots for %s: %w", dataset, err)
	}

	tierProps, err := m.ZFS.GetSnapshotProperty(dataset, TierProperty)
	if err != nil {
		return nil, fmt.Errorf("reading %s for %s: %w", TierProperty, dataset, err)
	}

	var managed []ManagedSnapshot
	for _, s := range snaps {
		timestamp, err := ParseName(s.SnapName, m.Prefix)
		if err != nil {
			// Not a Zvolta snapshot — skip
			continue
		}
		val := tierProps[s.Name]
		if val == "" || val == "-" {
			m.Logger.Debug("skipping zvolta snapshot with no tier", "snapshot", s.Name)
			continue
		}
		// One unreadable tier skips the whole snapshot: pruning on a partial
		// list could destroy it while a tier still needs it.
		tiers, err := ParseTiers(val)
		if err != nil {
			m.Logger.Warn("skipping zvolta snapshot with invalid tier property",
				"snapshot", s.Name, "value", val, "error", err)
			continue
		}
		managed = append(managed, ManagedSnapshot{Snapshot: s, Timestamp: timestamp, Tiers: tiers})
	}

	sort.SliceStable(managed, func(i, j int) bool {
		return managed[i].Timestamp.Before(managed[j].Timestamp)
	})
	return managed, nil
}

func groupByTier(snaps []ManagedSnapshot) map[Tier][]ManagedSnapshot {
	grouped := make(map[Tier][]ManagedSnapshot)
	for _, s := range snaps {
		for _, tier := range s.Tiers {
			grouped[tier] = append(grouped[tier], s)
		}
	}
	return grouped
}

// LastSnapshotTimes returns the most recent snapshot time per tier for a dataset.
func (m *Manager) LastSnapshotTimes(dataset string) (map[Tier]time.Time, error) {
	grouped, err := m.ListManaged(dataset)
	if err != nil {
		return nil, err
	}
	result := make(map[Tier]time.Time)
	for tier, snaps := range grouped {
		result[tier] = snaps[len(snaps)-1].Timestamp
	}
	return result, nil
}

// Needed returns the snapshots a tier needs, given all that serve it, oldest
// first: its newest retention[tier], or all of them if the tier is absent from
// retention. The rest may still exist because another tier needs them.
func Needed(tier Tier, snaps []ManagedSnapshot, retention map[Tier]int) []ManagedSnapshot {
	if keep, ok := retention[tier]; ok && len(snaps) > keep {
		return snaps[len(snaps)-keep:]
	}
	return snaps
}

// Prune destroys the snapshots that no tier needs any more and returns their
// names. Each tier needs its newest retention[tier] snapshots, so a count of 0
// needs none. A tier that is absent from retention keeps everything, so a
// missing or mistyped policy value never causes deletion. If dryRun is true,
// logs but does not destroy.
func (m *Manager) Prune(dataset string, retention map[Tier]int, dryRun bool) ([]string, error) {
	snaps, err := m.listManaged(dataset)
	if err != nil {
		return nil, err
	}

	needed := make(map[string]bool)
	for tier, tierSnaps := range groupByTier(snaps) {
		for _, s := range Needed(tier, tierSnaps, retention) {
			needed[s.Snapshot.Name] = true
		}
	}

	var removed []string
	for _, s := range snaps {
		if needed[s.Snapshot.Name] {
			continue
		}
		if dryRun {
			m.Logger.Info("would prune", "snapshot", s.Snapshot.Name, "tiers", FormatTiers(s.Tiers))
		} else {
			m.Logger.Info("pruning", "snapshot", s.Snapshot.Name, "tiers", FormatTiers(s.Tiers))
			if err := m.ZFS.DestroySnapshot(s.Snapshot.Dataset, s.Snapshot.SnapName); err != nil {
				return removed, fmt.Errorf("destroying %s: %w", s.Snapshot.Name, err)
			}
		}
		removed = append(removed, s.Snapshot.Name)
	}
	return removed, nil
}

// ManagedSnapshot is a ZFS snapshot taken by Zvolta.
type ManagedSnapshot struct {
	Snapshot  zfs.Snapshot
	Timestamp time.Time // from the name
	Tiers     []Tier    // tiers it serves
}
