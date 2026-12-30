// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package iac

import (
	"context"
	"fmt"
	"net/http"

	postgres "github.com/eshu-hq/eshu-api/internal/pgstore/drift"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"

	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// replatformingRollupBatchReader is an optional extension of ManagementStore
// that reads up to limit active findings from offset 0 inside one MVCC
// statement snapshot without altering the frozen ManagementStore /
// IaCReadAdmission v0 method set.
type replatformingRollupBatchReader interface {
	ListUnmanagedCloudResourcesUpTo(ctx context.Context, filter ManagementFilter, limit int) ([]ManagementFindingRow, error)
}

// ListUnmanagedCloudResourcesUpTo returns up to limit active reducer findings
// from offset 0 in a single Postgres statement snapshot so replatforming
// rollups avoid multi-page OFFSET scan amplification and non-atomic cross-page
// reads.
func (s *PostgresIaCManagementStore) ListUnmanagedCloudResourcesUpTo(
	ctx context.Context,
	filter ManagementFilter,
	limit int,
) ([]ManagementFindingRow, error) {
	if s == nil {
		return nil, nil
	}
	rows, err := s.store.ListActiveFindingsUpTo(ctx, postgres.AWSCloudRuntimeDriftFindingFilter{
		ScopeID:         filter.ScopeID,
		AccountID:       filter.AccountID,
		Region:          filter.Region,
		ARN:             filter.ARN,
		FindingKinds:    filter.FindingKinds,
		Scoped:          filter.Scoped,
		AllowedScopeIDs: filter.AllowedScopeIDs,
	}, limit)
	if err != nil {
		return nil, err
	}
	findings := make([]ManagementFindingRow, 0, len(rows))
	for _, row := range rows {
		findings = append(findings, AWSRuntimeDriftRowToManagement(row))
	}
	return findings, nil
}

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
	findings, ceilingExceeded, singleSnapshot, listErr := h.loadReplatformingRollupFindings(r.Context(), filter, rawTotal, scanCap)
	if listErr != nil {
		writeIaCReadFailure(w, r, listErr, ReplatformingRollupsCapability, replatformingRollupsListFailedMessage)
		return
	}
	if singleSnapshot && !ceilingExceeded {
		// When the single-snapshot LIMIT scanCap+1 read returns <= scanCap rows,
		// it observed the complete active set under one MVCC snapshot; treat its
		// count as authoritative so concurrent deletes after COUNT(*) cannot
		// produce false truncated=true / has_more=true.
		totalFindings = len(findings)
	} else {
		if len(findings) > totalFindings {
			totalFindings = len(findings)
		}
		if ceilingExceeded && totalFindings <= len(findings) {
			totalFindings = len(findings) + 1
		}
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
	// advertising a continuation that would restart from 0. Whenever the scan
	// ceiling is exceeded, total_count_accuracy stays lower_bound because the
	// snapshot observed at least scanCap+1 rows and cannot prove an exact total
	// against a separate COUNT(*).
	var pageMeta pagination.Metadata
	if ceilingExceeded {
		pageMeta = pagination.OffsetLowerBound(len(findings), effectiveLimit, 0, truncated, "").WithMinTotalCount(totalFindings)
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

func (h *Handler) loadReplatformingRollupFindings(
	ctx context.Context,
	filter ManagementFilter,
	rawTotal int,
	scanCap int,
) ([]ManagementFindingRow, bool, bool, error) {
	if batchReader, ok := h.Management.(replatformingRollupBatchReader); ok {
		rows, err := batchReader.ListUnmanagedCloudResourcesUpTo(ctx, filter, scanCap+1)
		if err != nil {
			return nil, false, true, err
		}
		if len(rows) > scanCap {
			return rows[:scanCap], true, true, nil
		}
		return rows, false, true, nil
	}

	initCap := min(max(rawTotal, 0), scanCap)
	findings := make([]ManagementFindingRow, 0, initCap)
	pageFilter := filter
	pageFilter.Limit = managementMaxLimit
	pageFilter.Offset = 0
	ceilingExceeded := false
	for {
		page, err := h.Management.ListUnmanagedCloudResources(ctx, pageFilter)
		if err != nil {
			return nil, false, false, err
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
			if !ceilingExceeded && fullPage {
				probeFilter := filter
				probeFilter.Limit = 1
				probeFilter.Offset = scanCap
				probe, probeErr := h.Management.ListUnmanagedCloudResources(ctx, probeFilter)
				if probeErr != nil {
					return nil, false, false, probeErr
				}
				if len(probe) > 0 {
					ceilingExceeded = true
				}
			}
			break
		}
		if !fullPage {
			break
		}
		pageFilter.Offset += len(page)
	}
	return findings, ceilingExceeded, false, nil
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
