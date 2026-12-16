// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

// Wave2TriageRoutes exports the Wave 2 security findings coverage and bounded
// CloudTrail activity OpenAPI path fragments (parent 41a6b4128aeb, eshu#12851
// and eshu#12858) while keeping toxic_combinations.go byte-identical to its
// v0.9.14 pin (so unmounted sibling routes stay out of the served spec).
const Wave2TriageRoutes = securityFindingsCoverageRoutes + securityCloudTrailActivityRoutes
