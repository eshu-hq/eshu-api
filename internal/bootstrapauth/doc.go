// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package bootstrapauth owns the startup authentication lifecycle eshu-api
// absorbed from cmd/core-api (Wave 1B): the first-admin bootstrap seed
// (SeedAdminBootstrap, which reconciles the built-in authorization catalog
// first), the governance audit appender wiring for seed and declarative
// provider reconciliation (GovernanceAuditStore), and the deterministic
// SHA-256 identity hash (IdentityHash) the seed and the declarative
// reconciler share with the Admin API write path.
//
// Bootstrap-mode parsing (LoadBootstrapMode), trimmed env lookup
// (EnvOrEmpty), the OTEL-instrumented DB wrapper (InstrumentedDB), and the
// bounded OIDC active-session refresh worker (OIDCSessionRefreshWorker)
// already live in internal/auth and internal/oidclogin; this package
// reuses them instead of forking a second implementation. The seed never
// runs DDL: bootstrap-data-plane in eshu remains the sole production DDL
// applier, so every write here targets tables that already exist.
package bootstrapauth
