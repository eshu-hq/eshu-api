// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package pgpools owns the three cohesive Postgres pools of eshu-api
// plus one optional audit pool (eshu-hq/eshu-api#889). It replaces the
// 56 per-lane DSNs and 29 per-lane pool packages with:
//
//   - Read (ESHU_API_READ_DSN, default 12 conns): SELECT-only over the
//     deduplicated union of every former reader census. It holds zero
//     write grants; ProbeRead files any write privilege as excess.
//   - AuthWrite (ESHU_API_AUTH_WRITE_DSN, default 6 conns): the
//     identity/auth tables only, plus the governance audit SELECT
//     summary columns and, when no audit pool is configured, the
//     append-only audit INSERT. It holds zero privileges on core
//     pipeline tables; ProbeAuthWrite checks the sentinel set.
//   - AdminWrite (ESHU_API_ADMIN_WRITE_DSN, default 4 conns): the
//     union of the thirteen admin-mutation manifests, the supply-chain
//     suppression writer census, and the schema-probe ledger read,
//     plus the audit INSERT when no audit pool is configured. It
//     holds zero write privileges on auth tables; ProbeAdminWrite
//     checks that set and the suppression ON CONFLICT arbiters.
//   - AuditWrite (ESHU_API_AUDIT_WRITE_DSN, default 2 conns,
//     optional): only the append-only governance audit grants. When
//     it is unset, audit appends ride the AuthWrite and AdminWrite
//     pools, which still hold zero UPDATE or DELETE on
//     governance_audit_events.
//
// Budget: 12 + 6 + 4 = 22 connections per replica, or 24 with the
// audit pool, always <= 24 and always inside
// poolbudget.PrimaryPerReplicaShare (124). The minima are
// MinReadMaxConns (4, the findings IaC dead-code concurrency floor)
// and MinWriteMaxConns (2).
//
// Every pool is primary-pinned: each physical connection refuses a
// superuser login (ErrSuperuser), a standby (ErrNotPrimary), and a
// read-only primary (ErrReadOnly), and starts with
// search_path=public forced over any DSN spelling. Pools connect
// lazily, so opening one never dials and a primary outage cannot
// block boot. Connect failures surface only as ConnectError carrying
// a closed reason label; no DSN text, user, host, or database ever
// appears in an error, a render, JSON, or a log value from this
// package.
//
// LoadConfig reads only the eight variables above. The 112 legacy
// per-lane variables are not read here; ValidateRemovedDSNs reports
// any that are still set so the boot can refuse with the replacement
// named. Distinct pools must resolve to distinct login identities:
// sharing one credential across roles would erase the least-privilege
// boundary the separate roles exist to hold.
package pgpools
