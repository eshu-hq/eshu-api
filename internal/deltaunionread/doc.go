// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package deltaunionread owns the dedicated delta-union reader pool and
// its role manifest (satellite eshu-hq/eshu-api#169): the ACTIVE-side
// reader behind the flag-gated delta-union completeness lane.
//
// The reader itself stays satellite-owned: cmd/eshu-api binds the pool
// this package opens through adminread.NewStoreFromPool, so the four
// core-parity statements, their spans, their cap, and their typed errors
// keep one implementation in internal/adminread. This package does not
// import internal/adminread. Its role holds ReadGrants (SELECT on named
// columns only). It is a separate pool from the admin read pool: that
// role holds the table grants of seven other lanes, and core's "one role
// per pool" rule keeps the delta role to its own manifest. The grant
// manifest plus the provisioning SQL lives in grants.go; the boot
// refuses a boot-time schema probe (D12), so a missing grant surfaces
// per request as 42501, never as a boot refusal.
//
// What the host adds, and this package owns:
//
//   - The pool. One lazily connecting, primary-pinned *pgxpool.Pool opened
//     through adminwrite.PinnedConnConfig, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation. A pgxpool pool has no database/sql connector hook,
//     so there is no bounded connector and no connect-failure counter on
//     this lane; the absence is recorded, not re-invented. Connect errors
//     stay pgx errors: the per-request requirePrimary check in
//     internal/adminread maps the standby pin to the permanent
//     unconfigured 503.
//   - The per-request standby check stays in internal/adminread: the
//     connect-time pin alone misses a pooler that repoints an open
//     connection.
//
// Every statement runs and closes before the next, so one request holds
// at most one pool connection.
package deltaunionread
