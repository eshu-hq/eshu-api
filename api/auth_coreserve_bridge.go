// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"time"

	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/authhttp"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
)

// Wave 2 transition bridge (deleted in Wave 4 once coreserve is removed):
// converts local authhttp/queryauth/governanceaudit values into coreserve
// equivalents so remaining Wave 3 coreserve query routes share the single
// local auth chain and per-request unifiedAuthMemo without extra DB/network
// resolutions.

func toCoreServeAuthContext(a queryauth.AuthContext) coreserve.AuthContext {
	return coreserve.AuthContext{
		Mode:                         coreserve.AuthMode(a.Mode),
		TenantID:                     a.TenantID,
		WorkspaceID:                  a.WorkspaceID,
		SubjectClass:                 a.SubjectClass,
		SubjectIDHash:                a.SubjectIDHash,
		PolicyRevisionHash:           a.PolicyRevisionHash,
		RoleIDs:                      a.RoleIDs,
		PermissionCatalogEnforced:    a.PermissionCatalogEnforced,
		AllowedPermissionFeatures:    a.AllowedPermissionFeatures,
		AllowedPermissionDataClasses: a.AllowedPermissionDataClasses,
		AllScopes:                    a.AllScopes,
		AllowedScopeIDs:              a.AllowedScopeIDs,
		AllowedRepositoryIDs:         a.AllowedRepositoryIDs,
		ExternalProviderConfigID:     a.ExternalProviderConfigID,
	}
}

func fromCoreServeAuthContext(a coreserve.AuthContext) queryauth.AuthContext {
	return queryauth.AuthContext{
		Mode:                         queryauth.AuthMode(a.Mode),
		TenantID:                     a.TenantID,
		WorkspaceID:                  a.WorkspaceID,
		SubjectClass:                 a.SubjectClass,
		SubjectIDHash:                a.SubjectIDHash,
		PolicyRevisionHash:           a.PolicyRevisionHash,
		RoleIDs:                      a.RoleIDs,
		PermissionCatalogEnforced:    a.PermissionCatalogEnforced,
		AllowedPermissionFeatures:    a.AllowedPermissionFeatures,
		AllowedPermissionDataClasses: a.AllowedPermissionDataClasses,
		AllScopes:                    a.AllScopes,
		AllowedScopeIDs:              a.AllowedScopeIDs,
		AllowedRepositoryIDs:         a.AllowedRepositoryIDs,
		ExternalProviderConfigID:     a.ExternalProviderConfigID,
	}
}

func toLocalGovernanceAuditEvent(e coreserve.GovernanceAuditEvent) governanceaudit.Event {
	return governanceaudit.Event{
		Type:               governanceaudit.EventType(e.Type),
		ActorClass:         governanceaudit.ActorClass(e.ActorClass),
		ActorIDHash:        e.ActorIDHash,
		ServicePrincipalID: e.ServicePrincipalID,
		ScopeClass:         governanceaudit.ScopeClass(e.ScopeClass),
		ScopeIDHash:        e.ScopeIDHash,
		Decision:           governanceaudit.Decision(e.Decision),
		ReasonCode:         e.ReasonCode,
		CorrelationID:      e.CorrelationID,
		PolicyRevisionHash: e.PolicyRevisionHash,
		OccurredAt:         e.OccurredAt,
		TenantID:           e.TenantID,
		WorkspaceID:        e.WorkspaceID,
	}
}

func copyCoreServeGovernanceAuditCounts[E ~struct {
	Name  string
	Count int
}](dst *[]E, src []governanceaudit.Count) {
	if src == nil {
		*dst = nil
		return
	}
	out := make([]E, len(src))
	for i, c := range src {
		out[i] = E(struct {
			Name  string
			Count int
		}{
			Name:  c.Name,
			Count: c.Count,
		})
	}
	*dst = out
}

func toCoreServeGovernanceAuditSummary(s governanceaudit.Summary) coreserve.GovernanceAuditSummary {
	out := coreserve.GovernanceAuditSummary{
		Total:          s.Total,
		Allowed:        s.Allowed,
		Denied:         s.Denied,
		Unavailable:    s.Unavailable,
		LastOccurredAt: s.LastOccurredAt,
	}
	copyCoreServeGovernanceAuditCounts(&out.EventTypeCounts, s.EventTypeCounts)
	copyCoreServeGovernanceAuditCounts(&out.DecisionCounts, s.DecisionCounts)
	copyCoreServeGovernanceAuditCounts(&out.ReasonCounts, s.ReasonCounts)
	copyCoreServeGovernanceAuditCounts(&out.ActorClassCounts, s.ActorClassCounts)
	copyCoreServeGovernanceAuditCounts(&out.ScopeClassCounts, s.ScopeClassCounts)
	return out
}

func toCoreServeGovernanceStatusConfig(c authhttp.GovernanceStatusConfig) coreserve.GovernanceStatusConfig {
	return coreserve.GovernanceStatusConfig{
		Mode:               c.Mode,
		State:              c.State,
		SourceKind:         c.SourceKind,
		PolicyRevisionHash: c.PolicyRevisionHash,
		AuthMode:           c.AuthMode,
		TokenConfigured:    c.TokenConfigured,
		TenantMode:         c.TenantMode,
		WorkspaceMode:      c.WorkspaceMode,
		EgressMode:         c.EgressMode,
		RetentionMode:      c.RetentionMode,
		RedactionState:     c.RedactionState,
		AuditState:         c.AuditState,
		ExtensionMode:      c.ExtensionMode,
		DeniedDecisions:    c.DeniedDecisions,
		PolicySectionCount: c.PolicySectionCount,
		StaleSectionCount:  c.StaleSectionCount,
		Reasons:            c.Reasons,
		AuditSummary:       toCoreServeGovernanceAuditSummary(c.AuditSummary),
	}
}

type bridgeScopedTokenResolver struct {
	inner authhttp.ScopedTokenResolver
}

func (b *bridgeScopedTokenResolver) ResolveScopedToken(ctx context.Context, cred string) (coreserve.AuthContext, bool, error) {
	authCtx, ok, err := b.inner.ResolveScopedToken(ctx, cred)
	if !ok || err != nil {
		return coreserve.AuthContext{}, ok, err
	}
	return toCoreServeAuthContext(authCtx), true, nil
}

type bridgeBrowserSessionResolver struct {
	inner authhttp.BrowserSessionResolver
}

func (b *bridgeBrowserSessionResolver) ResolveBrowserSession(ctx context.Context, sessionHash, csrfHash string, requireCSRF bool, now time.Time) (coreserve.AuthContext, bool, error) {
	authCtx, ok, err := b.inner.ResolveBrowserSession(ctx, sessionHash, csrfHash, requireCSRF, now)
	if !ok || err != nil {
		return coreserve.AuthContext{}, ok, err
	}
	return toCoreServeAuthContext(authCtx), true, nil
}

type bridgeGovernanceAuditAppender struct {
	inner authhttp.GovernanceAuditAppender
}

func (b *bridgeGovernanceAuditAppender) Append(ctx context.Context, events []coreserve.GovernanceAuditEvent) error {
	converted := make([]governanceaudit.Event, len(events))
	for i, e := range events {
		converted[i] = toLocalGovernanceAuditEvent(e)
	}
	return b.inner.Append(ctx, converted)
}

// BridgeCoreServeAuthDeps wraps local memoized authhttp middleware deps into
// coreserve.CoreServeDeps so Wave 3 coreserve routes share the single local
// per-request unifiedAuthMemo without duplicate resolver evaluations.
func BridgeCoreServeAuthDeps(local authhttp.AuthMiddlewareDeps) coreserve.CoreServeDeps {
	local = MemoizeLocalAuthDeps(local)
	deps := coreserve.CoreServeDeps{
		APIKey:                    local.APIKey,
		AuthEnforcementConfigured: local.AuthEnforcementConfigured,
		Governance:                toCoreServeGovernanceStatusConfig(local.Governance),
		CookieSecure:              coreserve.CookieSecureMode(local.CookieSecure),
	}
	if local.ScopedTokenResolver != nil {
		deps.ScopedTokenResolver = &bridgeScopedTokenResolver{inner: local.ScopedTokenResolver}
	}
	if local.BrowserSessionResolver != nil {
		deps.BrowserSessionResolver = &bridgeBrowserSessionResolver{inner: local.BrowserSessionResolver}
	}
	if local.GovernanceAudit != nil {
		deps.GovernanceAudit = &bridgeGovernanceAuditAppender{inner: local.GovernanceAudit}
	}
	return deps
}
