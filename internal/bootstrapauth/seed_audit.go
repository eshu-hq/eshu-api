// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package bootstrapauth

import (
	"context"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"

	"github.com/eshu-hq/eshu-api/internal/auth"
	pgstatus "github.com/eshu-hq/eshu-api/internal/pgstore/auth"
)

// Bootstrap audit reason codes (bounded, lowercase snake_case, <=64 chars).
const (
	auditReasonModeGenerated  = "bootstrap_mode_generated"
	auditReasonModeSeededEnv  = "bootstrap_mode_seeded_env"
	auditReasonModeSSOOnly    = "bootstrap_mode_sso_only"
	auditReasonModeDisabled   = "bootstrap_mode_disabled"
	auditReasonModeSealed     = "bootstrap_mode_sealed_existing"
	auditReasonModeError      = "bootstrap_mode_error"
	auditReasonGenerated      = "bootstrap_credential_generated"
	auditReasonGenerateFailed = "bootstrap_credential_generation_failed"
)

// auditModeChoice records the effective boot-decision outcome exactly once
// per seed call. Best-effort: never fails the primary operation on an
// audit-append error.
func auditModeChoice(
	ctx context.Context,
	appender GovernanceAuditAppender,
	outcome string,
) {
	if appender == nil {
		return
	}
	reason, decision := modeAuditReason(outcome)
	_ = appender.Append(ctx, []governanceaudit.Event{{
		Type:        governanceaudit.EventTypeBootstrap,
		ActorClass:  governanceaudit.ActorClassSystem,
		ScopeClass:  governanceaudit.ScopeClassAdmin,
		Decision:    decision,
		ReasonCode:  reason,
		OccurredAt:  time.Now().UTC(),
		TenantID:    pgstatus.BootstrapAdminTenantID,
		WorkspaceID: pgstatus.BootstrapAdminWorkspaceID,
	}})
}

// auditCredentialGenerated records the credential-generation attempt inside
// ESHU_AUTH_BOOTSTRAP_MODE=generated. keyID is safe to record; never the
// plaintext credential.
func auditCredentialGenerated(
	ctx context.Context,
	appender GovernanceAuditAppender,
	keyID string,
	genErr error,
) {
	if appender == nil {
		return
	}
	reason := auditReasonGenerated
	decision := governanceaudit.DecisionAllowed
	correlationID := ""
	if genErr != nil {
		reason = auditReasonGenerateFailed
		decision = governanceaudit.DecisionDenied
	} else if keyID != "" {
		correlationID = "key:" + strings.ToLower(strings.TrimSpace(keyID))
	}
	_ = appender.Append(ctx, []governanceaudit.Event{{
		Type:          governanceaudit.EventTypeBootstrap,
		ActorClass:    governanceaudit.ActorClassSystem,
		ScopeClass:    governanceaudit.ScopeClassAdmin,
		Decision:      decision,
		ReasonCode:    reason,
		CorrelationID: correlationID,
		OccurredAt:    time.Now().UTC(),
		TenantID:      pgstatus.BootstrapAdminTenantID,
		WorkspaceID:   pgstatus.BootstrapAdminWorkspaceID,
	}})
}

func modeAuditReason(outcome string) (reason string, decision governanceaudit.Decision) {
	switch outcome {
	case "generated":
		return auditReasonGenerated, governanceaudit.DecisionAllowed
	case "seeded_env":
		return auditReasonModeSeededEnv, governanceaudit.DecisionAllowed
	case "skipped_" + auth.BootstrapModeSSOOnly:
		return auditReasonModeSSOOnly, governanceaudit.DecisionAllowed
	case "skipped_" + auth.BootstrapModeDisabled:
		return auditReasonModeDisabled, governanceaudit.DecisionAllowed
	case "sealed_existing":
		return auditReasonModeSealed, governanceaudit.DecisionAllowed
	default:
		return auditReasonModeError, governanceaudit.DecisionUnavailable
	}
}
