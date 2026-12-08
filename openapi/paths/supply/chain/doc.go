// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package chain holds the ported OpenAPI path fragments for the
// supply-chain family: advisory catalog/evidence, container images,
// impact findings/explain/aggregates (with shared runtime_context and
// readiness_envelope schema fragments), SBOM attestations, security
// alerts, vulnerability scanner contract, and the operator suppression
// upsert POST under /api/v0/supply-chain/impact/suppressions
// (SuppressionMutation, the single bounded SuppressionAdmission
// survivor row).
//
// Each path file holds its exported string constant (readiness_envelope.go
// holds the unexported supplyChainReadinessEnvelope shared by
// ImpactFindings). This package imports nothing; openapi/spec.go imports
// this package, never the other way around. Each fragment file is a
// whole-file byte-identical port or a line-verbatim subset port of the
// pinned core source (see scripts/check-parity.sh); keep it in lockstep
// with the handlers and contracts/.
package chain
