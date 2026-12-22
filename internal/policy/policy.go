package policy

import (
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/ndemarco/zvolta/internal/snapshot"
	"github.com/ndemarco/zvolta/internal/zfs"
)

const propertyPrefix = "org.zvolta:"

// minFrequentPeriodMinutes is the smallest allowed frequent snapshot interval.
const minFrequentPeriodMinutes = 5

// Property names, without the org.zvolta: prefix. Each tier also has a retention
// count property, named by retentionProp.
const (
	PropAutoSnap       = "autosnap"
	PropAutoPrune      = "autoprune"
	PropScheduleOffset = "schedule-offset"
	PropFrequentPeriod = "snapshot-frequent-period"
)

// retentionProp names the property that says how many snapshots a tier keeps,
// for example "snapshot-hourly".
func retentionProp(tier snapshot.Tier) string {
	return "snapshot-" + string(tier)
}

// AllProperties returns all org.zvolta: property names (fully qualified).
func AllProperties() []string {
	props := []string{PropAutoSnap, PropAutoPrune, PropScheduleOffset, PropFrequentPeriod}
	for _, tier := range snapshot.AllTiers() {
		props = append(props, retentionProp(tier))
	}
	for i := range props {
		props[i] = propertyPrefix + props[i]
	}
	return props
}

// Policy holds the resolved snapshot policy for a single dataset.
type Policy struct {
	Dataset        string
	AutoSnap       bool
	AutoPrune      bool
	ScheduleOffset time.Duration // per-dataset offset; zero means use global offset
	FrequentPeriod int           // minutes between frequent snapshots

	// Retention is how many snapshots each tier keeps. 0 keeps none. A tier
	// whose property is unset or invalid is absent: it takes no snapshots, and
	// any it already has are left alone.
	Retention map[snapshot.Tier]int
}

// TakesSnapshots reports whether the policy calls for new snapshots of a tier.
func (p *Policy) TakesSnapshots(tier snapshot.Tier) bool {
	return p.AutoSnap && p.Retention[tier] > 0
}

// Engine resolves policies for datasets by reading ZFS custom properties.
type Engine struct {
	ZFS    *zfs.Client
	Logger *slog.Logger // for invalid property values; defaults to slog.Default()

	// warned holds the last bad value reported per dataset and property, so a
	// daemon that resolves policies every minute reports each one once.
	warned map[string]string
}

// settings reads the property values of one dataset. An invalid value
// is reported and treated as unset, so it affects only its own setting.
type settings struct {
	engine  *Engine
	dataset string
	values  map[string]string // full property name -> value
}

func (s settings) get(prop string) string {
	v := strings.TrimSpace(s.values[propertyPrefix+prop])
	if v == "-" {
		return ""
	}
	return v
}

// check reports a bad value unless problem is empty.
func (s settings) check(prop, problem string) {
	e := s.engine
	key := s.dataset + " " + prop
	value := s.get(prop)
	if problem == "" {
		delete(e.warned, key)
		return
	}
	if last, seen := e.warned[key]; seen && last == value {
		return
	}
	if e.warned == nil {
		e.warned = make(map[string]string)
	}
	e.warned[key] = value
	logger := e.Logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Warn("ignoring invalid property value", "dataset", s.dataset,
		"property", propertyPrefix+prop, "value", value, "problem", problem)
}

func (s settings) bool(prop string) bool {
	switch strings.ToLower(s.get(prop)) {
	case "on", "yes", "true":
		s.check(prop, "")
		return true
	case "", "off", "no", "false":
		s.check(prop, "")
	default:
		s.check(prop, "must be on or off; treated as off")
	}
	return false
}

// count reads a retention count. ok is false when it is unset or invalid.
func (s settings) count(prop string) (n int, ok bool) {
	v := s.get(prop)
	n, err := strconv.Atoi(v)
	if v != "" && (err != nil || n < 0) {
		s.check(prop, "must be a whole number, 0 or more; treated as unset")
		return 0, false
	}
	s.check(prop, "")
	return n, v != ""
}

func (s settings) offset() time.Duration {
	v := s.get(PropScheduleOffset)
	d, err := time.ParseDuration(v)
	if v != "" && err != nil {
		s.check(PropScheduleOffset, "must be a duration such as 5m; using the global offset")
		return 0
	}
	s.check(PropScheduleOffset, "")
	return d
}

// frequentPeriod reads the minutes between frequent snapshots.
func (s settings) frequentPeriod() (minutes int, ok bool) {
	minutes, err := strconv.Atoi(s.get(PropFrequentPeriod))
	if err != nil || minutes < minFrequentPeriodMinutes {
		s.check(PropFrequentPeriod, fmt.Sprintf(
			"must be a whole number of minutes, %d or more; no frequent snapshots will be taken", minFrequentPeriodMinutes))
		return 0, false
	}
	s.check(PropFrequentPeriod, "")
	return minutes, true
}

// Resolve reads ZFS properties for a dataset and returns its effective policy.
// ZFS handles property inheritance natively — child datasets inherit parent
// properties unless overridden. We just read the effective value.
func (e *Engine) Resolve(dataset string) (Policy, error) {
	props, err := e.ZFS.GetProperties(dataset, AllProperties())
	if err != nil {
		return Policy{}, fmt.Errorf("reading properties for %s: %w", dataset, err)
	}

	s := settings{engine: e, dataset: dataset, values: props}
	p := Policy{
		Dataset:        dataset,
		AutoSnap:       s.bool(PropAutoSnap),
		AutoPrune:      s.bool(PropAutoPrune),
		ScheduleOffset: s.offset(),
		Retention:      make(map[snapshot.Tier]int),
	}
	for _, tier := range snapshot.AllTiers() {
		n, ok := s.count(retentionProp(tier))
		if ok && n > 0 && tier == snapshot.TierFrequent {
			p.FrequentPeriod, ok = s.frequentPeriod()
		}
		if ok {
			p.Retention[tier] = n
		}
	}
	return p, nil
}

// ResolveAll reads policies for a root dataset and all its children that have
// autosnap enabled. A dataset that cannot be resolved is left out and reported
// in the error; the policies of the others are still returned.
func (e *Engine) ResolveAll(rootDataset string) ([]Policy, error) {
	// Check which datasets under this root have autosnap set
	autosnaps, err := e.ZFS.GetPropertiesRecursive(rootDataset, propertyPrefix+PropAutoSnap)
	if err != nil {
		return nil, fmt.Errorf("scanning %s: %w", rootDataset, err)
	}

	var policies []Policy
	var errs []error
	for ds, val := range autosnaps {
		s := settings{engine: e, dataset: ds, values: map[string]string{propertyPrefix + PropAutoSnap: val}}
		if !s.bool(PropAutoSnap) {
			continue
		}
		p, err := e.Resolve(ds)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		policies = append(policies, p)
	}

	return policies, errors.Join(errs...)
}
