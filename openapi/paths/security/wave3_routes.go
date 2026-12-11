// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package security

// Wave3Routes exports the Wave 3 DevSecOps cloud posture, remediation
// progress, and Trusted Advisor OpenAPI path fragments (eshu#12458/#12514,
// parent 764a2ee1976d) while keeping toxic_combinations.go byte-identical to
// its v0.9.14 pin (so unmounted sibling routes stay out of the served spec).
const Wave3Routes = securityComputePostureRoutes + securityRemediationProgressRoutes + securityTrustedAdvisorRoutes
