package main

import (
	"fmt"
	"strconv"
	"time"

	"github.com/ndemarco/zvolta/internal/policy"
	"github.com/ndemarco/zvolta/internal/snapshot"
)

// statusCell describes one tier of a dataset: how many snapshots it keeps and
// the age of the newest, for example "24, 35m ago". last is zero when the tier
// has no snapshots.
func statusCell(p *policy.Policy, tier snapshot.Tier, last, now time.Time) string {
	cell := "-"
	keep, set := p.Retention[tier]
	if set {
		cell = strconv.Itoa(keep)
		if tier == snapshot.TierFrequent && keep > 0 {
			cell += fmt.Sprintf("@%dm", p.FrequentPeriod)
		}
	}
	switch {
	case !last.IsZero():
		cell += ", " + formatAge(now.Sub(last)) + " ago"
	case keep > 0:
		cell += ", none yet"
	}
	return cell
}

// formatAge rounds an age down to whole minutes, hours or days.
func formatAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "0m"
	case d < 2*time.Hour:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", d/time.Hour)
	default:
		return fmt.Sprintf("%dd", d/(24*time.Hour))
	}
}
