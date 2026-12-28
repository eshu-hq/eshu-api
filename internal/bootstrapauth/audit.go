// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package bootstrapauth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"log/slog"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"

	"github.com/eshu-hq/eshu-api/internal/auth"
	auditstore "github.com/eshu-hq/eshu-api/internal/pgstore/audit"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// GovernanceAuditAppender records validation-safe governance audit events.
// It carries the same single-method set as the declarative reconciler's
// AuditAppender, so one store serves both startup stages.
type GovernanceAuditAppender interface {
	Append(context.Context, []governanceaudit.Event) error
}

// GovernanceAuditStore builds the Postgres governance audit appender used
// during bootstrap seeding and declarative provider reconciliation. A nil
// rawDB returns nil, disabling audit recording without failing startup.
func GovernanceAuditStore(
	rawDB *sql.DB,
	instruments *telemetry.Instruments,
	logger *slog.Logger,
) GovernanceAuditAppender {
	if rawDB == nil {
		return nil
	}
	return auditstore.NewGovernanceAuditStore(
		auth.InstrumentedDB(rawDB, instruments, "governance_audit"),
	).WithLogger(logger)
}

// IdentityHash returns the deterministic sha256-prefixed digest of a trimmed
// non-empty identity value, or empty string for blank input. It is
// byte-identical to the hash the Admin API write path and the login grant
// resolvers use, so seeded and declarative rows dedupe and resolve grants
// under the same hashes as admin-created rows.
func IdentityHash(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:])
}
