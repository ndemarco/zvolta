package policy

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"

	"github.com/ndemarco/zvolta/internal/zfs"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

func fakeEngine(props map[string]string) (*Engine, *bytes.Buffer) {
	var logs bytes.Buffer
	fake := &zfstest.Fake{Datasets: map[string]map[string]string{"tank/data": props}}
	return &Engine{
		ZFS:    &zfs.Client{Cmd: fake},
		Logger: slog.New(slog.NewTextHandler(&logs, nil)),
	}, &logs
}

func TestInvalidValueDisablesOnlyThatSetting(t *testing.T) {
	for _, tt := range []struct {
		prop, value string
		check       func(Policy) bool
	}{
		{"snapshot-daily", "thirty", func(p Policy) bool { return p.DailyCount == 0 }},
		{"snapshot-daily", "-5", func(p Policy) bool { return p.DailyCount == 0 }},
		{"schedule-offset", "5 minutes", func(p Policy) bool { return p.ScheduleOffset == 0 }},
		{"snapshot-frequent-period", "3", func(p Policy) bool { return p.FrequentCount == 0 }},
		{"snapshot-frequent-period", "five", func(p Policy) bool { return p.FrequentCount == 0 }},
		{"autoprune", "onn", func(p Policy) bool { return !p.AutoPrune }},
	} {
		t.Run(tt.prop+"="+tt.value, func(t *testing.T) {
			props := map[string]string{
				"org.zvolta:autosnap":                 "on",
				"org.zvolta:snapshot-hourly":          "24",
				"org.zvolta:snapshot-frequent":        "12",
				"org.zvolta:snapshot-frequent-period": "5",
			}
			props["org.zvolta:"+tt.prop] = tt.value
			e, logs := fakeEngine(props)

			p, err := e.Resolve("tank/data")
			if err != nil {
				t.Fatal(err)
			}
			if !tt.check(p) {
				t.Errorf("setting not disabled: %+v", p)
			}
			if !p.AutoSnap || p.HourlyCount != 24 {
				t.Errorf("other settings changed: %+v", p)
			}
			for _, want := range []string{"level=WARN", "tank/data", "org.zvolta:" + tt.prop, tt.value} {
				if !strings.Contains(logs.String(), want) {
					t.Errorf("log lacks %q: %s", want, logs.String())
				}
			}
		})
	}
}

func TestInvalidAutosnapWarns(t *testing.T) {
	e, logs := fakeEngine(map[string]string{"org.zvolta:autosnap": "onn"})
	policies, err := e.ResolveAll("tank/data")
	if err != nil || len(policies) != 0 {
		t.Errorf("got %v, %v; want no policies and no error", policies, err)
	}
	if !strings.Contains(logs.String(), "org.zvolta:autosnap") {
		t.Errorf("no warning logged: %q", logs.String())
	}
}

func TestWarnsOncePerBadValue(t *testing.T) {
	props := map[string]string{"org.zvolta:autosnap": "on", "org.zvolta:snapshot-daily": "x"}
	e, logs := fakeEngine(props)
	resolve := func() {
		t.Helper()
		if _, err := e.Resolve("tank/data"); err != nil {
			t.Fatal(err)
		}
	}
	count := func() int { return strings.Count(logs.String(), "level=WARN") }

	resolve()
	resolve()
	if count() != 1 {
		t.Errorf("same bad value: %d warnings, want 1", count())
	}
	props["org.zvolta:snapshot-daily"] = "7"
	resolve()
	props["org.zvolta:snapshot-daily"] = "x"
	resolve()
	if count() != 2 {
		t.Errorf("bad value again after a fix: %d warnings, want 2", count())
	}
}
