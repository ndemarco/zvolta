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

**Phase 2 consideration:** Per-dataset schedule offset via `org.zvolta:schedule-offset` ZFS property, inheritable down the dataset tree. This would allow different dataset subtrees to snapshot at different offsets while keeping the global offset as the default.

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

## D7: SANoid Compatibility — None (Clean Room)

**Decision:** Zvolta does not attempt to read, manage, or coexist with SANoid-named snapshots. It is a clean replacement.

**Rationale:**
- Avoids complexity of parsing SANoid naming conventions
- Users migrating from SANoid should decommission it first
- Clean separation prevents accidental pruning of SANoid snapshots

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

## D9: Snapshot Naming — Two-Layer Architecture

**Decision:** ZFS snapshots use a Zvolta-native naming scheme. Samba-compatible names are produced by a deterministic translation layer. These are two separate systems with two separate purposes, connected by a dynamic, definable bridge.

**ZFS snapshot name format (Phase 1):**
`zvolta_{tier}_{ISO8601}` e.g., `zvolta_hourly_2026-03-05T14-00-00Z`

The name encodes three things:
1. **Ownership prefix** (default `zvolta_`, overridable in server config) — namespace boundary so Zvolta never touches non-Zvolta snapshots and vice versa
2. **Tier** (`hourly`, `daily`, etc.) — required for per-tier retention/pruning
3. **Timestamp** (ISO 8601) — deterministic, lexicographically sortable, unique at 1-minute resolution

**Superseded by D18:** the tier is no longer part of the name, and there is no translation layer or translation property. The rest of this entry is the original decision.

**Samba name translation (Phase 2):**
A per-dataset translation spec, held in a ZFS property, defines how to deterministically convert the Zvolta-native name into a Samba-compatible shadow copy name (e.g., `@GMT-2026.03.05-14.00.00`). The translation is:
- Algorithmic and stateless — no mapping database
- Reversible — given a Samba name, you can recover the ZFS snapshot name
- Per-dataset configurable — different datasets can use different translation specs

**Design of the translation spec is deferred to Phase 2.**

---

## D10: Samba `.zfs/snapshot` vs Clone-Mount — Deferred

**Decision:** Whether Samba reads from `.zfs/snapshot/<name>` directly or requires clone-mounted snapshots is deferred for investigation during Phase 2.

**Superseded by D18.**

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

## D14: Templates — Deferred to Phase 2

**Decision:** The `org.zvolta:template` property (named/shared policy templates across datasets) is a Phase 2 feature. Phase 1 requires explicit per-dataset properties or inheritance.

**Rationale:**
- Inheritance already reduces repetition for common cases
- Templates add configuration complexity that isn't needed for the MVP
- Phase 2 can design templates alongside the naming algorithm

---

## D11: Testing — ZFS Test Pool in Build Pipeline

**Decision:** Integration tests use a small ZFS pool created as part of the build pipeline (e.g., file-backed zpool). Unit tests mock ZFS CLI output.

**Rationale:**
- Real ZFS operations catch issues that mocks miss
- File-backed pool is cheap and disposable
- Keeps unit tests fast and CI-friendly

---

## D15: SIGHUP — Config Reload (fields that are safe vs. require restart)

**Decision:** SIGHUP reloads the config file in place. Fields that are safe to update at runtime (`datasets`, `schedule_offset`, `log_level`, `templates`) are applied immediately. Fields that would corrupt state if changed mid-run (`snapshot_prefix`, `zfs_binary`) are ignored with a warning — they require a full daemon restart.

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

## D17: Policy Templates — Definition Location and Merge Semantics

**Decision:** Templates are defined in the server config (`[templates.<name>]` sections), not as ZFS datasets. Datasets reference a template via `org.zvolta:template=<name>`. Template property values are the baseline; any dataset-level ZFS property that is not `-` (unset) overrides the template value.

**Rationale:**
- Templates are infrastructure-level configuration (shared across many datasets), so they belong in the server config, not on individual datasets.
- Merge-by-override is intuitive: the dataset ZFS property always wins, making it safe to set a template globally and override specific tiers per dataset.
- A template name that doesn't exist in the server config is a hard error at resolve time, not a silent fallback — prevents misconfiguration from going undetected.

---

## D18: Samba Integration — Option D (.zfs/snapshot + tier-agnostic naming)

**Decision:** Snapshots use tier-agnostic names (`zvolta_<timestamp>`). The tiers a snapshot serves are recorded in its `org.zvolta:tier` user property, set atomically with snapshot creation via `zfs snapshot -o`. Samba reads `.zfs/snapshot` directly via `vfs_shadow_copy2`, with a single `shadow:format` pattern that covers all tiers.

**Rationale:**
- `vfs_shadow_copy2`'s `shadow:format` is a single strftime/strptime pattern. With tier embedded in the name (`zvolta_hourly_…`, `zvolta_daily_…`), no single format string can match all tiers — there's no strftime specifier for "match any of these literal strings."
- The realistic alternatives under Option A as previously framed were: one Samba share per tier (operationally bad), or a naming redesign. The redesign is contained (two files, ~1 day) and unlocks one Samba config covering all tiers.
- Clone-mount (Option B) creates hundreds of mounts in normal use — rejected on operational grounds.
- Symlink bridge (Option C) requires Samba's `wide links = yes`, re-introducing the security concern that flag exists to prevent — rejected.

**One snapshot per instant:** Tiers due at the same moment share one snapshot, because they would share one name. `org.zvolta:tier` holds a comma-separated list, e.g. `hourly,daily,weekly`. A snapshot is pruned only when none of its tiers needs it. A tier with no retention count keeps its snapshots, so a missing or mistyped policy value never deletes anything.

**Snapshot directory:** `snapdir` stays `hidden`. Samba can open `.zfs/snapshot` by path, and a visible directory would draw backups and ownership repairs into read-only snapshots.

**Backward compatibility:** `ParseName` accepts both new (`zvolta_<ts>`) and legacy (`zvolta_<tier>_<ts>`) formats. `ListManaged` resolves tier from the parsed name when available, falls back to the `org.zvolta:tier` property otherwise. No migration needed; existing snapshots continue to be managed correctly until they age out of retention.

**Supersedes:** D10 (deferred decision on Samba access path), and the tier-in-name format and translation layer in D9.

Full analysis: `docs/p1-samba-decision.md`.

---

## D19: Invalid Configuration — Report It, Disable the Least, Delete Nothing

**Decision:** An invalid ZFS property value logs one warning that names the dataset, the property and the value. It disables only its own setting: a bad retention count disables that tier, a bad `snapshot-frequent-period` disables the frequent tier, a bad `schedule-offset` falls back to the global offset. A dataset that references an unknown template is skipped, and the others are still processed. An unknown key in a `[templates.<name>]` block is a config error, and the daemon does not start.

Snapshots of a disabled tier are kept, not pruned.

**Rationale:**
- A mistyped value must not stop snapshots for unrelated tiers or datasets.
- A typo and a deliberate `0` look the same to pruning. Keeping snapshots costs space, which can be recovered; deleting them loses rollback points, which cannot. To remove them, use `zfs destroy`.

---

## D20: Hang Detection — Command Timeout and systemd Watchdog

**Decision:** Each `zfs` command is killed after 60 seconds. The unit is `Type=notify` with `WatchdogSec=5min`. The daemon pings the watchdog after each dataset and after each tick, including ticks that reported errors.

**Rationale:**
- A killed `zfs` process can stay blocked in the kernel, for example on a suspended pool. The daemon stops waiting for it and moves on.
- The watchdog answers one question: is the daemon still running its loop? A tick that failed on a bad property has not hung, and restarting would not fix it.
