//go:build integration

package daemon

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/snapshot"
)

// entry is what a restore must bring back for one file or directory.
type entry struct {
	mode     fs.FileMode
	uid, gid uint32
	content  string
}

// readTree describes everything below root, keyed by relative path.
func readTree(t *testing.T, root string) map[string]entry {
	t.Helper()
	tree := make(map[string]entry)
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		stat := info.Sys().(*syscall.Stat_t)
		e := entry{mode: info.Mode(), uid: stat.Uid, gid: stat.Gid}
		if info.Mode().IsRegular() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			e.content = string(data)
		}
		rel, err := filepath.Rel(root, path)
		tree[rel] = e
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

func run(t *testing.T, name string, args ...string) string {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v: %s", name, strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func must(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// Restores the way an operator would: copy one file out of .zfs/snapshot, then
// roll the whole dataset back.
func TestIntegrationRestore(t *testing.T) {
	d := setupDaemon(t)
	cleanAll(t, d)
	defer cleanAll(t, d)

	const dataset = testPool + "/restore"
	run(t, "zfs", "create", dataset)
	t.Cleanup(func() { run(t, "zfs", "destroy", "-r", dataset) })
	root := run(t, "zfs", "get", "-H", "-o", "value", "mountpoint", dataset)
	path := func(name string) string { return filepath.Join(root, name) }

	write := func(name string, content []byte, mode fs.FileMode, uid, gid int) {
		t.Helper()
		// Mode last: chown clears the setuid and setgid bits.
		must(t, os.WriteFile(path(name), content, 0600),
			os.Chown(path(name), uid, gid), os.Chmod(path(name), mode))
	}
	must(t, os.Mkdir(path("project"), 0700),
		os.Chown(path("project"), 1001, 2001), os.Chmod(path("project"), 0750|fs.ModeSetgid))
	write("attachment.bin", bytes.Repeat([]byte("original\x00\xff"), 30000), 0640, 1001, 2001)
	write("notes.txt", []byte("keep me\n"), 0604, 1002, 2002)
	write("project/run.sh", []byte("#!/bin/sh\n"), 0750, 1003, 2003)
	before := readTree(t, root)

	setProperty(t, d.ZFS, dataset, "org.zvolta:autosnap", "on")
	setProperty(t, d.ZFS, dataset, "org.zvolta:snapshot-hourly", "24")
	now := time.Date(2026, 6, 15, 14, 0, 0, 0, time.UTC)
	must(t, d.tick(now))
	snap := snapshot.FormatName(d.Config.SnapshotPrefix, now)

	write("attachment.bin", []byte("overwritten"), 0600, 0, 0)
	must(t, os.Remove(path("notes.txt")), os.RemoveAll(path("project")))
	write("unwanted.txt", []byte("added after the snapshot"), 0644, 0, 0)
	damaged := readTree(t, root)

	run(t, "cp", "-a", filepath.Join(root, ".zfs", "snapshot", snap, "attachment.bin"), path("attachment.bin"))
	want := maps.Clone(damaged)
	want["attachment.bin"] = before["attachment.bin"]
	compareTrees(t, "after copying one file", readTree(t, root), want)

	run(t, "zfs", "rollback", dataset+"@"+snap)
	compareTrees(t, "after zfs rollback", readTree(t, root), before)
}

func compareTrees(t *testing.T, step string, got, want map[string]entry) {
	t.Helper()
	for name, w := range want {
		g, ok := got[name]
		switch {
		case !ok:
			t.Errorf("%s: %s is missing", step, name)
		case g.mode != w.mode || g.uid != w.uid || g.gid != w.gid:
			t.Errorf("%s: %s is %v %d:%d, want %v %d:%d", step, name, g.mode, g.uid, g.gid, w.mode, w.uid, w.gid)
		case g.content != w.content:
			t.Errorf("%s: %s has the wrong contents (%d bytes, want %d)", step, name, len(g.content), len(w.content))
		}
	}
	for name := range got {
		if _, ok := want[name]; !ok {
			t.Errorf("%s: unexpected %s", step, name)
		}
	}
}
