package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/ndemarco/zvolta/internal/config"
	"github.com/ndemarco/zvolta/internal/metrics"
	"github.com/ndemarco/zvolta/internal/policy"
	"github.com/ndemarco/zvolta/internal/scheduler"
	"github.com/ndemarco/zvolta/internal/snapshot"
	"github.com/ndemarco/zvolta/internal/zfs"
)

// Daemon is the main snapshot management daemon.
type Daemon struct {
	Config     config.Config
	ConfigFile string // path to the TOML config file, used for SIGHUP reload
	ZFS        *zfs.Client
	Policy     *policy.Engine
	Scheduler  *scheduler.Schedule
	Snapshots  *snapshot.Manager
	Logger     *slog.Logger

	metrics metrics.Metrics
}

// New creates a Daemon from a loaded config.
func New(cfg config.Config, configFile string, logger *slog.Logger) *Daemon {
	client := zfs.NewClient(cfg.ZFSBinary)
	return &Daemon{
		Config:     cfg,
		ConfigFile: configFile,
		ZFS:        client,
		Policy: &policy.Engine{
			ZFS:    client,
			Logger: logger,
		},
		Scheduler: &scheduler.Schedule{Offset: cfg.ScheduleOffset.Duration},
		Snapshots: &snapshot.Manager{
			ZFS:    client,
			Prefix: cfg.SnapshotPrefix,
			Logger: logger,
		},
		Logger: logger,
	}
}

// reload re-reads the config file and applies changes that are safe to update
// without restarting. Fields that require restart (snapshot_prefix, zfs_binary,
// log_level) are ignored with a warning if they differ.
func (d *Daemon) reload() {
	cfg, err := config.Load(d.ConfigFile)
	if err != nil {
		d.Logger.Error("config reload failed, keeping current config", "error", err)
		return
	}
	if cfg.SnapshotPrefix != d.Config.SnapshotPrefix {
		d.Logger.Warn("snapshot_prefix change requires daemon restart; ignoring",
			"current", d.Config.SnapshotPrefix, "new", cfg.SnapshotPrefix)
		cfg.SnapshotPrefix = d.Config.SnapshotPrefix
	}
	if cfg.ZFSBinary != d.Config.ZFSBinary {
		d.Logger.Warn("zfs_binary change requires daemon restart; ignoring",
			"current", d.Config.ZFSBinary, "new", cfg.ZFSBinary)
		cfg.ZFSBinary = d.Config.ZFSBinary
	}
	if cfg.LogLevel != d.Config.LogLevel {
		d.Logger.Warn("log_level change requires daemon restart; ignoring",
			"current", d.Config.LogLevel, "new", cfg.LogLevel)
		cfg.LogLevel = d.Config.LogLevel
	}
	d.Config = cfg
	d.Scheduler.Offset = cfg.ScheduleOffset.Duration
	d.warnIfNoDatasets()
	d.Logger.Info("config reloaded",
		"datasets", cfg.Datasets,
		"offset", cfg.ScheduleOffset.Duration.String(),
	)
}

// warnIfNoDatasets reports a config that leaves the daemon with nothing to do.
func (d *Daemon) warnIfNoDatasets() {
	if len(d.Config.Datasets) == 0 {
		d.Logger.Warn("no datasets configured, so no snapshots will be taken", "config", d.ConfigFile)
	}
}

// lockDir returns the directory for the PID file. systemd sets
// RUNTIME_DIRECTORY from RuntimeDirectory= in the unit. A daemon started by
// hand uses the same path, so it cannot run alongside the service.
func lockDir() string {
	if dir := os.Getenv("RUNTIME_DIRECTORY"); dir != "" {
		return dir
	}
	return "/run/zvolta"
}

const lockFile = "zvolta.pid"

// acquireLock writes a PID file and returns a cleanup function. Returns an
// error if another instance is running.
func acquireLock() (func(), error) {
	dir := lockDir()
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("creating lock dir: %w", err)
	}
	path := filepath.Join(dir, lockFile)

	// Check for existing lock
	if data, err := os.ReadFile(path); err == nil {
		var pid int
		if _, err := fmt.Sscanf(string(data), "%d", &pid); err == nil {
			// Check if process is still running
			if proc, err := os.FindProcess(pid); err == nil {
				if err := proc.Signal(syscall.Signal(0)); err == nil {
					return nil, fmt.Errorf("another zvolta instance is running (pid %d)", pid)
				}
			}
		}
	}

	if err := os.WriteFile(path, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0644); err != nil {
		return nil, fmt.Errorf("writing lock file: %w", err)
	}

	return func() { os.Remove(path) }, nil
}

// Run starts the daemon main loop. It blocks until the context is cancelled
// or a termination signal is received.
func (d *Daemon) Run(ctx context.Context) error {
	unlock, err := acquireLock()
	if err != nil {
		return err
	}
	defer unlock()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	// Handle signals
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer signal.Stop(sigCh)

	d.Logger.Info("zvolta daemon starting",
		"datasets", d.Config.Datasets,
		"prefix", d.Config.SnapshotPrefix,
		"offset", d.Config.ScheduleOffset.Duration.String(),
	)

	d.warnIfNoDatasets()
	d.notify("READY=1")

	// Run immediately on start, then tick every minute
	if err := d.tick(time.Now()); err != nil {
		d.Logger.Error("tick failed", "error", err)
	}

	for {
		nextTick := scheduler.NextTick(time.Now())
		timer := time.NewTimer(time.Until(nextTick))

		select {
		case <-ctx.Done():
			timer.Stop()
			d.Logger.Info("daemon shutting down")
			return nil

		case sig := <-sigCh:
			timer.Stop()
			switch sig {
			case syscall.SIGHUP:
				d.Logger.Info("received SIGHUP, reloading config")
				d.reload()
			default:
				d.Logger.Info("received shutdown signal", "signal", sig.String())
				return nil
			}

		case now := <-timer.C:
			if err := d.tick(now); err != nil {
				d.Logger.Error("tick failed", "error", err)
			}
		}
	}
}

// tick runs one cycle: resolve policies, create due snapshots, prune.
// Continues on per-dataset errors; returns the first error encountered so the
// caller knows the tick was not fully successful.
//
// It pings the systemd watchdog after each dataset and at the end, even when
// something failed: the watchdog restarts a daemon that hangs, and a restart
// does not fix a bad property.
func (d *Daemon) tick(now time.Time) error {
	var firstErr error
	managed := make(map[string]bool)
	for _, root := range d.Config.Datasets {
		policies, err := d.Policy.ResolveAll(root)
		if err != nil {
			d.Logger.Error("failed to resolve policies", "root", root, "error", err)
			if firstErr == nil {
				firstErr = err
			}
		}

		for i := range policies {
			managed[policies[i].Dataset] = true
			if err := d.processDataset(&policies[i], now); err != nil {
				d.Logger.Error("failed to process dataset", "dataset", policies[i].Dataset, "error", err)
				if firstErr == nil {
					firstErr = err
				}
			}
			d.notify("WATCHDOG=1")
		}
	}
	d.writeMetrics(managed, firstErr != nil)
	d.notify("WATCHDOG=1")
	return firstErr
}

func (d *Daemon) processDataset(p *policy.Policy, now time.Time) error {
	lastSnaps, err := d.Snapshots.LastSnapshotTimes(p.Dataset)
	if err != nil {
		return fmt.Errorf("getting last snapshot times: %w", err)
	}

	dueTiers := d.Scheduler.Due(p, now, lastSnaps)

	// One snapshot serves every tier due at this instant. A failure does not
	// stop pruning, which may be what frees the space the next attempt needs.
	var createErr error
	if len(dueTiers) > 0 {
		createErr = d.Snapshots.Create(p.Dataset, dueTiers, now)
	}

	// Prune if autoprune is enabled
	if p.AutoPrune {
		if _, err := d.Snapshots.Prune(p.Dataset, p.Retention, false); err != nil {
			return errors.Join(createErr, fmt.Errorf("pruning %s: %w", p.Dataset, err))
		}
	}

	return errors.Join(createErr, d.collectMetrics(p))
}

// collectMetrics records the snapshots a dataset has now. Tiers in the policy
// are reported even when they have none. With autoprune on, a snapshot that
// survives only because another tier needs it is not counted, so a tier's count
// settles at its retention count.
func (d *Daemon) collectMetrics(p *policy.Policy) error {
	if d.Config.MetricsDir == "" {
		return nil
	}
	grouped, err := d.Snapshots.ListManaged(p.Dataset)
	if err != nil {
		return fmt.Errorf("collecting metrics: %w", err)
	}
	stats := make(map[snapshot.Tier]metrics.TierStats)
	for tier := range p.Retention {
		stats[tier] = metrics.TierStats{}
	}
	for tier, snaps := range grouped {
		if p.AutoPrune {
			snaps = snapshot.Needed(tier, snaps, p.Retention)
		}
		if len(snaps) == 0 {
			continue
		}
		stats[tier] = metrics.TierStats{Count: len(snaps), Last: snaps[len(snaps)-1].Timestamp}
	}
	if d.metrics.Datasets == nil {
		d.metrics.Datasets = make(map[string]map[snapshot.Tier]metrics.TierStats)
	}
	d.metrics.Datasets[p.Dataset] = stats
	return nil
}

// writeMetrics finishes a tick by writing the metrics file. After a tick with
// errors, datasets missing from managed keep their last known values, so that a
// stale-snapshot alert still sees the ones that could not be read.
func (d *Daemon) writeMetrics(managed map[string]bool, failed bool) {
	if failed {
		d.metrics.TickErrors++
	} else {
		maps.DeleteFunc(d.metrics.Datasets, func(dataset string, _ map[snapshot.Tier]metrics.TierStats) bool {
			return !managed[dataset]
		})
	}
	if d.Config.MetricsDir == "" {
		return
	}
	d.metrics.LastTick = time.Now()
	if err := d.metrics.Write(d.Config.MetricsDir); err != nil {
		d.Logger.Error("could not write metrics", "error", err)
	}
}
