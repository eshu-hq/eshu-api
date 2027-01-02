// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkrulepack "github.com/eshu-hq/eshu-sdk/rulepack"
	"github.com/eshu-hq/eshu-sdk/rulepack/evaluator"
)

func (h *Handler) diff(w http.ResponseWriter, r *http.Request) {
	if querycontract.CapabilityUnsupported(h.profile(), DiffCapability) {
		querycontract.WriteContractError(
			w, r, http.StatusNotImplemented,
			"rule-pack shadow-plan diff requires an authoritative Postgres store",
			"unsupported_capability", DiffCapability,
			h.profile(), querycontract.RequiredProfile(DiffCapability),
		)
		return
	}
	if h == nil || h.Store == nil {
		querycontract.WriteContractError(
			w, r, http.StatusServiceUnavailable,
			"rule-pack diff store is not configured",
			"backend_unavailable", DiffCapability,
			h.profile(), querycontract.RequiredProfile(DiffCapability),
		)
		return
	}

	var req DiffRequest
	if err := querycontract.ReadJSON(r, &req); err != nil {
		querycontract.WriteContractError(
			w, r, http.StatusBadRequest,
			err.Error(),
			"invalid_argument", DiffCapability,
			h.profile(), h.profile(),
		)
		return
	}

	candPack, candDigest, basePack, hasBaseline, maxFacts, scopeID, ok := h.validateDiffRequest(w, r, req)
	if !ok {
		return
	}

	packs := []sdkrulepack.Pack{candPack}
	if hasBaseline {
		packs = append(packs, basePack)
	}
	factKinds := collectPackFactKinds(packs...)

	access := querycontract.RepositoryAccessFilterFromContext(r.Context())
	facts, factsTruncated, err := h.Store.LoadInputFactsReadOnly(r.Context(), FactSnapshotRequest{
		FactKinds: factKinds,
		ScopeID:   scopeID,
		Access:    access,
		MaxFacts:  maxFacts,
	})
	if err != nil {
		h.writeStoreFailure(w, r, err, DiffCapability, "rule-pack diff fact snapshot read failed")
		return
	}

	candRes, err := evaluator.EvaluateForScope(candPack, scopeID, facts)
	if err != nil {
		h.writeEvaluationError(w, r, "candidate pack evaluation failed", err)
		return
	}

	var baseRes evaluator.Result
	var baseSummary *DiffPackSummary
	baselineSource := "none"
	if hasBaseline {
		baselineSource = "request_yaml"
		baseRes, err = evaluator.EvaluateForScope(basePack, scopeID, facts)
		if err != nil {
			h.writeEvaluationError(w, r, "baseline pack evaluation failed", err)
			return
		}
		baseSummary = &DiffPackSummary{
			Name:      baseRes.PackName,
			Version:   baseRes.PackVersion,
			Digest:    baseRes.PackDigest,
			Decisions: len(baseRes.Decisions),
			Intents:   len(baseRes.Intents),
		}
	}

	intentDiff, intentSummary, err := computeIntentDiff(baseRes.Intents, candRes.Intents)
	if err != nil {
		h.writeEvaluationError(w, r, "compute intent diff failed", err)
		return
	}
	decisionDiff, decisionSummary, err := computeDecisionDiff(baseRes.Decisions, candRes.Decisions)
	if err != nil {
		h.writeEvaluationError(w, r, "compute decision diff failed", err)
		return
	}

	var activeSummary *RulePackSummary
	row, found, regErr := h.Store.GetRulePack(r.Context(), candPack.Metadata.Name)
	if regErr != nil {
		if h.Logger != nil {
			h.Logger.WarnContext(r.Context(), "rule-pack diff active registry lookup failed",
				slog.String("rule_pack", candPack.Metadata.Name),
				slog.String("error", regErr.Error()))
		}
	} else if found {
		s := summaryFromRegistryRow(r.Context(), h.Logger, row)
		activeSummary = &s
	}

	resp := DiffResponse{
		Mode:           "remote",
		ReadOnly:       true,
		Facts:          len(facts),
		FactsTruncated: factsTruncated,
		FactLimit:      maxFacts,
		ScopeID:        scopeID,
		Candidate: DiffPackSummary{
			Name:      candRes.PackName,
			Version:   candRes.PackVersion,
			Digest:    candDigest,
			Decisions: len(candRes.Decisions),
			Intents:   len(candRes.Intents),
		},
		Baseline:           baseSummary,
		BaselineSource:     baselineSource,
		ActiveRegistryPack: activeSummary,
		Summary: DiffSummary{
			AddedIntents:       intentSummary.AddedIntents,
			RemovedIntents:     intentSummary.RemovedIntents,
			ChangedIntents:     intentSummary.ChangedIntents,
			UnchangedIntents:   intentSummary.UnchangedIntents,
			AddedDecisions:     decisionSummary.AddedDecisions,
			RemovedDecisions:   decisionSummary.RemovedDecisions,
			ChangedDecisions:   decisionSummary.ChangedDecisions,
			UnchangedDecisions: decisionSummary.UnchangedDecisions,
		},
		Intents:   intentDiff,
		Decisions: decisionDiff,
	}

	querycontract.WriteSuccess(w, r, http.StatusOK, resp, querycontract.BuildTruthEnvelope(
		h.profile(), DiffCapability, querycontract.TruthBasisRuntimeState, diffTruthReason,
	))
}

func (h *Handler) validateDiffRequest(
	w http.ResponseWriter,
	r *http.Request,
	req DiffRequest,
) (sdkrulepack.Pack, string, sdkrulepack.Pack, bool, int, string, bool) {
	badReq := func(msg string) (sdkrulepack.Pack, string, sdkrulepack.Pack, bool, int, string, bool) {
		querycontract.WriteContractError(
			w, r, http.StatusBadRequest,
			msg,
			"invalid_argument", DiffCapability,
			h.profile(), h.profile(),
		)
		return sdkrulepack.Pack{}, "", sdkrulepack.Pack{}, false, 0, "", false
	}

	if strings.TrimSpace(req.PackYAML) == "" {
		return badReq("pack_yaml is required")
	}
	if len(req.PackYAML) > DiffMaxPackYAMLBytes {
		return badReq(fmt.Sprintf("pack_yaml exceeds maximum size of %d bytes", DiffMaxPackYAMLBytes))
	}
	candPack, err := sdkrulepack.Decode([]byte(req.PackYAML))
	if err != nil {
		return badReq(fmt.Sprintf("invalid candidate pack_yaml: %v", err))
	}
	candDigest, err := candPack.Digest()
	if err != nil {
		return badReq(fmt.Sprintf("compute candidate pack digest: %v", err))
	}
	if wantName := strings.TrimSpace(req.PackName); wantName != "" && wantName != candPack.Metadata.Name {
		return badReq(fmt.Sprintf("pack_name %q does not match decoded pack metadata.name %q", wantName, candPack.Metadata.Name))
	}
	if wantDigest := strings.TrimSpace(req.PackDigest); wantDigest != "" && wantDigest != candDigest {
		return badReq(fmt.Sprintf("pack_digest %q does not match decoded pack digest %q", wantDigest, candDigest))
	}

	var basePack sdkrulepack.Pack
	hasBaseline := false
	if strings.TrimSpace(req.BaselineYAML) != "" {
		if len(req.BaselineYAML) > DiffMaxPackYAMLBytes {
			return badReq(fmt.Sprintf("baseline_yaml exceeds maximum size of %d bytes", DiffMaxPackYAMLBytes))
		}
		basePack, err = sdkrulepack.Decode([]byte(req.BaselineYAML))
		if err != nil {
			return badReq(fmt.Sprintf("invalid baseline_yaml: %v", err))
		}
		hasBaseline = true
	}

	maxFacts := req.MaxFacts
	if maxFacts == 0 {
		maxFacts = DefaultDiffMaxFacts
	}
	if maxFacts < 1 || maxFacts > HardDiffMaxFacts {
		return badReq(fmt.Sprintf("max_facts must be between 1 and %d", HardDiffMaxFacts))
	}

	scopeID := strings.TrimSpace(req.ScopeID)
	if len(scopeID) > MaxFilterBytes {
		return badReq("scope_id must be at most 256 bytes")
	}
	return candPack, candDigest, basePack, hasBaseline, maxFacts, scopeID, true
}

func (h *Handler) writeEvaluationError(w http.ResponseWriter, r *http.Request, prefix string, err error) {
	msg := fmt.Sprintf("%s: %v", prefix, err)
	if errors.Is(err, evaluator.ErrInputLimit) || errors.Is(err, evaluator.ErrIntentLimit) {
		querycontract.WriteContractError(
			w, r, http.StatusUnprocessableEntity,
			msg,
			querycontract.ErrorCode("limit_exceeded"), DiffCapability,
			h.profile(), h.profile(),
		)
		return
	}
	querycontract.WriteContractError(
		w, r, http.StatusBadRequest,
		msg,
		querycontract.ErrorCode("invalid_argument"), DiffCapability,
		h.profile(), h.profile(),
	)
}
