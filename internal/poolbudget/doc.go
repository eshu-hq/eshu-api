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
// they admit. Since #889 the only primary-line consumers are the
// cohesive Postgres pools (internal/pgpools): the read pool
// (ReadDefaultMaxConns 12), the auth writer pool
// (AuthWriteDefaultMaxConns 6), the admin writer pool
// (AdminWriteDefaultMaxConns 4), and the optional audit pool
// (AuditWriteDefaultMaxConns 2). At the defaults they demand
// PrimaryDefaultDemand 22 per replica (24 with the optional audit
// pool, PrimaryDefaultDemandWithAudit), <= 24 and 100 inside the
// share. Only configured pools count, so an unconfigured pool adds
// nothing until its DSN is set; pgpools.LoadConfig validates the
// summed configured demand against the share in one place.
//
// The share is 124 per replica under the 2026-12-05 ops-qa standing-fleet
// re-census (server 1000, standing fleet 692, headroom 60, 1 + 1 replicas;
// previously 33 against the stale pre-cap standing fleet of 873). A
// second steady replica (2 + 1 surge) cuts the share to
// (1000 - 692 - 60) / 3 = 82, which the cohesive demand still fits
// (24 <= 82, 824 of 1000 server connections). Before #889 the thirty
// per-lane consumers summed to 111 per replica on this line (13 to
// spare, and refusing on 2 + 1 replicas); the consolidation is what
// leaves the 100-connection margin.
//
// These inputs describe the ops-qa primary line as of 2026-12-05;
// ops-prod is uncensused. Re-census before enabling primary-line pools
// on another cluster or after changing standing-fleet pool maxima.
//
// The type moved here (issue eshu-hq/eshu-api#512) out of the D8
// session-store package, which eshu-hq/eshu-api#482 retires. The
// package imports nothing outside the standard library and executes
// nothing.
package poolbudget
