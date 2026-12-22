package daemon

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ndemarco/zvolta/internal/config"
	"github.com/ndemarco/zvolta/internal/zfs/zfstest"
)

// listenNotify stands in for systemd and returns a function that reads the
// next message sent to it.
func listenNotify(t *testing.T) func() string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	t.Setenv("NOTIFY_SOCKET", path)
	return func() string {
		buf := make([]byte, 64)
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("no message for systemd: %v", err)
		}
		return string(buf[:n])
	}
}

func TestRunLocksNotifiesAndWarnsWithoutDatasets(t *testing.T) {
	next := listenNotify(t)
	runtimeDir := t.TempDir()
	t.Setenv("RUNTIME_DIRECTORY", runtimeDir)

	var logs bytes.Buffer
	d := New(config.Defaults(), "", slog.New(slog.NewTextHandler(&logs, nil)))
	d.ZFS.Cmd = &zfstest.Fake{}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- d.Run(ctx) }()

	if got := next(); got != "READY=1" {
		t.Errorf("first message = %q, want READY=1", got)
	}
	if got := next(); got != "WATCHDOG=1" {
		t.Errorf("second message = %q, want WATCHDOG=1", got)
	}
	if _, err := os.Stat(filepath.Join(runtimeDir, lockFile)); err != nil {
		t.Errorf("lock file is not in RUNTIME_DIRECTORY: %v", err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(logs.String(), "level=WARN msg=\"no datasets configured") {
		t.Errorf("no warning about the empty dataset list in:\n%s", logs.String())
	}
}

// failFor fails every command that lists snapshots of one dataset.
type failFor struct {
	*zfstest.Fake
	dataset string
}

func (f failFor) Run(args ...string) (string, error) {
	if args[0] == "list" && args[len(args)-1] == f.dataset {
		return "", errors.New("I/O error")
	}
	return f.Fake.Run(args...)
}

func TestTickContinuesPastBadDataset(t *testing.T) {
	next := listenNotify(t)
	fake := &zfstest.Fake{Datasets: map[string]map[string]string{
		"tank/bad":  {"org.zvolta:autosnap": "on"},
		"tank/good": {"org.zvolta:autosnap": "on", "org.zvolta:snapshot-hourly": "24"},
	}}
	cfg := config.Defaults()
	cfg.Datasets = []string{"tank"}
	d := New(cfg, "", slog.New(slog.DiscardHandler))
	d.ZFS.Cmd = failFor{fake, "tank/bad"}

	if err := d.tick(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)); err == nil {
		t.Error("tick should report the dataset whose snapshots cannot be listed")
	}
	if len(fake.Snapshots) != 1 || !strings.HasPrefix(fake.Snapshots[0].Name, "tank/good@") {
		t.Errorf("snapshots = %v, want one of tank/good", fake.Names())
	}
	// One failing dataset is not a hang, so it must not make systemd restart Zvolta.
	if got := next(); got != "WATCHDOG=1" {
		t.Errorf("message = %q, want WATCHDOG=1", got)
	}
}
