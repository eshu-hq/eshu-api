// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package api owns the eshu-api HTTP surface: routing, authentication
// (shared-key bearer and P5 unified local auth), v1 alias rewriting,
// v0 deprecation headers, native compute seams backed by pinned
// go/apilib and go/coreserve ports, fail-closed 503 unconfigured fallback
// when compute lanes are off or unwired, and Leaf E telemetry (/metrics
// plus structured per-request logs, see docs/reference/telemetry.md).
//
// Zero outbound core HTTP relay exists after ADR-0002 Phase P8. Health
// and readiness probes (/health, /healthz, /readyz) operate purely
// locally and stay outside the otelhttp server instrumentation.
package api
