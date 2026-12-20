// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

// SGRulesRoutes exports the verbatim sg_rules.go fragment (GET
// /api/v0/cloud/security-groups/rules, eshu#13061) for openapi.Spec.
// This dest-authored alias exists so toxic_combinations.go — the
// package's upstream-fold file, byte-pinned at an earlier core commit
// — never changes to fold a fragment its pin predates.
const SGRulesRoutes = sgRulesRoutes
