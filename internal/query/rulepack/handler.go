// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
)

// Handler serves the read-only rule-pack registry and shadow-plan diff routes.
type Handler struct {
	Store       Store
	Profile     querycontract.QueryProfile
	Logger      *slog.Logger
	Instruments *telemetry.Instruments
}

// Mount registers the rule-pack routes on mux.
func (h *Handler) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/v0/rule-packs", h.list)
	mux.HandleFunc("GET /api/v0/rule-packs/{name}", h.detail)
	mux.HandleFunc("POST /api/v0/rule-packs/diff", h.diff)
}

func (h *Handler) profile() querycontract.QueryProfile {
	if h == nil || h.Profile == "" {
		return querycontract.ProfileProduction
	}
	return querycontract.NormalizeQueryProfile(string(h.Profile))
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if querycontract.CapabilityUnsupported(h.profile(), ListCapability) {
		querycontract.WriteContractError(
			w, r, http.StatusNotImplemented,
			"rule-pack registry listing requires an authoritative Postgres store",
			"unsupported_capability", ListCapability,
			h.profile(), querycontract.RequiredProfile(ListCapability),
		)
		return
	}
	if h == nil || h.Store == nil {
		querycontract.WriteContractError(
			w, r, http.StatusServiceUnavailable,
			"rule-pack registry store is not configured",
			"backend_unavailable", ListCapability,
			h.profile(), querycontract.RequiredProfile(ListCapability),
		)
		return
	}

	filter, ok := h.parseListFilter(w, r)
	if !ok {
		return
	}

	rows, total, err := h.Store.ListRulePacks(r.Context(), filter)
	if err != nil {
		h.writeStoreFailure(w, r, err, ListCapability, "rule-pack registry read failed")
		return
	}

	summaries := make([]RulePackSummary, 0, len(rows))
	for _, row := range rows {
		summaries = append(summaries, summaryFromRegistryRow(r.Context(), h.Logger, row))
	}
	truncated := filter.Offset+len(summaries) < total
	var nextOffset *int
	if truncated && len(summaries) > 0 {
		n := filter.Offset + len(summaries)
		nextOffset = &n
	}
	resp := RulePackListResponse{
		RulePacks:  summaries,
		Count:      len(summaries),
		TotalCount: total,
		Limit:      filter.Limit,
		Offset:     filter.Offset,
		Truncated:  truncated,
		NextOffset: nextOffset,
		Pagination: pagination.OffsetExact(len(summaries), filter.Limit, filter.Offset, total, truncated, ""),
	}
	querycontract.WriteSuccess(w, r, http.StatusOK, resp, querycontract.BuildTruthEnvelope(
		h.profile(), ListCapability, querycontract.TruthBasisRuntimeState, listTruthReason,
	))
}

func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	if querycontract.CapabilityUnsupported(h.profile(), DetailCapability) {
		querycontract.WriteContractError(
			w, r, http.StatusNotImplemented,
			"rule-pack detail requires an authoritative Postgres store",
			"unsupported_capability", DetailCapability,
			h.profile(), querycontract.RequiredProfile(DetailCapability),
		)
		return
	}
	if h == nil || h.Store == nil {
		querycontract.WriteContractError(
			w, r, http.StatusServiceUnavailable,
			"rule-pack registry store is not configured",
			"backend_unavailable", DetailCapability,
			h.profile(), querycontract.RequiredProfile(DetailCapability),
		)
		return
	}

	name := strings.TrimSpace(r.PathValue("name"))
	if name == "" || len(name) > MaxNameBytes {
		querycontract.WriteContractError(
			w, r, http.StatusBadRequest,
			"rule-pack name is required and must be at most 256 bytes",
			"invalid_argument", DetailCapability,
			h.profile(), h.profile(),
		)
		return
	}

	row, found, err := h.Store.GetRulePack(r.Context(), name)
	if err != nil {
		h.writeStoreFailure(w, r, err, DetailCapability, "rule-pack detail read failed")
		return
	}
	if !found {
		querycontract.WriteContractError(
			w, r, http.StatusNotFound,
			"rule pack not found",
			"not_found", DetailCapability,
			h.profile(), h.profile(),
		)
		return
	}

	access := querycontract.RepositoryAccessFilterFromContext(r.Context())
	counts, err := h.Store.DecisionCountsByDomain(r.Context(), row.Domain, access)
	if err != nil {
		if h.Logger != nil {
			h.Logger.WarnContext(r.Context(), "rule-pack decision counts read failed",
				slog.String("rule_pack", row.Name),
				slog.String("domain", row.Domain),
				slog.String("error", err.Error()))
		}
		counts = map[string]int{}
	}
	if counts == nil {
		counts = map[string]int{}
	}

	resp := detailFromRegistryRow(r.Context(), h.Logger, row, counts)
	querycontract.WriteSuccess(w, r, http.StatusOK, resp, querycontract.BuildTruthEnvelope(
		h.profile(), DetailCapability, querycontract.TruthBasisRuntimeState, detailTruthReason,
	))
}

func (h *Handler) parseListFilter(w http.ResponseWriter, r *http.Request) (ListFilter, bool) {
	badReq := func(msg string) (ListFilter, bool) {
		querycontract.WriteContractError(
			w, r, http.StatusBadRequest,
			msg,
			"invalid_argument", ListCapability,
			h.profile(), h.profile(),
		)
		return ListFilter{}, false
	}

	limit := DefaultLimit
	if raw := strings.TrimSpace(querycontract.QueryParam(r, "limit")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > MaxLimit {
			return badReq(fmt.Sprintf("limit must be between 1 and %d", MaxLimit))
		}
		limit = v
	}

	offset := 0
	if raw := strings.TrimSpace(querycontract.QueryParam(r, "offset")); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			return badReq("offset must be >= 0")
		}
		offset = v
	}

	source := strings.ToLower(strings.TrimSpace(querycontract.QueryParam(r, "source")))
	if len(source) > MaxFilterBytes {
		return badReq("source must be at most 256 bytes")
	}
	switch source {
	case "", "embedded", "external":
	case "bundled":
		source = "embedded"
	default:
		return badReq("source must be one of embedded, bundled, or external")
	}

	domain := strings.TrimSpace(querycontract.QueryParam(r, "domain"))
	if len(domain) > MaxFilterBytes {
		return badReq("domain must be at most 256 bytes")
	}

	status := strings.ToLower(strings.TrimSpace(querycontract.QueryParam(r, "status")))
	if len(status) > MaxFilterBytes {
		return badReq("status must be at most 256 bytes")
	}
	switch status {
	case "", "active", "retired":
	case "decommissioned":
		status = "retired"
	default:
		return badReq("status must be one of active, retired, or decommissioned")
	}

	return ListFilter{
		Source: source,
		Domain: domain,
		Status: status,
		Limit:  limit,
		Offset: offset,
	}, true
}

func (h *Handler) writeStoreFailure(w http.ResponseWriter, r *http.Request, err error, capability, message string) {
	if h.Logger != nil {
		h.Logger.ErrorContext(r.Context(), message, slog.String("capability", capability), slog.String("error", err.Error()))
	}
	w.Header().Set("Retry-After", "1")
	querycontract.WriteContractError(
		w, r, http.StatusServiceUnavailable,
		message,
		"backend_unavailable", capability,
		h.profile(), querycontract.RequiredProfile(capability),
	)
}

func summaryFromRegistryRow(ctx context.Context, logger *slog.Logger, row RegistryRow) RulePackSummary {
	meta := decodePackMetadata(ctx, logger, row.Name, row.PackMetadata)
	return RulePackSummary{
		Name:             row.Name,
		Domain:           row.Domain,
		Source:           row.Source,
		Version:          row.Version,
		PackDigest:       row.PackDigest,
		EvidenceSource:   row.EvidenceSource,
		WorkerLane:       row.WorkerLane,
		ProvenancePrefix: row.ProvenancePrefix,
		GrantedOutputs:   decodeGrantedOutputs(ctx, logger, row.Name, row.GrantedOutputs),
		Status:           row.Status,
		Description:      meta.Description,
		RegisteredAt:     formatNullableTime(row.RegisteredAt),
		UpdatedAt:        formatNullableTime(row.UpdatedAt),
		RetiredAt:        formatNullableTime(row.RetiredAt),
	}
}

func detailFromRegistryRow(ctx context.Context, logger *slog.Logger, row RegistryRow, decisionCounts map[string]int) RulePackDetailResponse {
	granted := decodeGrantedOutputs(ctx, logger, row.Name, row.GrantedOutputs)
	meta := decodePackMetadata(ctx, logger, row.Name, row.PackMetadata)
	registered := formatNullableTime(row.RegisteredAt)
	inputs := make([]any, 0, min(len(meta.Inputs), DetailMaxListItems))
	for i := 0; i < len(meta.Inputs) && i < DetailMaxListItems; i++ {
		inputs = append(inputs, meta.Inputs[i])
	}
	rules := make([]any, 0, min(len(meta.Rules), DetailMaxListItems))
	for i := 0; i < len(meta.Rules) && i < DetailMaxListItems; i++ {
		rules = append(rules, meta.Rules[i])
	}
	return RulePackDetailResponse{
		Name:             row.Name,
		Domain:           row.Domain,
		Source:           row.Source,
		Version:          row.Version,
		PackDigest:       row.PackDigest,
		EvidenceSource:   row.EvidenceSource,
		WorkerLane:       row.WorkerLane,
		ProvenancePrefix: row.ProvenancePrefix,
		GrantedOutputs:   granted,
		Status:           row.Status,
		Description:      meta.Description,
		CreatedAt:        registered,
		RegisteredAt:     registered,
		UpdatedAt:        formatNullableTime(row.UpdatedAt),
		RetiredAt:        formatNullableTime(row.RetiredAt),
		ReadinessPhase:   meta.ReadinessPhase,
		RuleCount:        len(meta.Rules),
		Grants:           granted,
		Inputs:           inputs,
		Rules:            rules,
		DecisionCounts:   decisionCounts,
	}
}

func decodePackMetadata(ctx context.Context, logger *slog.Logger, packName string, raw []byte) PackMetadata {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return PackMetadata{}
	}
	var meta PackMetadata
	if err := json.Unmarshal([]byte(trimmed), &meta); err != nil {
		if logger != nil {
			logger.WarnContext(ctx, "rule-pack pack_metadata JSON decode failed",
				slog.String("rule_pack", packName),
				slog.String("error", err.Error()))
		}
		return PackMetadata{}
	}
	meta.Description = strings.TrimSpace(meta.Description)
	meta.ReadinessPhase = strings.TrimSpace(meta.ReadinessPhase)
	return meta
}

func decodeGrantedOutputs(ctx context.Context, logger *slog.Logger, packName string, raw []byte) any {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return map[string]any{}
	}
	var decoded any
	if err := json.Unmarshal([]byte(trimmed), &decoded); err != nil {
		if logger != nil {
			logger.WarnContext(ctx, "rule-pack granted_outputs JSON decode failed",
				slog.String("rule_pack", packName),
				slog.String("error", err.Error()))
		}
		return map[string]any{}
	}
	if decoded == nil {
		return map[string]any{}
	}
	return decoded
}

func formatNullableTime(t *time.Time) *string {
	if t == nil || t.IsZero() {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}
