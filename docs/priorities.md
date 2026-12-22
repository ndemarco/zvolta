# Zvolta Priorities

---

Zvolta's primary purpose is fast local rollback, with policy held in inheritable ZFS properties instead of a separate config file. Windows Previous Versions is the second goal.

---

## P1 — Replace sanoid for local rollback

**Goal:** Zvolta is reliable enough to take over snapshots on a production ZFS server, one dataset first.

1. Tier-agnostic snapshot names, with one snapshot for all tiers due at the same instant (D18)
2. Validation and resilience hardening
3. Metrics and the v0.2.0 release

---

## P2 — Windows Previous Versions through Samba

**Goal:** Windows clients on an SMB share see ZFS snapshots as "Previous Versions" natively — no client software, no manual restore.

**Decision (D18):** Samba reads `.zfs/snapshot` directly via `vfs_shadow_copy2`. Full analysis in [p1-samba-decision.md](p1-samba-decision.md).

1. `zvolta samba-config <share>` helper — emits a ready-to-paste `[share]` block
2. Integration tests against a real Samba instance, including Windows permissions and a hidden `.zfs` directory

---

## Deferred / Out of Scope

- ZFS replication / remote snapshots (Syncoid territory)
- Web or GUI management interface
- Non-ZFS filesystem support
- Sub-minute snapshot scheduling
- Loki log integration (stdout is sufficient; Loki can consume slog output without changes)
