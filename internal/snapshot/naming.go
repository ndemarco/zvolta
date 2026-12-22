package snapshot

import (
	"fmt"
	"strings"
	"time"
)

// Tier represents a snapshot frequency tier.
type Tier string

const (
	TierFrequent Tier = "frequent"
	TierHourly   Tier = "hourly"
	TierDaily    Tier = "daily"
	TierWeekly   Tier = "weekly"
	TierMonthly  Tier = "monthly"
	TierYearly   Tier = "yearly"
)

// AllTiers returns all tiers in order from most to least frequent.
func AllTiers() []Tier {
	return []Tier{TierFrequent, TierHourly, TierDaily, TierWeekly, TierMonthly, TierYearly}
}

// ParseTier converts a string to a Tier, returning an error if invalid.
func ParseTier(s string) (Tier, error) {
	switch Tier(s) {
	case TierFrequent, TierHourly, TierDaily, TierWeekly, TierMonthly, TierYearly:
		return Tier(s), nil
	default:
		return "", fmt.Errorf("invalid tier: %q", s)
	}
}

// FormatTiers renders tiers as the org.zvolta:tier property value.
func FormatTiers(tiers []Tier) string {
	parts := make([]string, len(tiers))
	for i, t := range tiers {
		parts[i] = string(t)
	}
	return strings.Join(parts, ",")
}

// ParseTiers reads an org.zvolta:tier property value. Any invalid entry is an
// error.
func ParseTiers(s string) ([]Tier, error) {
	var tiers []Tier
	for _, part := range strings.Split(s, ",") {
		t, err := ParseTier(part)
		if err != nil {
			return nil, err
		}
		tiers = append(tiers, t)
	}
	return tiers, nil
}

// TimestampFormat is the ISO 8601 format used in snapshot names.
// Colons are replaced with hyphens because ZFS snapshot names cannot contain colons.
const TimestampFormat = "2006-01-02T15-04-05Z"

// FormatName builds a snapshot name from prefix and timestamp.
// Example: zvolta_2026-03-05T14-00-00Z
//
// The name does not say which tiers the snapshot serves; that is in its
// org.zvolta:tier property. Samba finds snapshots by a single timestamp
// pattern, so every name must have the same form (D18).
func FormatName(prefix string, t time.Time) string {
	return prefix + t.UTC().Format(TimestampFormat)
}

// ParseName returns the timestamp in a snapshot name, or an error if the name
// is not exactly prefix + timestamp.
func ParseName(name, prefix string) (time.Time, error) {
	rest, ok := strings.CutPrefix(name, prefix)
	if !ok {
		return time.Time{}, fmt.Errorf("name %q does not start with prefix %q", name, prefix)
	}
	t, err := time.Parse(TimestampFormat, rest)
	if err != nil {
		return time.Time{}, fmt.Errorf("name %q: %w", name, err)
	}
	return t, nil
}
