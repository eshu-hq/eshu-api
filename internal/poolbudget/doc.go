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
// 10 of it (session 4, audit 2, admin_read 2, session_write 2;
// eshu-hq/eshu-api#568). The admin-mutations writer pools (adminwrite)
// may reserve up to 22, which leaves 1. Any pool after session_write
// (auth-G5 and later) needs a fresh primary connection census before it
// is added.
//
// The type moved here (issue eshu-hq/eshu-api#512) out of the D8
// session-store package, which eshu-hq/eshu-api#482 retires. The
// package imports nothing outside the standard library and executes
// nothing.
package poolbudget
