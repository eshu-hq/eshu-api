// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package codegraph implements the hosted Neo4j + Postgres query engine for
// POST /api/v0/code/detect-changes and POST /api/v0/code/repo-map using the
// canonical github.com/eshu-hq/eshu-sdk/wirecontract/codegraph types.
//
// Both operations enforce repository and tenant scope authorization fail-closed:
// an empty or ungranted repository scope returns a valid empty result with
// truth.level = "fallback" and truth.freshness.state = "unavailable" without
// touching Neo4j, and every Cypher read binds parameterized repository and
// grant predicates with strict upper bounds on traversal depth, per-target
// fan-in via Neo4j 5.23+ scoped CALL (target) subqueries, and limit+1 scan-cap
// probes that report truth.level = "partial" and truth.truncated = true when
// any bound is hit.
//
// DetectChanges rejects local-git-only inputs (commit_range, include_untracked,
// or base_ref/staged without changed_files) with ErrInvalidArgument, skips
// affected-service lookups on an empty diff, attributes changed file paths and
// 1-based line ranges to enclosing graph symbols, computes bounded upstream
// production callers (1 <= max_depth <= 6), separates affected test symbols,
// discovers cross-repo callers and affected workloads/services, scores
// deterministic change risk (low/medium/high), and self-validates the response
// payload and hosted TruthEnvelope against wirecontract/codegraph validators.
//
// RepoMap ranks high-fan-in hub symbols, groups symbols and import edges into
// cohesive module/directory clusters, and deterministically trims the lowest-
// ranked entries so the wire-encoded wirecontract.ResponseEnvelope (matching
// httpwire.WriteJSON with SetEscapeHTML(false) and trailing newline) stays
// strictly within max_bytes (<= 6000 bytes), recording truth.truncated = true,
// truth.level = "partial", and truth.omissions (detail = "response_byte_budget")
// whenever trimming occurs.
package codegraph
