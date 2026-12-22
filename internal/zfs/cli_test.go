package zfs

import (
	"strings"
	"testing"
	"time"
)

func TestCLIKillsHungCommand(t *testing.T) {
	cli := &CLI{Binary: "sleep", Timeout: 100 * time.Millisecond}
	start := time.Now()
	_, err := cli.Run("30")
	if err == nil || !strings.Contains(err.Error(), "killed after 100ms") {
		t.Errorf("error = %v, want one saying it was killed after 100ms", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Errorf("returned after %v, want about 100ms", elapsed)
	}
}

func TestCLIReportsStderr(t *testing.T) {
	_, err := (&CLI{Binary: "sh"}).Run("-c", "echo no such pool >&2; exit 1")
	if err == nil || !strings.Contains(err.Error(), "no such pool") {
		t.Errorf("error = %v, want it to include stderr", err)
	}
}
