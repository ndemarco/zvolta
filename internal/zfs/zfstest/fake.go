// Package zfstest provides an in-memory stand-in for the zfs command, so
// snapshot and daemon behaviour can be tested without a ZFS pool.
package zfstest

import (
	"fmt"
	"strings"
)

// Fake implements zfs.Commander for the subcommands Zvolta uses.
type Fake struct {
	Datasets  map[string]map[string]string // dataset name -> user properties
	Snapshots []Snapshot                   // in creation order
}

// Snapshot is one snapshot held by a Fake.
type Snapshot struct {
	Name  string // dataset@snapshot
	Props map[string]string
}

// Names returns the full names of all snapshots, in creation order.
func (f *Fake) Names() []string {
	names := make([]string, 0, len(f.Snapshots))
	for _, s := range f.Snapshots {
		names = append(names, s.Name)
	}
	return names
}

// Run executes one zfs command. An unsupported command is an error, so a test
// cannot pass on output the fake never produced.
func (f *Fake) Run(args ...string) (string, error) {
	target := args[len(args)-1]
	joined := strings.Join(args[:len(args)-1], " ")
	switch {
	case args[0] == "snapshot":
		return "", f.snapshot(args[1:len(args)-1], target)
	case args[0] == "destroy":
		return "", f.destroy(target)
	case strings.HasPrefix(joined, "list ") && strings.Contains(joined, "-o name,creation -t snapshot"):
		return f.each(target, func(s Snapshot) string {
			return s.Name + "\tThu Jan  1 00:00 2026\n"
		}), nil
	case strings.HasPrefix(joined, "get -H -t snapshot -r -d 1 -o name,value "):
		prop := args[len(args)-2]
		return f.each(target, func(s Snapshot) string {
			return s.Name + "\t" + orDash(s.Props[prop]) + "\n"
		}), nil
	case strings.HasPrefix(joined, "get -H -r -t filesystem,volume -o name,value "):
		prop := args[len(args)-2]
		var out strings.Builder
		for name, props := range f.Datasets {
			if name == target || strings.HasPrefix(name, target+"/") {
				fmt.Fprintf(&out, "%s\t%s\n", name, orDash(props[prop]))
			}
		}
		return out.String(), nil
	case strings.HasPrefix(joined, "get -H -o property,value "):
		var out strings.Builder
		for _, prop := range strings.Split(args[len(args)-2], ",") {
			fmt.Fprintf(&out, "%s\t%s\n", prop, orDash(f.Datasets[target][prop]))
		}
		return out.String(), nil
	}
	return "", fmt.Errorf("zfstest: unsupported command: zfs %s", strings.Join(args, " "))
}

func (f *Fake) snapshot(opts []string, name string) error {
	for _, s := range f.Snapshots {
		if s.Name == name {
			return fmt.Errorf("cannot create snapshot '%s': dataset already exists", name)
		}
	}
	props := make(map[string]string)
	for i := 0; i+1 < len(opts); i += 2 {
		key, val, ok := strings.Cut(opts[i+1], "=")
		if opts[i] != "-o" || !ok {
			return fmt.Errorf("zfstest: bad snapshot options: %v", opts)
		}
		props[key] = val
	}
	f.Snapshots = append(f.Snapshots, Snapshot{Name: name, Props: props})
	return nil
}

func (f *Fake) destroy(name string) error {
	for i, s := range f.Snapshots {
		if s.Name == name {
			f.Snapshots = append(f.Snapshots[:i], f.Snapshots[i+1:]...)
			return nil
		}
	}
	return fmt.Errorf("could not find any snapshots to destroy: %s", name)
}

// each renders every snapshot directly under dataset.
func (f *Fake) each(dataset string, line func(Snapshot) string) string {
	var out strings.Builder
	for _, s := range f.Snapshots {
		if strings.HasPrefix(s.Name, dataset+"@") {
			out.WriteString(line(s))
		}
	}
	return out.String()
}

func orDash(v string) string {
	if v == "" {
		return "-"
	}
	return v
}
