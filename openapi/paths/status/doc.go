// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package status holds the ported OpenAPI path fragments for the
// D6 phase-2 extra-port Status legs: GET /api/v0/status/operations
// (Operations, a whole-file byte-identical port) and GET
// /api/v0/status/index plus GET /api/v0/index-status (StatusExtraReads,
// a line-verbatim subset of the pinned core routes file); the
// admin-retirement family: POST /api/v0/admin/repository-retirements
// (RepositoryRetirement); the terminal-failure family: the
// acknowledgement POST and its two query POSTs under
// /api/v0/admin/collector-failures/...
// (CollectorTerminalFailureAcknowledgement); and the admin-recovery
// family: the replay, reopen, refinalize, and recover-generations
// POSTs whose path keys are unique to the tier C-c2 lane
// (AdminRecovery, a line-verbatim subset of the pinned core file);
// and the operator admin read family: the six query POSTs whose path
// keys are unique to the D3 lane (AdminReads, a line-verbatim subset
// of the same pinned core file); and the admin-four family: the
// backfill, dead-letter, reindex, and skip POSTs whose path keys are
// unique to the D7 tier-C clone lane (AdminD7, the four core entries
// plus the schema constants they splice, proven equal to the evaluated
// pinned core files by TestSpec_D7FragmentMatchesPinnedCore); and the
// retire-unclaimed family: POST
// /api/v0/admin/workflow-retire-unclaimed (WorkflowRetireUnclaimed, a
// whole-file byte-identical port).
//
// Each file holds exactly one exported string constant (admin_d7.go and
// collector_extraction_readiness.go also hold unexported schema
// constants their fragment splices). This package imports nothing;
// openapi/spec.go imports this package, never the other way around.
// Each fragment file is a byte-identical port, a line-verbatim subset
// of the pinned core source (see scripts/check-parity.sh), or, for
// AdminD7, a byte-equal copy of the evaluated core entries proven by a
// Go test over the pinned copies; keep fragments in lockstep with their
// handlers and contracts/retirement-admission.md,
// contracts/terminal-failure-admission.md,
// contracts/recovery-admission.md, contracts/d7-admin-four.md, and
// contracts/retire-unclaimed-admission.md.
package status
