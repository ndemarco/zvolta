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
// Tier is no longer encoded in the name (D18) — it lives on each snapshot as
// the org.zvolta:tier user property. Samba's vfs_shadow_copy2 only supports a
// single shadow:format strftime pattern, which can't match multiple tier
// strings embedded in the name.
func FormatName(prefix string, t time.Time) string {
	return fmt.Sprintf("%s%s", prefix, t.UTC().Format(TimestampFormat))
}

// ParsedName holds the components extracted from a snapshot name.
// Tier is empty for new-format names; the caller resolves it from the
// org.zvolta:tier user property in that case.
type ParsedName struct {
	Prefix    string
	Tier      Tier // empty for new-format names; non-empty for legacy zvolta_<tier>_<ts> names
	Timestamp time.Time
}

// ParseName extracts components from a snapshot name. Accepts both formats:
//   - New: prefix + timestamp           (e.g. "zvolta_2026-03-05T14-00-00Z")
//   - Legacy: prefix + tier + "_" + ts  (e.g. "zvolta_hourly_2026-03-05T14-00-00Z")
//
// Returns an error if the name doesn't have the given prefix or if neither
// format produces a valid timestamp.
func ParseName(name, prefix string) (ParsedName, error) {
	if !strings.HasPrefix(name, prefix) {
		return ParsedName{}, fmt.Errorf("name %q does not start with prefix %q", name, prefix)
	}
	rest := name[len(prefix):]

	// Try new format first: rest is the bare timestamp.
	if t, err := time.Parse(TimestampFormat, rest); err == nil {
		return ParsedName{Prefix: prefix, Timestamp: t}, nil
	}

	// Fall back to legacy format: <tier>_<timestamp>.
	idx := strings.Index(rest, "_")
	if idx < 0 {
		return ParsedName{}, fmt.Errorf("name %q: not a valid timestamp and no tier separator", name)
	}
	tier, err := ParseTier(rest[:idx])
	if err != nil {
		return ParsedName{}, fmt.Errorf("name %q: %w", name, err)
	}
	t, err := time.Parse(TimestampFormat, rest[idx+1:])
	if err != nil {
		return ParsedName{}, fmt.Errorf("name %q: cannot parse timestamp %q: %w", name, rest[idx+1:], err)
	}
	return ParsedName{Prefix: prefix, Tier: tier, Timestamp: t}, nil
}
