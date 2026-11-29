// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package poolbudget holds the global PostgreSQL connection arithmetic
// every eshu-api pool is sized against (ADR-0002). Budget pins the
// formula: PerReplicaMaxConns x (MaxReplicas + SurgeReplicas) plus the
// standing consumers and headroom must fit the server's
// max_connections, and Validate rejects a bare per-pod number.
//
// PrimaryLine is the single source of the live primary-line inputs
// (primary.go), and PrimaryPerReplicaShare is the per-replica demand
// they admit, which the authwrite and adminwrite pool families split.
// The reader lanes (internal/adminread, internal/authread) size their
// replica line with the same Budget and their own inputs.
//
// The share is 33 per replica. At the defaults the authwrite pools take
// 14 of it (session 4, audit 2, admin_read 2, session_write 2,
// identity_login 2, identity_write 2; eshu-hq/eshu-api#579 added the
// last two, 10 before). The admin-mutations writer pools (adminwrite)
// split the same share: one enabled lane reserves 4 at the defaults (a
// writer pool of 2 plus the shared audit pool of 2, 18 of 33 with the
// auth pools), and each further lane adds its own MAX_CONNS. Next to
// the six auth pools at the defaults the joint check admits at most 19
// adminwrite connections per replica (14 + 19 = 33); the 22 it admitted
// next to the four pools before them no longer fits. A second steady
// replica (2 + 1 surge) cuts the share to 22, which 18 still fits.
//
// These inputs are stale QA census numbers. The next primary connection
// census must capture the live max_connections and the standing fleet
// (873 predates the knob change), backends per role, the auth audit pool
// wait, and login p99 together with pod CPU throttling at 10 logins/s
// (the identity login pool is bound by bcrypt CPU, not connections).
//
// The type moved here (issue eshu-hq/eshu-api#512) out of the D8
// session-store package, which eshu-hq/eshu-api#482 retires. The
// package imports nothing outside the standard library and executes
// nothing.
package poolbudget
