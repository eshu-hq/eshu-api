// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"

	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

const (
	divergenceFindingsCapability = "code_divergence.findings"
	// DivergenceFindingsDefaultLimit matches the sibling list reads: a small
	// first page, with the display-limit-plus-one probe behind it.
	DivergenceFindingsDefaultLimit = 25
	divergenceFindingsMaxLimit     = 100
	divergenceFindingsMaxOffset    = 10000
)

var errDivergenceFindingsUnavailable = errors.New("divergence findings content index is unavailable")

// DivergenceFindingsRequest is the POST /api/v0/code/divergence/findings
// body. RepoID is required and resolved against the caller's grant (an
// ungranted repo rejects with 400 before any read); Kind selects the family
// ("" reads all five: exact, renamed, drifted, wrapper_bypass, and
// convention_outlier); IncludeTests opts test-file copies back into the
// member set for the exact, renamed, and convention_outlier families. It
// has no effect on drifted: pairs touching test files are dropped at write,
// so no drifted fact ever carries a test member to resurrect.
type DivergenceFindingsRequest struct {
	RepoID       string `json:"repo_id"`
	Kind         string `json:"kind"`
	Limit        int    `json:"limit"`
	Offset       int    `json:"offset"`
	IncludeTests bool   `json:"include_tests"`
	// AllowedRepositoryIDs is never populated from the request body.
	AllowedRepositoryIDs []string `json:"-"`
}

// divergenceStore is the narrow content-store surface the findings read
// needs. ContentReader satisfies it; tests substitute a fixture fake. The
// drifted pair adds its own stats/rows pair because drifted findings read
// from reducer fact rows (keyed by writer finding id), not fingerprint
// groups.
type divergenceStore interface {
	DivergenceGroupStats(context.Context, string, codedivergence.Kind, int) ([]codedivergence.GroupStat, error)
	DivergenceMembers(context.Context, string, codedivergence.Kind, []string) (map[string][]codedivergence.Member, error)
	DivergenceMembersByEntityID(context.Context, string, []string) (map[string]codedivergence.Member, error)
	DriftedFindingStats(context.Context, string) ([]codedivergence.GroupStat, error)
	DriftedFindingRows(context.Context, string, []string) (map[string]codedivergence.DriftedRow, error)
}

func (r DivergenceFindingsRequest) validate() error {
	if strings.TrimSpace(r.RepoID) == "" {
		return fmt.Errorf("repo_id is required")
	}
	switch r.Kind {
	case "", "exact", "renamed", "drifted", "wrapper_bypass", "convention_outlier",
		string(codedivergence.KindExact), string(codedivergence.KindRenamed),
		string(codedivergence.KindDrifted), string(codedivergence.KindWrapperBypass),
		string(codedivergence.KindConventionOutlier):
	default:
		return fmt.Errorf("kind must be one of: \"\", \"exact\", \"renamed\", \"drifted\", \"wrapper_bypass\", \"convention_outlier\" (qualified \"parallel_implementation.*\" spellings accepted)")
	}
	if r.Limit < 0 {
		return fmt.Errorf("limit must be >= 1")
	}
	if r.Limit > divergenceFindingsMaxLimit {
		return fmt.Errorf("limit must be <= 100")
	}
	if r.Offset < 0 {
		return fmt.Errorf("offset must be >= 0")
	}
	if r.Offset > divergenceFindingsMaxOffset {
		return fmt.Errorf("offset must be <= 10000")
	}
	return nil
}

func (r DivergenceFindingsRequest) kinds() []codedivergence.Kind {
	switch r.Kind {
	case "exact", string(codedivergence.KindExact):
		return []codedivergence.Kind{codedivergence.KindExact}
	case "renamed", string(codedivergence.KindRenamed):
		return []codedivergence.Kind{codedivergence.KindRenamed}
	case "drifted", string(codedivergence.KindDrifted):
		return []codedivergence.Kind{codedivergence.KindDrifted}
	case "wrapper_bypass", string(codedivergence.KindWrapperBypass):
		return []codedivergence.Kind{codedivergence.KindWrapperBypass}
	case "convention_outlier", string(codedivergence.KindConventionOutlier):
		return []codedivergence.Kind{codedivergence.KindConventionOutlier}
	default:
		return []codedivergence.Kind{codedivergence.KindExact, codedivergence.KindRenamed, codedivergence.KindDrifted, codedivergence.KindWrapperBypass, codedivergence.KindConventionOutlier}
	}
}

func (r DivergenceFindingsRequest) normalizedLimit() int {
	if r.Limit <= 0 {
		return DivergenceFindingsDefaultLimit
	}
	if r.Limit > divergenceFindingsMaxLimit {
		return divergenceFindingsMaxLimit
	}
	return r.Limit
}

func (h *CodeHandler) handleDivergenceFindings(w http.ResponseWriter, r *http.Request) {
	r, span := startQueryHandlerSpan(
		r,
		telemetry.SpanQueryCodeDivergence,
		"POST /api/v0/code/divergence/findings",
		divergenceFindingsCapability,
	)
	defer span.End()

	var req DivergenceFindingsRequest
	if err := querycontract.ReadJSONPositiveLimit(r, &req); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if querycontract.CapabilityUnsupported(h.profile(), divergenceFindingsCapability) {
		WriteContractError(
			w,
			r,
			http.StatusNotImplemented,
			"code divergence findings require a supported query profile",
			ErrorCodeUnsupportedCapability,
			divergenceFindingsCapability,
			h.profile(),
			querycontract.RequiredProfile(divergenceFindingsCapability),
		)
		return
	}
	if err := req.validate(); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if !h.applyRepositorySelectorForCapability(w, r, &req.RepoID, divergenceFindingsCapability) {
		return
	}

	data, err := h.divergenceFindingsData(r.Context(), req)
	if err != nil {
		if writeCodeUnavailable(w, r, err, errDivergenceFindingsUnavailable, divergenceFindingsCapability) {
			return
		}
		writeCodeReadFailure(w, r, err, divergenceFindingsCapability, divergenceFindingsFailedMessage)
		return
	}

	basis := "resolved from bounded fingerprint equality groups"
	for _, kind := range req.kinds() {
		if kind == codedivergence.KindDrifted {
			basis = "resolved from bounded fingerprint equality groups and active drifted-pair facts"
			break
		}
	}
	for _, kind := range req.kinds() {
		if kind == codedivergence.KindWrapperBypass {
			basis += " with one-hop wrapper qualification"
			break
		}
	}
	for _, kind := range req.kinds() {
		if kind == codedivergence.KindConventionOutlier {
			basis += " with cohort-bounded outlier selection"
			break
		}
	}
	sourceBackend := "postgres_content_store"
	if data.wrapperEmitted || data.outlierEmitted {
		sourceBackend = "postgres_content_store+graph"
	}
	normLimit := req.normalizedLimit()
	nextOffset, pageMeta := buildDivergencePagination(req.Offset, normLimit, data)
	WriteSuccess(
		w,
		r,
		http.StatusOK,
		map[string]any{
			"repo_id":        req.RepoID,
			"kind":           req.Kind,
			"limit":          normLimit,
			"offset":         req.Offset,
			"findings":       data.findings,
			"count":          len(data.findings),
			"truncated":      data.truncated,
			"next_offset":    nextOffset,
			"pagination":     pageMeta,
			"suppressions":   data.suppressions,
			"source_backend": sourceBackend,
		},
		BuildTruthEnvelope(h.profile(), divergenceFindingsCapability, TruthBasisContentIndex, basis),
	)
}

type divergenceFindingsData struct {
	findings     []map[string]any
	suppressions map[string]int
	truncated    bool
	// hasMore reports whether another reachable page of findings exists past
	// the current slice (distinct from truncated, which also stays true when
	// wrapper coverage was capped on the final reachable page).
	hasMore bool
	// consumed is the post-suppression finding count emitted on this page so
	// offset and next_offset advance cleanly in surviving-finding order.
	consumed int
	// totalFound is the total surviving findings assembled (exact when
	// exactTotal is true).
	totalFound int
	exactTotal bool
	// wrapperEmitted reports a wrapper_bypass finding on the page, so the
	// response names the graph backend beside the content store.
	wrapperEmitted bool
	// outlierEmitted reports a convention_outlier finding on the page: the
	// cohort sweep is graph-driven like the wrapper track.
	outlierEmitted bool
}

// kindsContainDivergenceKind reports whether a resolved kind list selects
// one family.
func kindsContainDivergenceKind(kinds []codedivergence.Kind, kind codedivergence.Kind) bool {
	for _, candidate := range kinds {
		if candidate == kind {
			return true
		}
	}
	return false
}

func (h *CodeHandler) divergenceFindingsData(
	ctx context.Context,
	req DivergenceFindingsRequest,
) (divergenceFindingsData, error) {
	if h == nil || h.Content == nil {
		return divergenceFindingsData{}, errDivergenceFindingsUnavailable
	}
	reader, ok := h.Content.(divergenceStore)
	if !ok {
		return divergenceFindingsData{}, errDivergenceFindingsUnavailable
	}
	// Required-repo pattern (like call-graph metrics): the selector above
	// already rejected an ungranted repo_id, so the read binds repo_id
	// equality and nothing wider. A grantless scoped caller never reaches
	// here; anything else that does gets the empty page, not an error.
	_, blocked := codeContentGrantScope(ctx, req.RepoID)
	if blocked {
		return divergenceFindingsData{
			findings:     []map[string]any{},
			suppressions: map[string]int{},
		}, nil
	}
	displayLimit := req.normalizedLimit()
	// Phase one: rank every multi-member group in the repo (narrow stat
	// rows, cheap at corpus scale) and window the merged cross-kind order
	// before any member fetch, so paging is exact: score desc, finding id
	// asc, with a one-group probe past the display limit.
	kinds := req.kinds()
	wrapperRequested := kindsContainDivergenceKind(kinds, codedivergence.KindWrapperBypass)
	exactRequested := kindsContainDivergenceKind(kinds, codedivergence.KindExact)
	stats, err := codedivergence.PhaseOneStats(ctx, reader, req.RepoID, kinds, wrapperRequested, exactRequested)
	if err != nil {
		return divergenceFindingsData{}, err
	}
	ranked := codedivergence.PageStats(req.RepoID, stats, 0, len(stats))
	return h.collectDivergenceFindings(ctx, reader, req, kinds, ranked, wrapperRequested, displayLimit)
}

func buildDivergencePagination(offset, limit int, data divergenceFindingsData) (any, pagination.Metadata) {
	nextOffset := nextDivergenceOffset(offset, data.consumed, data.hasMore)
	var pageMeta pagination.Metadata
	if data.exactTotal {
		pageMeta = pagination.OffsetExact(len(data.findings), limit, offset, data.totalFound, data.hasMore, "")
	} else {
		pageMeta = pagination.OffsetLowerBound(len(data.findings), limit, offset, data.hasMore, "")
		// When the outlier/wrapper track degraded or hydration hit a cap /
		// stopped early, the true total is not proven exact even if this page
		// has no continuation cursor.
		pageMeta.TotalCountAccuracy = pagination.AccuracyLowerBound
	}
	if nextOffset == nil {
		pageMeta.NextArgs = nil
	} else if nextInt, ok := nextOffset.(int); ok {
		pageMeta.NextArgs = map[string]any{"offset": nextInt}
	}
	return nextOffset, pageMeta
}

func nextDivergenceOffset(offset, consumed int, truncated bool) any {
	if !truncated || consumed <= 0 {
		return nil
	}
	next := offset + consumed
	if next > divergenceFindingsMaxOffset {
		return nil
	}
	return next
}
