// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package terminalfailure mirrors the core collector terminal-failure
// vocabulary the satellite collector-failures list needs (satellite
// eshu-hq/eshu-api#322), which the acknowledgements query (satellite
// eshu-hq/eshu-api#321) also bounds its classes with: the failure-class
// tables and
// BoundedFailureClassForInstance (core
// go/internal/status/collector/terminal_failure_classes.go),
// BoundedFailureOperation (core
// go/internal/status/collector/terminal_failure.go), and the instance
// window Cutoff (core terminalFailureCutoff in
// go/internal/storage/postgres/workflow_terminal_failure_status.go).
//
// Core exports none of these: they live in core internal packages that
// neither apilib nor coreserve re-exports, so the satellite cannot
// import them. This package is a derived mirror, never a hand-frozen
// copy. upstream_parity_test.go parses the byte-pinned core copies in
// contracts/upstream (eshu 826eb8b9d2, gated by
// scripts/parity.d/admin-322-collector-failures.sh) and requires every
// table, constant, and function body here to equal core, with one named
// substitution in Cutoff (schedule.DefaultReconcileInterval reads the
// local DefaultReconcileInterval). A pin refresh therefore fails the
// test until the mirror moves in the same change.
//
// The mirror is now the differential oracle, not wired, removed in the
// follow-up. Core ships the reader (coreserve v0.3.0
// NewCollectorFailureReader), and since eshu-hq/eshu-api#322 PR 1 both
// lanes serve through it (internal/failureread); only the unwired
// internal/adminread oracle readers import this package.
// vocabulary_differential_test.go requires the mirror to equal the real
// reader's bounding over every kind and class (see
// docs/decisions/admin-p0-census.md, #322 block).
//
// The package is a stdlib-only leaf: it reads no store and logs nothing.
// Its outputs are bounded tokens, so a raw persisted class or operation
// never leaves it.
package terminalfailure
