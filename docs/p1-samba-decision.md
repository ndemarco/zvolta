# P1: Samba Integration — Decision Analysis (D10)

## Goal

Windows clients on the same SMB share see ZFS snapshots as "Previous Versions" natively — no client software, no manual restore. User right-clicks a file → "Restore previous versions" → done.

## Decision

**Option D — `.zfs/snapshot` direct access via `vfs_shadow_copy2`, with snapshot names refactored to drop the tier component.**

Tier moves from the snapshot name into a ZFS user property (`org.zvolta:tier`) on each snapshot. New name format is `zvolta_<ISO8601>` (e.g. `zvolta_2026-03-05T14-00-00Z`). One Samba share configuration covers all tiers.

## Why not the alternatives

### Option A — `.zfs/snapshot` keeping current naming

Samba's `vfs_shadow_copy2` matches snapshots via `shadow:format`, which is a **single strftime/strptime pattern**. The current name format embeds the tier between the prefix and the timestamp:

```
zvolta_hourly_2026-03-05T14-00-00Z
zvolta_daily_2026-03-05T00-00-00Z
zvolta_weekly_2026-03-01T00-00-00Z
```

A `shadow:format` of `zvolta_hourly_%Y-%m-%dT%H-%M-%SZ` matches only hourly snapshots. There is no strftime specifier for "match any of these literal strings." The realistic paths under vanilla A are:

1. **One Samba share per tier** — operationally awful; users see "hourly" and "daily" as separate share namespaces
2. **Drop tier from the snapshot name** — which is exactly Option D

So Option A as-is doesn't actually work cleanly.

### Option B — clone-mount per snapshot

For each snapshot, Zvolta would create a ZFS clone and mount it at a `@GMT-...` path that Samba reads directly.

Mount sprawl is the problem:
- Typical retention per dataset: 12 frequent + 24 hourly + 30 daily + 8 weekly + 12 monthly + 5 yearly ≈ **91 snapshots**
- 5 datasets → ~455 mounts. 20 datasets → ~1800 mounts.
- `mount` output, systemd mount unit accounting, and ZFS metadata all scale linearly with snapshot count
- Every snapshot creation triggers `zfs clone` + mount; every prune triggers unmount + clone destroy + snapshot destroy
- Failed mount/unmount leaves orphan state Zvolta has to detect and recover from

Rejected on operational grounds.

### Option C — symlink bridge

Keep snapshots in `.zfs/snapshot`, create `@GMT-...` symlinks pointing into them. Samba reads through the symlinks.

The wide-link problem:
- Symlinks pointing into `.zfs/snapshot/<name>` cross a filesystem-internal boundary (`.zfs` is a virtual ZFS directory, not a real subdir)
- Samba treats this as a **wide link**; modern Samba disables `wide links` by default for security reasons
- Enabling `wide links = yes` re-introduces the security concern that flag exists to prevent
- Putting symlinks inside the dataset root keeps them in-share, but they still target `.zfs/snapshot/...` — same wide-link issue

Workable but adds Samba security configuration nuance the operator carries forever. Not worth it when Option D exists.

## Decision matrix

| Option | Naming change | Implementation effort | Mount/symlink sprawl | Long-term fragility |
|---|---|---|---|---|
| A (as-is) | No | Low | None | High — one share per tier |
| **D** (chosen) | **Yes (one-time refactor)** | **Medium (~1 day)** | **None** | **Low** |
| B (clone-mount) | No | High | Severe — hundreds of mounts | Medium |
| C (symlinks) | No | Medium | None | Medium — wide-link security |

## Samba configuration under Option D

Once snapshots use the tier-agnostic name, the Samba share config is:

```ini
[zvolta-data]
   path = /tank/data
   vfs objects = shadow_copy2 acl_xattr streams_xattr
   shadow:snapdir = .zfs/snapshot
   shadow:sort = desc
   shadow:format = zvolta_%Y-%m-%dT%H-%M-%SZ
```

`vfs_shadow_copy2` parses every entry in `.zfs/snapshot` that matches `shadow:format` and presents each as `@GMT-...` to Windows. All tiers visible in one share, no per-tier configuration.

Three points this configuration depends on. None has been tested against a real Samba server yet:

1. **List every module the share needs in `vfs objects`.** A share-level value replaces the `[global]` one, it does not add to it. On a server whose global setting is `acl_xattr streams_xattr`, a share that lists only `shadow_copy2` loses its stored Windows permissions and alternate data streams.
2. **Do not set `shadow:snapprefix`.** It makes Samba expect a delimiter (`shadow:delimiter`, default `_GMT`) between the prefix and the timestamp. Zvolta names have none, so nothing would match. The literal `zvolta_` in `shadow:format` is enough.
3. **Leave `snapdir` at its default, `hidden`.** A hidden `.zfs` directory can still be opened by its path, which is how Samba reads it. Making it visible exposes every snapshot to directory walks: backups, searches and ownership repairs would descend into read-only copies of old files.

Files in a snapshot keep the owner and permissions they had when it was taken. After an ownership change on the live files, older versions may be refused to Windows users.

## Backward compatibility

The naming refactor doesn't strand existing snapshots:

- `ParseName` accepts both formats, and a new-format snapshot can serve several tiers:
  - New: `zvolta_<timestamp>` → returns `Tier = ""`; tiers resolved via the `org.zvolta:tier` property, a comma-separated list
  - Old: `zvolta_<tier>_<timestamp>` → returns `ParsedName` with tier from the name (current behavior)
- `ListManaged` uses the name's tier when present, falls back to the property otherwise
- No migration script needed; existing snapshots continue to be managed correctly until they age out of retention
- Snapshots with old-format names do not match `shadow:format`, so they do not appear in Previous Versions

## Scope of the refactor

**Touched:** `internal/snapshot/`, `internal/zfs/zfs.go`, `DECISIONS.md`, and `daemon/` and `cmd/zvolta/` where they create and prune snapshots.

**Not touched:** `scheduler/`, `config/`.

## What this decision does not cover

The actual Samba `vfs_shadow_copy2` integration — writing a `zvolta samba-config` helper, integration-testing against a real Samba instance — is the next step after this refactor lands. It's tracked in priorities.md and will be its own implementation pass.
