package policy

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ndemarco/zvolta/internal/snapshot"
	"github.com/ndemarco/zvolta/internal/zfs"
)

const propertyPrefix = "org.zvolta:"

// minFrequentPeriodMinutes is the smallest allowed frequent snapshot interval.
const minFrequentPeriodMinutes = 5

// Property names (without the org.zvolta: prefix for internal use).
const (
	PropAutoSnap       = "autosnap"
	PropAutoPrune      = "autoprune"
	PropSambaExpose    = "samba-expose"
	PropTemplate       = "template"
	PropScheduleOffset = "schedule-offset"
	PropFrequent       = "snapshot-frequent"
	PropFrequentPeriod = "snapshot-frequent-period"
	PropHourly         = "snapshot-hourly"
	PropDaily          = "snapshot-daily"
	PropWeekly         = "snapshot-weekly"
	PropMonthly        = "snapshot-monthly"
	PropYearly         = "snapshot-yearly"
)

// IsTemplateKey reports whether key may appear in a policy template.
func IsTemplateKey(key string) bool {
	return key != PropTemplate && slices.Contains(shortProperties, key)
}

var shortProperties = []string{
	PropAutoSnap, PropAutoPrune, PropSambaExpose,
	PropTemplate, PropScheduleOffset,
	PropFrequent, PropFrequentPeriod,
	PropHourly, PropDaily, PropWeekly, PropMonthly, PropYearly,
}

// AllProperties returns all org.zvolta: property names (fully qualified).
func AllProperties() []string {
	full := make([]string, len(shortProperties))
	for i, s := range shortProperties {
		full[i] = propertyPrefix + s
	}
	return full
}

// Policy holds the resolved snapshot policy for a single dataset.
type Policy struct {
	Dataset        string
	AutoSnap       bool
	AutoPrune      bool
	ScheduleOffset time.Duration // per-dataset offset; zero means use global offset
	FrequentCount  int
	FrequentPeriod int // minutes
	HourlyCount    int
	DailyCount     int
	WeeklyCount    int
	MonthlyCount   int
	YearlyCount    int
}

// RetentionFor returns the retention count for a given tier.
func (p *Policy) RetentionFor(tier snapshot.Tier) int {
	switch tier {
	case snapshot.TierFrequent:
		return p.FrequentCount
	case snapshot.TierHourly:
		return p.HourlyCount
	case snapshot.TierDaily:
		return p.DailyCount
	case snapshot.TierWeekly:
		return p.WeeklyCount
	case snapshot.TierMonthly:
		return p.MonthlyCount
	case snapshot.TierYearly:
		return p.YearlyCount
	default:
		return 0
	}
}

// IsEnabled returns true if a tier has a non-zero retention count (and for
// frequent, a valid period).
func (p *Policy) IsEnabled(tier snapshot.Tier) bool {
	if !p.AutoSnap {
		return false
	}
	count := p.RetentionFor(tier)
	if count <= 0 {
		return false
	}
	if tier == snapshot.TierFrequent {
		return p.FrequentPeriod >= minFrequentPeriodMinutes
	}
	return true
}

// Engine resolves policies for datasets by reading ZFS custom properties.
type Engine struct {
	ZFS       *zfs.Client
	Templates map[string]map[string]string // from server config; keyed by template name
	Logger    *slog.Logger                 // for invalid property values; defaults to slog.Default()

	// warned holds the last bad value reported per dataset and property, so a
	// daemon that resolves policies every minute reports each one once.
	warned map[string]string
}

// settings reads the effective property values of one dataset. An invalid value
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

func (s settings) count(prop string) int {
	v := s.get(prop)
	n, err := strconv.Atoi(v)
	if v != "" && (err != nil || n < 0) {
		s.check(prop, "must be a whole number, 0 or more; tier disabled")
		return 0
	}
	s.check(prop, "")
	return n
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

// frequent returns the frequent tier's count and period in minutes. The tier is
// disabled when its period is unusable.
func (s settings) frequent() (count, period int) {
	count = s.count(PropFrequent)
	if count == 0 {
		return 0, 0
	}
	period, err := strconv.Atoi(s.get(PropFrequentPeriod))
	if err != nil || period < minFrequentPeriodMinutes {
		s.check(PropFrequentPeriod, fmt.Sprintf(
			"must be a whole number of minutes, %d or more; frequent tier disabled", minFrequentPeriodMinutes))
		return 0, 0
	}
	s.check(PropFrequentPeriod, "")
	return count, period
}

// Resolve reads ZFS properties for a dataset and returns its effective policy.
// ZFS handles property inheritance natively — child datasets inherit parent
// properties unless overridden. We just read the effective value.
//
// If org.zvolta:template is set, the named template (from Engine.Templates)
// provides baseline values. Dataset-level ZFS properties override the template.
func (e *Engine) Resolve(dataset string) (Policy, error) {
	props, err := e.ZFS.GetProperties(dataset, AllProperties())
	if err != nil {
		return Policy{}, fmt.Errorf("reading properties for %s: %w", dataset, err)
	}

	// Build effective props: template baseline overridden by dataset ZFS properties.
	effective := make(map[string]string, len(props))
	templateName := strings.TrimSpace(props[propertyPrefix+PropTemplate])
	if templateName != "" && templateName != "-" {
		tmpl, ok := e.Templates[templateName]
		if !ok {
			return Policy{}, fmt.Errorf("dataset %s references unknown template %q", dataset, templateName)
		}
		for shortKey, val := range tmpl {
			effective[propertyPrefix+shortKey] = val
		}
	}
	for k, v := range props {
		if v != "-" && v != "" {
			effective[k] = v
		}
	}

	p := Policy{Dataset: dataset}
	s := settings{engine: e, dataset: dataset, values: effective}
	p.AutoSnap = s.bool(PropAutoSnap)
	p.AutoPrune = s.bool(PropAutoPrune)
	p.FrequentCount, p.FrequentPeriod = s.frequent()
	p.HourlyCount = s.count(PropHourly)
	p.DailyCount = s.count(PropDaily)
	p.WeeklyCount = s.count(PropWeekly)
	p.MonthlyCount = s.count(PropMonthly)
	p.YearlyCount = s.count(PropYearly)
	p.ScheduleOffset = s.offset()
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

// String returns a human-readable summary of the policy.
func (p *Policy) String() string {
	if !p.AutoSnap {
		return fmt.Sprintf("%s: autosnap=off", p.Dataset)
	}
	parts := []string{fmt.Sprintf("%s: autosnap=on autoprune=%v", p.Dataset, p.AutoPrune)}
	if p.FrequentCount > 0 {
		parts = append(parts, fmt.Sprintf("frequent=%d@%dmin", p.FrequentCount, p.FrequentPeriod))
	}
	for _, tier := range []struct {
		name  string
		count int
	}{
		{"hourly", p.HourlyCount},
		{"daily", p.DailyCount},
		{"weekly", p.WeeklyCount},
		{"monthly", p.MonthlyCount},
		{"yearly", p.YearlyCount},
	} {
		if tier.count > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", tier.name, tier.count))
		}
	}
	return strings.Join(parts, " ")
}
