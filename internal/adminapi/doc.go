// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package adminapi owns the stdlib-only admin proof-read handlers, DTOs,
// pagination helpers, and readiness probe ported from
// github.com/eshu-hq/eshu/go/apilib/admin (Refs eshu-hq/eshu-api#890):
// the 7-method ReadStore port with row/filter types, the static tuning
// handler, the work-items query handler, the five B-query handlers, the
// maintenance reindex-progress read, the delta-union completeness check,
// the two collector terminal-failure reads (the per-instance
// collector-failures discovery read and the acknowledgements read, over
// the read-only TerminalFailureReadStore port), /readyz probing, and the
// per-family mounts.
//
// All list/query handlers enforce hard page bounds (default 100, max 500;
// reindex progress default 10, max 100), deterministic offset continuation,
// and canonical PaginationMetadata (with nested decision evidence bounded
// to 50 rows per decision). Stdlib only.
package adminapi
