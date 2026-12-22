# Zvolta Priorities

---

## P1 — Samba / Windows Previous Versions Integration

**Goal:** Windows clients on the same SMB share see ZFS snapshots as "Previous Versions" natively — no client software, no manual restore.

**Decision (D10/D18):** Option D — `.zfs/snapshot` direct access via `vfs_shadow_copy2`, with snapshot names refactored to be tier-agnostic. Tier moves to the `org.zvolta:tier` user property. Full analysis in [p1-samba-decision.md](p1-samba-decision.md).

**Implementation order:**

1. Naming + tier-property refactor (in progress) — `internal/snapshot/`, `internal/zfs/`
2. `org.zvolta:samba-expose` property enforcement — daemon sets `snapdir=visible` on datasets where this is on
3. `zvolta samba-config <share>` helper — emits a ready-to-paste `[share]` block
4. Integration tests against a real Samba instance

---

## Deferred / Out of Scope

- ZFS replication / remote snapshots (Syncoid territory)
- Web or GUI management interface
- Non-ZFS filesystem support
- Sub-minute snapshot scheduling
- Loki log integration (stdout is sufficient; Loki can consume slog output without changes)
