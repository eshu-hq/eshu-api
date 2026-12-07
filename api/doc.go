// Package api owns the eshu-api HTTP surface: routing, authentication
// (shared-key bearer and P5 unified local auth), v1 alias rewriting,
// v0 deprecation headers, native compute seams backed by pinned
// go/apilib and go/coreserve ports, fail-closed 503 unconfigured fallback
// when compute lanes are off or unwired, and Leaf E telemetry (/metrics
// plus structured per-request logs, see docs/telemetry.md).
//
// Zero outbound core HTTP relay exists after ADR-0002 Phase P8. Health
// and readiness probes (/health, /readyz) operate purely locally.
// internal/readclient provides bounded read-contract types retained for
// typed read contracts and unit tests.
package api
