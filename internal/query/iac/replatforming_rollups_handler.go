// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"fmt"
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"

	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// ReplatformingRollupsCapability is the provider-neutral capability for bounded
// replatforming drift and readiness rollups aggregated by account, environment,
// and service. Lightweight local runtime cannot materialize the reducer-owned
// drift and IaC evidence the rollup needs, so that profile returns
// unsupported_capability rather than a downgraded answer.
const ReplatformingRollupsCapability = "replatforming.rollups.readiness"

// Fixed bodies for a failed rollup findings read. The store error is recorded
// on the request span, never written to the client (#7674).
const (
	replatformingRollupsCountFailedMessage = "count replatforming rollup findings failed"
	replatformingRollupsListFailedMessage  = "list replatforming rollup findings failed"
	// replatformingRollupsMaxScan bounds the total findings scanned across
	// pages when assembling account/environment/service rollups so a single
	// request aggregates all matching rows without unbounded memory growth.
	replatformingRollupsMaxScan = 10000
)

func (h *Handler) handleReplatformingRollups(w http.ResponseWriter, r *http.Request) {
	r, span := startQueryHandlerSpan(
		r,
		telemetry.SpanQueryReplatformingRollups,
		"POST /api/v0/replatforming/rollups",
		ReplatformingRollupsCapability,
	)
	defer span.End()

	if querycontract.CapabilityUnsupported(h.profile(), ReplatformingRollupsCapability) {
		querycontract.WriteContractError(
			w,
			r,
			http.StatusNotImplemented,
			"replatforming rollups require reducer-materialized AWS runtime drift and IaC findings",
			querycontract.ErrorCodeUnsupportedCapability,
			ReplatformingRollupsCapability,
			h.profile(),
			querycontract.RequiredProfile(ReplatformingRollupsCapability),
		)
		return
	}

	var req managementRequest
	if err := querycontract.ReadJSONPositiveLimit(r, &req); err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	filter, err := normalizeIaCManagementRequest(req)
	if err != nil {
		querycontract.WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	filter = bindIaCManagementFilterAccess(r.Context(), filter)
	if h == nil || h.Management == nil {
		querycontract.WriteError(w, http.StatusServiceUnavailable, "IaC management store is required for replatforming rollups")
		return
	}

	totalFindings, err := h.Management.CountUnmanagedCloudResources(r.Context(), filter)
	if err != nil {
		writeIaCReadFailure(w, r, err, ReplatformingRollupsCapability, replatformingRollupsCountFailedMessage)
		return
	}
	rawTotal := totalFindings
	scanCap := replatformingRollupsMaxScan
	initCap := min(max(totalFindings, 0), scanCap)
	findings := make([]ManagementFindingRow, 0, initCap)
	pageFilter := filter
	pageFilter.Limit = managementMaxLimit
	pageFilter.Offset = 0
	ceilingExceeded := false
	for {
		page, listErr := h.Management.ListUnmanagedCloudResources(r.Context(), pageFilter)
		if listErr != nil {
			writeIaCReadFailure(w, r, listErr, ReplatformingRollupsCapability, replatformingRollupsListFailedMessage)
			return
		}
		if len(page) == 0 {
			break
		}
		remaining := scanCap - len(findings)
		if remaining <= 0 {
			ceilingExceeded = true
			break
		}
		fullPage := len(page) >= pageFilter.Limit
		if len(page) > remaining {
			page = page[:remaining]
			ceilingExceeded = true
		}
		findings = append(findings, page...)
		if len(findings) >= scanCap {
			if fullPage && rawTotal < scanCap {
				ceilingExceeded = true
			}
			break
		}
		if !fullPage {
			break
		}
		pageFilter.Offset += len(page)
	}
	if len(findings) > totalFindings {
		totalFindings = len(findings)
	}
	findings = normalizeIaCManagementFindingsSafety(findings)
	rollups := buildReplatformingRollups(findings, filter)

	truncated := len(findings) < totalFindings || ceilingExceeded
	effectiveLimit := filter.Limit
	if len(findings) > effectiveLimit {
		effectiveLimit = len(findings)
	}
	// Rollups always aggregate from offset 0 up to the scan ceiling, so
	// truncated responses withhold next_offset/next_args rather than
	// advertising a continuation that would restart from 0.
	var pageMeta pagination.Metadata
	if ceilingExceeded && rawTotal < len(findings) {
		pageMeta = pagination.OffsetLowerBound(len(findings), effectiveLimit, 0, truncated, "")
	} else {
		pageMeta = pagination.OffsetExact(len(findings), effectiveLimit, 0, totalFindings, truncated, "")
	}
	pageMeta.NextArgs = nil
	querycontract.WriteSuccess(w, r, http.StatusOK, map[string]any{
		"scope_id":      filter.ScopeID,
		"account_id":    filter.AccountID,
		"region":        filter.Region,
		"finding_kinds": filter.FindingKinds,
		"story":         replatformingRollupsStory(filter, rollups, len(findings), totalFindings),
		"dimensions": map[string]any{
			"account":     rollups.Account,
			"environment": rollups.Environment,
			"service":     rollups.Service,
		},
		"source_state_totals":   rollups.TotalStates,
		"readiness_totals":      rollups.Readiness,
		"rollup_findings_count": len(findings),
		"total_findings_count":  totalFindings,
		"limit":                 effectiveLimit,
		"offset":                0,
		"truncated":             truncated,
		"next_offset":           nil,
		"pagination":            pageMeta,
		"truth_basis":           "materialized_reducer_rows",
		"analysis_status":       "replatforming_rollups",
		"recommended_next_checks": []string{
			"drill into the ambiguous and unattributed buckets before promoting any owner",
			"resolve stale, unavailable, and unknown source states before reporting readiness as clean",
			"review the refused readiness count; refused items must not drive Terraform import automation",
		},
		"limitations": []string{
			"aggregates active AWS runtime drift reducer facts matching the requested scope up to the scan ceiling",
			"source states are preserved per item; unsupported, stale, and unavailable are never folded into clean",
			"ambiguous or missing service and environment attribution is counted under explicit buckets, never guessed",
			"when truncated is true, narrow the scope or region to aggregate all matching findings",
		},
	}, querycontract.BuildTruthEnvelope(
		h.profile(),
		ReplatformingRollupsCapability,
		querycontract.TruthBasisSemanticFacts,
		"aggregated from reducer-materialized AWS runtime drift and IaC findings; per-item source state and readiness preserved",
	))
}

func replatformingRollupsStory(
	filter ManagementFilter,
	rollups replatformingRollupResult,
	returned int,
	total int,
) string {
	scope := firstNonEmpty(filter.ScopeID, filter.AccountID)
	if scope == "" {
		scope = "requested AWS scope"
	}
	return fmt.Sprintf(
		"%d active AWS replatforming findings matched %s; %d in this rollup across %d accounts, %d environments, and %d services "+
			"(%d import-ready, %d need review, %d refused).",
		total,
		scope,
		returned,
		len(rollups.Account),
		len(rollups.Environment),
		len(rollups.Service),
		rollups.Readiness.ImportReady,
		rollups.Readiness.NeedsReview,
		rollups.Readiness.Refused,
	)
}
