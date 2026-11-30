// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package failureread owns the collector-failure reader pool and the host
// adapter around core's collector-failure reader (satellite
// eshu-hq/eshu-api#322 and #321): the collector-failures query and the
// acknowledgements query.
//
// The reader itself is core's: cmd/eshu-api builds it with
// coreserve.NewCollectorFailureReader over the pool Open returns and hands
// it to NewStore. This package does not import coreserve. Core's reader
// carries the window, the resolved and acknowledgement-cover predicates,
// the list SQL, and the bounded failure-class vocabulary, so the satellite
// keeps no copy of them. vocabulary_pin_test.go pins the vocabulary, the
// operation bound, and the window core applies at the linked coreserve
// version, so a bump that changes any of them fails a test here.
//
// What the host adds, and this package owns:
//
//   - The pool. One lazily connecting, primary-pinned *sql.DB opened
//     through adminwrite.OpenPinnedWith, so the superuser, standby, and
//     read-only refusals and the forced search_path=public have one
//     implementation. Its role holds coreserve.CollectorFailureReadGrants
//     (SELECT on named columns only) plus the schema probe rows. It is a
//     separate pool from the admin read pool: that role holds the table
//     grants of seven other lanes, and core's "one role per pool" rule
//     keeps the reader's role to its own manifest. Connect errors are a
//     ConnectError with fixed text and a closed reason.
//   - The standby check. Core's README leaves it to the host: every read
//     first runs SELECT pg_is_in_recovery() on the reader pool, because the
//     connect-time pin alone misses a pooler that repoints an open
//     connection, and acknowledge-then-list is a read-your-writes flow. A
//     standby answers ErrReplica, which the api lanes serve as the
//     permanent not-configured 503.
//   - Error shaping for the api lanes' structural views
//     (api/terminal_failure_reads_observe.go): ReadError carries a closed
//     step (StepPrimary or StepStore) and the SQLSTATE; Unwrap keeps
//     context errors visible. Core's fail-closed projection refusal
//     becomes ProjectionNotCurrentError. coreserve v0.3.0 exports neither
//     the sentinel nor the type, so the match is on core's fixed refusal
//     text; the store test drives the real reader and fails if core
//     changes it.
//   - Store spans: one postgresql/read span per successful step.
//
// Every statement runs and closes before the next, so one request holds
// at most one pool connection.
package failureread
