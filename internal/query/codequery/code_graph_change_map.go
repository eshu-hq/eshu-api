// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"

	cg "github.com/eshu-hq/eshu-api/internal/query/codequery/codegraph"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/tracing"
	"github.com/eshu-hq/eshu-api/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

const (
	detectChangesRoute      = "POST /api/v0/code/detect-changes"
	repoMapRoute            = "POST /api/v0/code/repo-map"
	detectChangesCapability = "codegraph.detect_changes"
	repoMapCapability       = "codegraph.get_repo_map"

	maxCodeGraphRequestBodyBytes = 1 << 20
)

func (h *CodeHandler) handleDetectChanges(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	const capability = detectChangesCapability
	r, span := startQueryHandlerSpan(r, telemetry.SpanQueryCodeDetectChanges, detectChangesRoute, capability)
	defer span.End()

	if querycontract.CapabilityUnsupported(h.profile(), capability) {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeUnsupportedProfile, time.Since(start).Seconds(), -1)
		WriteContractError(
			w, r, http.StatusNotImplemented,
			"detect-changes requires an authoritative graph query profile",
			ErrorCodeUnsupportedCapability, capability, h.profile(), querycontract.RequiredProfile(capability),
		)
		return
	}

	var req sdkcg.DetectChangesRequest
	if err := readDetectChangesRequest(r, &req); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := sdkcg.ValidateDetectChangesRequest(req); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := cg.ValidateHostedDetectChangesRequest(req); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	fieldSet, err := fields.Parse(req.Fields)
	if err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.RepoID) == "" {
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, "repo_id is required")
		return
	}
	if !h.applyCodeGraphRepoSelector(w, r, &req.RepoID, capability, cg.MetricEndpointDetectChanges, start) {
		return
	}

	var freshness cg.FreshnessReader
	if f, ok := h.Content.(querycontract.RepositoryFilesIndexedAtReadModelStore); ok {
		freshness = f
	}
	res, err := cg.DetectChanges(r.Context(), cg.Dependencies{
		Graph:     h.Neo4j,
		Freshness: freshness,
		Profile:   h.profile(),
		Access:    codeGrantAccessFilter(r.Context()),
		Logger:    h.Logger,
	}, req)
	if err != nil {
		if errors.Is(err, sdkcg.ErrInvalidArgument) {
			cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if writeCodeUnavailable(w, r, err, cg.ErrGraphUnavailable, capability) {
			cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeUnavailable, time.Since(start).Seconds(), -1)
			return
		}
		cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, cg.MetricOutcomeError, time.Since(start).Seconds(), -1)
		writeCodeReadFailure(w, r, err, capability, detectChangesFailedMessage)
		return
	}

	outcome := cg.MetricOutcomeOK
	if res.AuthzDenied {
		outcome = cg.MetricOutcomeAuthzDenied
		cg.RecordAuthzDenial(r.Context(), cg.MetricEndpointDetectChanges)
	}
	elapsed := time.Since(start)
	cg.RecordRequest(r.Context(), cg.MetricEndpointDetectChanges, outcome, elapsed.Seconds(), res.Data.Summary.ChangedSymbolsCount)
	span.SetAttributes(
		attribute.Int("eshu.query.codegraph.changed_files_count", res.Data.Summary.ChangedFilesCount),
		attribute.Int("eshu.query.codegraph.changed_symbols_count", res.Data.Summary.ChangedSymbolsCount),
		attribute.Int("eshu.query.codegraph.total_callers_count", res.Data.Summary.TotalCallersCount),
		attribute.Int("eshu.query.codegraph.cross_repo_callers_count", len(res.Data.CrossRepoCallers)),
		attribute.String("eshu.query.codegraph.risk", res.Data.Risk),
		attribute.Bool("eshu.query.codegraph.authz_denied", res.AuthzDenied),
	)
	if h.Logger != nil {
		h.Logger.InfoContext(r.Context(), "codegraph detect-changes completed",
			"capability", capability,
			"repo_id", req.RepoID,
			"changed_files", res.Data.Summary.ChangedFilesCount,
			"changed_symbols", res.Data.Summary.ChangedSymbolsCount,
			"total_callers", res.Data.Summary.TotalCallersCount,
			"risk", res.Data.Risk,
			"authz_denied", res.AuthzDenied,
			"duration_ms", elapsed.Milliseconds(),
		)
	}
	var payload any = res.Data
	if !fieldSet.Empty() {
		payload = projectCodeGraphData(fieldSet, res.Data)
	}
	WriteSuccess(w, r, http.StatusOK, payload, res.Truth)
}

func (h *CodeHandler) handleRepoMap(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	const capability = repoMapCapability
	r, span := startQueryHandlerSpan(r, telemetry.SpanQueryCodeRepoMap, repoMapRoute, capability)
	defer span.End()

	if querycontract.CapabilityUnsupported(h.profile(), capability) {
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeUnsupportedProfile, time.Since(start).Seconds(), -1)
		WriteContractError(
			w, r, http.StatusNotImplemented,
			"repo-map requires an authoritative graph query profile",
			ErrorCodeUnsupportedCapability, capability, h.profile(), querycontract.RequiredProfile(capability),
		)
		return
	}

	var req sdkcg.RepoMapRequest
	if err := readRepoMapRequest(r, &req); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := sdkcg.ValidateRepoMapRequest(req); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := fields.Parse(req.Fields); err != nil {
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(req.RepoID) == "" {
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
		WriteError(w, http.StatusBadRequest, "repo_id is required")
		return
	}
	if !h.applyCodeGraphRepoSelector(w, r, &req.RepoID, capability, cg.MetricEndpointRepoMap, start) {
		return
	}

	var freshness cg.FreshnessReader
	if f, ok := h.Content.(querycontract.RepositoryFilesIndexedAtReadModelStore); ok {
		freshness = f
	}
	res, err := cg.RepoMap(r.Context(), cg.Dependencies{
		Graph:     h.Neo4j,
		Freshness: freshness,
		Profile:   h.profile(),
		Access:    codeGrantAccessFilter(r.Context()),
		Logger:    h.Logger,
	}, req)
	if err != nil {
		if errors.Is(err, sdkcg.ErrInvalidArgument) {
			cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeInvalidArgument, time.Since(start).Seconds(), -1)
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		if writeCodeUnavailable(w, r, err, cg.ErrGraphUnavailable, capability) {
			cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeUnavailable, time.Since(start).Seconds(), -1)
			return
		}
		if WriteGraphReadError(w, r, err, capability) {
			span.RecordError(err)
			cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeError, time.Since(start).Seconds(), -1)
			return
		}
		cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, cg.MetricOutcomeError, time.Since(start).Seconds(), -1)
		tracing.WriteServerFailure(w, r, err, http.StatusInternalServerError, repoMapFailedMessage)
		return
	}

	outcome := cg.MetricOutcomeOK
	if res.AuthzDenied {
		outcome = cg.MetricOutcomeAuthzDenied
		cg.RecordAuthzDenial(r.Context(), cg.MetricEndpointRepoMap)
	}
	if res.Trimmed {
		cg.RecordByteBudgetTrim(r.Context())
	}
	elapsed := time.Since(start)
	cg.RecordRequest(r.Context(), cg.MetricEndpointRepoMap, outcome, elapsed.Seconds(), len(res.Data.Hubs))
	span.SetAttributes(
		attribute.Int("eshu.query.codegraph.file_count", res.Data.FileCount),
		attribute.Int("eshu.query.codegraph.hub_count", len(res.Data.Hubs)),
		attribute.Int("eshu.query.codegraph.cluster_count", len(res.Data.Clusters)),
		attribute.Int("eshu.query.codegraph.byte_size", res.Data.ByteSize),
		attribute.Bool("eshu.query.codegraph.byte_budget_trimmed", res.Trimmed),
		attribute.Bool("eshu.query.codegraph.authz_denied", res.AuthzDenied),
	)
	if h.Logger != nil {
		h.Logger.InfoContext(r.Context(), "codegraph repo-map completed",
			"capability", capability,
			"repo_id", req.RepoID,
			"hubs", len(res.Data.Hubs),
			"clusters", len(res.Data.Clusters),
			"byte_size", res.Data.ByteSize,
			"trimmed", res.Trimmed,
			"authz_denied", res.AuthzDenied,
			"duration_ms", elapsed.Milliseconds(),
		)
	}
	var payload any = res.Data
	if res.Projected != nil {
		payload = res.Projected
	}
	WriteSuccess(w, r, http.StatusOK, payload, res.Truth)
}

type statusCaptureWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusCaptureWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusCaptureWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(p)
}

func (h *CodeHandler) applyCodeGraphRepoSelector(
	w http.ResponseWriter,
	r *http.Request,
	repoID *string,
	capability string,
	endpoint string,
	start time.Time,
) bool {
	cw := &statusCaptureWriter{ResponseWriter: w}
	if h.applyRepositorySelectorForCapability(cw, r, repoID, capability) {
		return true
	}
	outcome := classifySelectorFailureOutcome(r.Context(), cw.status)
	if outcome == cg.MetricOutcomeAuthzDenied {
		cg.RecordAuthzDenial(r.Context(), endpoint)
	}
	cg.RecordRequest(r.Context(), endpoint, outcome, time.Since(start).Seconds(), -1)
	if h.Logger != nil {
		h.Logger.WarnContext(r.Context(), "codegraph repository selector rejected",
			"capability", capability,
			"endpoint", endpoint,
			"status", cw.status,
			"outcome", outcome,
			"duration_ms", time.Since(start).Milliseconds())
	}
	return false
}

func classifySelectorFailureOutcome(ctx context.Context, status int) string {
	switch {
	case status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout:
		return cg.MetricOutcomeUnavailable
	case status >= http.StatusInternalServerError || status == querycontract.StatusClientClosedRequest:
		return cg.MetricOutcomeError
	case status == http.StatusForbidden:
		return cg.MetricOutcomeAuthzDenied
	default:
		access := codeGrantAccessFilter(ctx)
		if access.Empty() || access.Scoped() {
			return cg.MetricOutcomeAuthzDenied
		}
		return cg.MetricOutcomeSelectorRejected
	}
}

func projectCodeGraphData(set fields.Set, data any) any {
	encoded, err := json.Marshal(data)
	if err != nil {
		return data
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return data
	}
	return set.Project(decoded)
}

func readDetectChangesRequest(r *http.Request, out *sdkcg.DetectChangesRequest) error {
	body, err := readStrictBody(r, out)
	if err != nil {
		return err
	}
	var probe struct {
		MaxDepth            *int `json:"max_depth"`
		MaxCallersPerSymbol *int `json:"max_callers_per_symbol"`
		Limit               *int `json:"limit"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if probe.MaxDepth != nil && *probe.MaxDepth < 1 {
		return fmt.Errorf("%w: max_depth must be >= 1", sdkcg.ErrInvalidArgument)
	}
	if probe.MaxCallersPerSymbol != nil && *probe.MaxCallersPerSymbol < 1 {
		return fmt.Errorf("%w: max_callers_per_symbol must be >= 1", sdkcg.ErrInvalidArgument)
	}
	if probe.Limit != nil && *probe.Limit < 1 {
		return querycontract.ErrLimitBelowMinimum
	}
	return nil
}

func readRepoMapRequest(r *http.Request, out *sdkcg.RepoMapRequest) error {
	body, err := readStrictBody(r, out)
	if err != nil {
		return err
	}
	var probe struct {
		MaxHubs     *int `json:"max_hubs"`
		MaxClusters *int `json:"max_clusters"`
		MaxBytes    *int `json:"max_bytes"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	if probe.MaxHubs != nil && *probe.MaxHubs < 1 {
		return fmt.Errorf("%w: max_hubs must be >= 1", sdkcg.ErrInvalidArgument)
	}
	if probe.MaxClusters != nil && *probe.MaxClusters < 1 {
		return fmt.Errorf("%w: max_clusters must be >= 1", sdkcg.ErrInvalidArgument)
	}
	if probe.MaxBytes != nil && (*probe.MaxBytes < sdkcg.MinRepoMapMaxBytes || *probe.MaxBytes > sdkcg.MaxRepoMapBytes) {
		return fmt.Errorf("%w: max_bytes %d out of range [%d, %d]", sdkcg.ErrInvalidArgument, *probe.MaxBytes, sdkcg.MinRepoMapMaxBytes, sdkcg.MaxRepoMapBytes)
	}
	return nil
}

func readStrictBody(r *http.Request, target any) ([]byte, error) {
	if r.Body == nil {
		return nil, fmt.Errorf("request body is required")
	}
	body, err := io.ReadAll(http.MaxBytesReader(nil, r.Body, maxCodeGraphRequestBodyBytes))
	_ = r.Body.Close()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err := ReadJSON(r, target); err != nil {
		return nil, err
	}
	return body, nil
}
