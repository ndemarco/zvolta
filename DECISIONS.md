# Zvolta Design Decisions

Decisions made during planning. Each entry records the choice, rationale, and alternatives considered.

---

## D1: ZFS Interaction — Shell out to `zfs` CLI

**Decision:** Call `/sbin/zfs` (or `zfs` on PATH) via `os/exec` rather than using a Go ZFS library like `go-libzfs`.

**Rationale:**
- Avoids CGO dependency, preserving the single static binary goal
- Matches what SANoid does — proven approach
- More portable across ZFS versions and distributions
- Easier to test (mock command output vs mock C bindings)

**Alternatives considered:**
- `go-libzfs` — type-safe but requires CGO, libzfs headers at build time, and ties the binary to a specific ZFS version

---

## D2: Server Config Format — TOML

**Decision:** Use TOML for the daemon/server configuration file.

**Rationale:**
- Lighter than YAML, no ambiguous type coercion (the "Norway problem")
- Idiomatic for Go infrastructure tools
- Excellent Go library support (`BurntSushi/toml`, `pelletier/go-toml`)

---

## D3: Retention Semantics — Count-Based

**Decision:** Retention values (e.g., `snapshot-hourly=24`) mean "keep the N most recent snapshots of this tier." Not time-based.

**Rationale:**
- Matches SANoid behavior — proven, well-understood model
- Simpler to implement and reason about
- No ambiguity about what happens during downtime

---

## D4: Scheduling — Clock-Aligned with Configurable Offset

**Decision:** Snapshot schedules align to clock boundaries by default:
- Frequent: minutes from top of the hour
- Hourly: top of the hour
- Daily: midnight
- Weekly: Sunday midnight
- Monthly: 1st of month midnight
- Yearly: Jan 1 midnight

An instance-wide offset (positive or negative) is configurable in the server config to shift all boundaries.

**Rationale:**
- Predictable snapshot times that users can reason about
- Offset handles cases where midnight snapshots conflict with other scheduled work

A dataset can override the offset (D16).

---

## D5: Catch-Up After Downtime — Single Snapshot per Tier

**Decision:** If the daemon starts and snapshots are overdue for a tier, take one catch-up snapshot. Do not attempt to backfill the gap.

**Rationale:**
- Backfilling would create snapshots of the current state with past timestamps — misleading
- One catch-up snapshot ensures the dataset is protected going forward
- Matches practical expectations

---

## D6: Privilege Model — User-Configurable

**Decision:** Zvolta does not assume it runs as root. The daemon runs as whatever user is configured. ZFS permissions (either root or `zfs allow` delegation) are the user's responsibility to set up.

**Rationale:**
- Different environments have different security requirements
- `zfs allow` is the proper way to delegate snapshot permissions without root
- Documentation will cover both approaches

---

## D7: sanoid Compatibility — None (Clean Room)

**Decision:** Zvolta does not read sanoid's configuration or manage its snapshots. It never touches a snapshot it did not take, so both can run on the same dataset during a migration.

**Rationale:**
- Avoids the complexity of parsing sanoid's naming conventions
- Clean separation prevents accidental pruning of sanoid's snapshots

---

## D8: MVP Scope

**Decision:** Phase 1 (core snapshot management) is the MVP. Samba integration is Phase 2.

**Phase 1 delivers:**
- ZFS property-driven policy
- Scheduled snapshot creation across all tiers
- Count-based retention and pruning
- Management CLI (`zvolta status`, `zvolta snap`, `zvolta list`, etc.)
- Daemon with systemd integration

---

## D9: Snapshot Naming — Ownership Prefix and Timestamp

**Decision:** Snapshots are named `{prefix}{ISO8601}`, e.g. `zvolta_2026-03-05T14-00-00Z`. The tiers a snapshot serves are in its `org.zvolta:tier` property (D18). Zvolta manages only snapshots that match this form exactly and have that property.

**Rationale:**
- The prefix (default `zvolta_`, set in the server config) marks which snapshots belong to Zvolta
- The timestamp is UTC and sorts by name

---

## D12: Minimum Tick Interval — 1 Minute

**Decision:** The scheduler's minimum tick interval is 1 minute. Sub-minute scheduling is not supported.

**Rationale:**
- ZFS snapshot operations have non-trivial overhead
- 1-minute granularity is sufficient even for the most frequent snapshot tiers (frequent-period minimum is 5 minutes)
- Keeps the daemon lightweight

---

## D13: Logging — stdout for systemd Journal Capture

**Decision:** Phases 1 and 2 log to stdout only. systemd journal captures and manages log persistence. Loki-compatible structured log output is a future enhancement.

**Rationale:**
- Avoids duplicating what systemd journal already does well
- Simplifies daemon — no log file rotation, path config, or file handling
- `journalctl -u zvolta` is the standard way to view logs
- Loki integration can be added later without changing the logging interface (structured slog output is already Loki-friendly)

---

## D11: Testing — ZFS Test Pool in Build Pipeline

**Decision:** Integration tests use a small ZFS pool created as part of the build pipeline (e.g., file-backed zpool). Unit tests mock ZFS CLI output.

**Rationale:**
- Real ZFS operations catch issues that mocks miss
- File-backed pool is cheap and disposable
- Keeps unit tests fast and CI-friendly

---

## D15: SIGHUP — Config Reload (fields that are safe vs. require restart)

**Decision:** SIGHUP reloads the config file in place. Fields that are safe to update at runtime (`datasets`, `schedule_offset`, `metrics_dir`) are applied immediately. The others (`snapshot_prefix`, `zfs_binary`, `log_level`) need a daemon restart, and a change to them is ignored with a warning.

**Rationale:**
- `snapshot_prefix` is baked into every snapshot name Zvolta manages. Changing it at runtime would cause the daemon to stop recognising its own snapshots and create duplicates.
- `zfs_binary` is used for every ZFS call. Changing it mid-run is safe in theory but provides no practical benefit over a restart.
- Datasets and schedule offsets have no such problem — they affect future scheduling decisions only.

---

## D16: Per-Dataset Schedule Offset — Override Semantics

**Decision:** `org.zvolta:schedule-offset` (Go duration string, e.g. `"5m"`, `"-30s"`) overrides the global `schedule_offset` for that dataset. It does not add to the global offset. Zero / unset means use the global offset.

**Rationale:**
- Additive semantics (global + per-dataset) are confusing to reason about and hard to zero out.
- Override semantics are explicit: set the property to get exactly that offset, inherit to use the global default.

---

## D18: Samba Integration — Option D (.zfs/snapshot + tier-agnostic naming)

**Decision:** Snapshots use tier-agnostic names (`zvolta_<timestamp>`). The tiers a snapshot serves are recorded in its `org.zvolta:tier` user property, set atomically with snapshot creation via `zfs snapshot -o`. Samba reads `.zfs/snapshot` directly via `vfs_shadow_copy2`, with a single `shadow:format` pattern that covers all tiers.

**Rationale:**
- `vfs_shadow_copy2`'s `shadow:format` is a single strftime/strptime pattern. With tier embedded in the name (`zvolta_hourly_…`, `zvolta_daily_…`), no single format string can match all tiers — there's no strftime specifier for "match any of these literal strings."
- Keeping the tier in the name (Option A) would need one Samba share per tier.
- Clone-mount (Option B) creates hundreds of mounts in normal use — rejected on operational grounds.
- Symlink bridge (Option C) requires Samba's `wide links = yes`, re-introducing the security concern that flag exists to prevent — rejected.

**One snapshot per instant:** Tiers due at the same moment share one snapshot, because they would share one name. `org.zvolta:tier` holds a comma-separated list, e.g. `hourly,daily,weekly`. A snapshot is pruned only when none of its tiers needs it. D19 covers retention counts.

**Snapshot directory:** `snapdir` stays `hidden`. Samba can open `.zfs/snapshot` by path, and a visible directory would draw backups and ownership repairs into read-only snapshots.

Full analysis: `docs/p1-samba-decision.md`.

---

## D19: Retention Counts Are Literal, and Mistakes Delete Nothing

**Decision:** A tier's retention property says how many of its snapshots to keep.

| Value of e.g. `org.zvolta:snapshot-daily` | New daily snapshots | Existing daily snapshots |
|---|---|---|
| `7` | Taken | Newest 7 kept |
| `0` | None | All pruned |
| Unset | None | Left alone |
| Invalid, e.g. `seven` | None, and a warning is logged | Left alone |

Pruning applies only when `autosnap` and `autoprune` are both on. A snapshot that another tier still needs is kept.

Any invalid property logs one warning that names the dataset, the property and the value, and affects only that setting. An invalid `snapshot-frequent-period` stops the frequent tier only. An invalid `schedule-offset` falls back to the global offset. An unknown setting in the config file is an error, and the daemon does not start.

**Rationale:**
- A deliberate `0` and a typo mean different things. Kept snapshots cost space, which can be recovered; deleted ones cannot.
- A mistyped value must not stop snapshots for unrelated tiers or datasets.

---

## D20: Hang Detection — Command Timeout and systemd Watchdog

**Decision:** Each `zfs` command is killed after 60 seconds. The unit is `Type=notify` with `WatchdogSec=5min`. The daemon pings the watchdog after each dataset and after each tick, including ticks that reported errors.

**Rationale:**
- A killed `zfs` process can stay blocked in the kernel, for example on a suspended pool. The daemon stops waiting for it and moves on.
- The watchdog answers one question: is the daemon still running its loop? A tick that failed on a bad property has not hung, and restarting would not fix it.

---

## D21: Metrics — node_exporter Textfile

**Decision:** When `metrics_dir` is set, the daemon writes `zvolta.prom` there after every tick, for node_exporter's textfile collector. It has no HTTP endpoint.

| Metric | Meaning |
|---|---|
| `zvolta_last_snapshot_timestamp_seconds{dataset,tier}` | Time of the newest snapshot counted below. Absent if there is none |
| `zvolta_snapshot_count{dataset,tier}` | Snapshots the tier has. With `autoprune` on, one that survives only because another tier needs it is not counted, so the value settles at the retention count |
| `zvolta_last_tick_timestamp_seconds` | When the daemon last finished checking its datasets |
| `zvolta_tick_errors_total` | Checks with at least one error since the daemon started |

A dataset that cannot be read keeps its last known values.

**Rationale:**
- No listening port and no Prometheus library in the binary
- If the values disappeared on an error, an alert for stale snapshots would go quiet when it is needed
