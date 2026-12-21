// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package adminwrite is the satellite's writer-pool scaffold for the admin
// mutation routes (scaffold S2, eshu-hq/eshu-api#496, epic
// eshu-hq/eshu-api#69). It holds configuration and lazily opened
// connection pools, one per mutation operation, and nothing else. It does
// not execute statements: no query text, no DDL, no mutation, no schema
// probe lives here. The stores that run mutations come from the pinned
// coreserve vehicle (ADR-0002) and take the *sql.DB this package hands
// out. Merging this package enables nothing. Outside internal/authwrite, the
// only importer is the flag-gated admin mutation boot,
// cmd/eshu-api/admin_mutation_pools.go (eshu-hq/eshu-api#336), which calls
// LoadConfig and Open only for the lanes whose flag is on; guard_test.go
// pins that allowlist file by file.
//
// # Per-operation login
//
// Each of the thirteen operations (operation.go) has its own DSN and pool
// ceiling, read from ESHU_API_ADMIN_WRITE_<NAME>_DSN and
// ESHU_API_ADMIN_WRITE_<NAME>_MAX_CONNS. Two operations that resolve to the
// same login identity (parsed user plus the role runtime parameter) are
// refused at load, so a credential grants one operation.
//
// # Audit pool
//
// Core appends the admin mutation audit events through a governance audit
// role separate from every operation role. With WithAuditPool and at least
// one enabled operation, LoadConfig also reads ESHU_API_ADMIN_WRITE_AUDIT_DSN
// and ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS (default 2). A missing audit DSN
// leaves the pool absent, not an error. The audit login must differ from
// every operation login, its ceiling joins PerReplicaConns, and Pools.AuditDB
// returns it. Without the option the audit variables are never read.
//
// LoadConfig reads the environment only for the operations the caller
// passes as enabled. An empty list reads nothing and yields an empty
// Config, which is how flag-OFF opens nothing. An enabled operation with no
// DSN is not an error: Config.Missing lists it so the route can answer a
// local 503.
//
// # Primary pin
//
// Every physical connection runs a pgx ValidateConnect chain before it is
// handed to database/sql (pin.go): refuse a server that reports
// is_superuser on, refuse a standby, refuse a read-only primary, then run
// the validator the DSN itself produced. The pin is forced in code, so a
// DSN cannot omit it. The two probe statements live inside pgx; this
// package holds no statement text. The cost is two round trips per new
// connection, none per request. The superuser check is best-effort (it is
// skipped when the server does not report the parameter, for example behind
// a pooler) and the pin runs at connect time only, so a primary demoted
// after a failover is caught when its connections recycle (30 minutes at
// most); the real controls are the per-operation least-privilege role
// grants and the primary-line budget the wiring re-validates with
// poolbudget.PrimaryLine over every primary-line pool.
//
// # Search path
//
// Every pool sends search_path=public as a startup parameter
// (eshu-hq/eshu-api#529). Core's trigger functions resolve unqualified
// names, core's manifests name schema public, and core's least-privilege
// proof runs its writer sessions under this value. The value is forced,
// like the primary pin: a search_path in the DSN, in the DSN options
// parameter, on the role, or on the database does not change it, because
// the server gives the startup parameter precedence. The server folds
// parameter names, so the override is case-insensitive: every DSN key
// that folds to search_path (SEARCH_PATH, Search_Path) is dropped before
// the forced one is set, and the startup message carries exactly one. The
// server matches the options parameter by exact name, so a differently
// cased options key is an unknown setting and fails the connect. The
// forced value rides the existing startup message, so it costs no round
// trip. It holds at session start only: a statement that changes the
// search path changes it for that pooled connection until the connection
// recycles. The authwrite pools carry it through the same OpenPinned
// seam.
//
// # Lazy pools
//
// Open builds one *sql.DB per configured operation through OpenPinned
// and its single connector-building function (pool.go). sql.OpenDB does
// not dial, so a primary outage cannot block API boot. Pool settings are
// fixed design defaults, not measured values. internal/authwrite opens
// the auth library pools through the same OpenPinned seam and labels its
// connect errors with ConnectReason, so the pin is never copied.
//
// # Budget
//
// Each pool ceiling is at least MinMaxConns and at most the primary's
// max_connections (poolbudget.PrimaryServerMaxConnections); the sums
// saturate instead of wrapping. LoadConfig validates the sum
// of the configured ceilings against the live primary line
// (poolbudget.PrimaryLine). The inputs are census constants, not
// environment knobs. Config.PerReplicaConns is exported so the wiring can
// add the other primary-line pools to the same formula.
//
// # Redaction
//
// Config and its per-operation entries keep the DSN and the parsed connection
// configuration unexported and render without them under every verb, JSON,
// and slog. Loader errors name the operation and the environment variable
// and never echo a value or wrap pgx parse text. Every connect error
// becomes a ConnectError with a fixed text and a closed reason label; the
// cause stays behind Unwrap so errors.Is and errors.As still classify.
//
// # Connector hook
//
// The ConnectError wrapper only bounds config, parse, and connect errors.
// Core bounds statement-phase errors with its own connector, exported as
// coreserve.NewBoundedConnector. This package must not import coreserve, so
// Open takes WithConnector: the caller passes a wrapper that Open applies to
// each pool's pgx stdlib connector, with the redacting connector kept
// outside it. The flag-ON boot passes core's bounded connector there. The
// schema probe runs in the boot through coreserve.ProbeAdminMutationSchema,
// not here, so the no-statement guard in guard_test.go is unchanged.
package adminwrite
