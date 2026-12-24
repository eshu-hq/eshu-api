// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authhttp

import (
	"context"
	"strconv"
	"strings"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

// GovernanceStatusConfig carries redacted operator-visible governance readback
// settings.
type GovernanceStatusConfig struct {
	Mode               string
	State              string
	SourceKind         string
	PolicyRevisionHash string
	AuthMode           string
	TokenConfigured    bool
	TenantMode         string
	WorkspaceMode      string
	EgressMode         string
	RetentionMode      string
	RedactionState     string
	AuditState         string
	ExtensionMode      string
	DeniedDecisions    int
	PolicySectionCount int
	StaleSectionCount  int
	Reasons            []string
	AuditSummary       governanceaudit.Summary
}

// GovernanceAuditSummaryReader reads aggregate-only governance audit counts.
type GovernanceAuditSummaryReader interface {
	Summary(context.Context) (governanceaudit.Summary, error)
}

// GovernanceStatusConfigFromEnv loads safe governance readback settings from
// environment-style key/value sources. It does not read or expose policy bodies.
func GovernanceStatusConfigFromEnv(
	getenv func(string) string,
	tokenConfigured bool,
) GovernanceStatusConfig {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	return GovernanceStatusConfig{
		Mode:               strings.TrimSpace(getenv("ESHU_GOVERNANCE_MODE")),
		State:              strings.TrimSpace(getenv("ESHU_GOVERNANCE_STATE")),
		SourceKind:         strings.TrimSpace(getenv("ESHU_GOVERNANCE_SOURCE_KIND")),
		PolicyRevisionHash: strings.TrimSpace(getenv("ESHU_GOVERNANCE_POLICY_REVISION_HASH")),
		AuthMode:           strings.TrimSpace(getenv("ESHU_GOVERNANCE_AUTH_MODE")),
		TokenConfigured:    tokenConfigured,
		TenantMode:         strings.TrimSpace(getenv("ESHU_GOVERNANCE_TENANT_MODE")),
		WorkspaceMode:      strings.TrimSpace(getenv("ESHU_GOVERNANCE_WORKSPACE_MODE")),
		EgressMode:         strings.TrimSpace(getenv("ESHU_GOVERNANCE_EGRESS_MODE")),
		RetentionMode:      strings.TrimSpace(getenv("ESHU_GOVERNANCE_RETENTION_MODE")),
		RedactionState:     strings.TrimSpace(getenv("ESHU_GOVERNANCE_REDACTION_STATE")),
		AuditState:         strings.TrimSpace(getenv("ESHU_GOVERNANCE_AUDIT_STATE")),
		ExtensionMode:      strings.TrimSpace(getenv("ESHU_GOVERNANCE_EXTENSION_MODE")),
		DeniedDecisions:    intFromEnv(getenv("ESHU_GOVERNANCE_DENIED_DECISION_COUNT")),
		PolicySectionCount: intFromEnv(getenv("ESHU_GOVERNANCE_POLICY_SECTION_COUNT")),
		StaleSectionCount:  intFromEnv(getenv("ESHU_GOVERNANCE_STALE_SECTION_COUNT")),
		Reasons:            envList(getenv("ESHU_GOVERNANCE_REASONS")),
		AuditSummary: governanceaudit.Summary{
			Total:       intFromEnv(getenv("ESHU_GOVERNANCE_AUDIT_EVENT_COUNT")),
			Denied:      intFromEnv(getenv("ESHU_GOVERNANCE_AUDIT_DENIED_DECISION_COUNT")),
			Unavailable: intFromEnv(getenv("ESHU_GOVERNANCE_AUDIT_UNAVAILABLE_DECISION_COUNT")),
		},
	}
}

func intFromEnv(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func envList(raw string) []string {
	fields := strings.Split(raw, ",")
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if value := strings.TrimSpace(field); value != "" {
			out = append(out, value)
		}
	}
	return out
}
