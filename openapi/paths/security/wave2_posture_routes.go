// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

// Wave2PostureRoutes exports the Wave 2 security-group posture,
// per-resource remediation (parent 527a1f832f68), and Cloudflare edge
// posture (eshu-hq/eshu-api#929) OpenAPI path fragments
// while keeping toxic_combinations.go byte-identical to its v0.9.14 pin
// (so unmounted sibling routes stay out of the served spec).
const Wave2PostureRoutes = networkGroupsRoutes + remediationResourcesRoutes + securityEdgeCloudflareRoutes
