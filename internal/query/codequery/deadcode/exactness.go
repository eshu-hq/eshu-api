// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deadcode

import (
	"context"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/codemodel"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract/code"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/codeprovenance"
)

const (
	deadCodeExactnessFailedMessage   = "dead-code scope exactness read failed"
	deadCodeExactnessScopeClaim      = "exact_within_indexed_corpus"
	deadCodeExactScanReason          = "certified exact within the indexed corpus from complete Go compiler/SCIP reachability coverage"
	deadCodeExactInvestigateReason   = "certified exact within the indexed corpus from bounded dead-code investigation with complete Go compiler/SCIP reachability coverage"
	deadCodeExactCrossRepoReason     = "certified exact within the indexed corpus from complete Go compiler/SCIP reachability and cross-repo consumer coverage"
	deadCodeDerivedScanReason        = "resolved from graph-backed dead-code candidates with partial root modeling"
	deadCodeDerivedInvestigateReason = "resolved from bounded dead-code investigation with coverage and root-policy metadata"
	deadCodeDerivedCrossRepoReason   = "resolved from bounded candidate scan plus active cross-repo consumer evidence"
)

// DeadCodeScopeExactness reports repository-scoped compiler/SCIP coverage,
// observed languages, exactness blockers, frameworks, producer generation
// completeness, and pending reducer work for per-scope dead-code exactness
// certification.
type DeadCodeScopeExactness struct {
	Available                  bool
	TotalCodeFiles             int
	ExactCoveredFiles          int
	Languages                  []string
	ExactSources               []string
	ScopeBlockers              []string
	Frameworks                 []string
	ProducerGenerationComplete bool
	PendingReducerWork         bool
}

// DeadCodeScopeExactnessStore is an optional read capability implemented by
// *query.ContentReader and type-asserted by deadcode.Analyzer. Keeping it
// optional preserves the frozen v0 CodeDeadCodeReadAdmission port while
// failing closed (exactness_unavailable) on stores that do not implement it.
type DeadCodeScopeExactnessStore interface {
	DeadCodeScopeExactness(ctx context.Context, repoID string, language string) (DeadCodeScopeExactness, error)
}

type deadCodeScanExactnessObservations struct {
	HasWeakOrHiddenIncoming  bool
	HasMissingEntityOrSource bool
	ObservedLanguages        map[string]struct{}
	ObservedBlockers         map[string]struct{}
	ObservedFrameworks       map[string]struct{}
}

func (o *deadCodeScanExactnessObservations) observeRawRows(rows []map[string]any, contentByID map[string]*EntityContent) {
	for _, row := range rows {
		entity := contentByID[querycontract.StringVal(row, "entity_id")]
		lang := normalizeDeadCodeLanguage(deadCodeEntityLanguage(row, entity))
		if lang == "" {
			lang = "unknown"
		}
		if o.ObservedLanguages == nil {
			o.ObservedLanguages = make(map[string]struct{})
		}
		o.ObservedLanguages[lang] = struct{}{}

		metadata, _ := row["metadata"].(map[string]any)
		o.observeMetadata(metadata)
		if entity != nil {
			o.observeMetadata(entity.Metadata)
		}
		if lang == "go" {
			hasRootKinds := len(querycontract.StringSliceVal(metadata, "dead_code_root_kinds")) > 0 ||
				(entity != nil && len(querycontract.StringSliceVal(entity.Metadata, "dead_code_root_kinds")) > 0)
			if entity == nil || (strings.TrimSpace(entity.SourceCache) == "" && !hasRootKinds) {
				o.HasMissingEntityOrSource = true
			}
		}
	}
}

func (o *deadCodeScanExactnessObservations) observeMetadata(metadata map[string]any) {
	if len(metadata) == 0 {
		return
	}
	for _, key := range []string{"exactness_blockers", "scope_exactness_blockers"} {
		for _, blocker := range querycontract.StringSliceVal(metadata, key) {
			blocker = strings.TrimSpace(blocker)
			if blocker == "" {
				continue
			}
			if o.ObservedBlockers == nil {
				o.ObservedBlockers = make(map[string]struct{})
			}
			o.ObservedBlockers[blocker] = struct{}{}
		}
	}
	if fw := strings.ToLower(strings.TrimSpace(querycontract.StringVal(metadata, "framework"))); fw != "" {
		if o.ObservedFrameworks == nil {
			o.ObservedFrameworks = make(map[string]struct{})
		}
		o.ObservedFrameworks[fw] = struct{}{}
	}
}

func (o *deadCodeScanExactnessObservations) observePostIncoming(rows []map[string]any) {
	for _, row := range rows {
		if querycontract.BoolVal(row, deadCodeWeakIncomingResultKey) || codemodel.DeadCodeResultHasHiddenConsumer(row) {
			o.HasWeakOrHiddenIncoming = true
		}
	}
}

type deadCodeExactnessCertInput struct {
	RepoID                 string
	RequestLanguage        string
	CandidateScanTruncated bool
	DisplayTruncated       bool
	PolicyStats            codemodel.DeadCodePolicyStats
	Observations           deadCodeScanExactnessObservations
	Analysis               map[string]any
	ConsumerRepoIDs        []string
	HasCrossRepoCoverage   bool
	CrossRepoCoverage      crossRepoDeadCodeConsumerCoverageResult
	ExtraWeakOrHidden      bool
	TruncatedConsumerEv    bool
	UsedBoundaryFallback   bool
	CrossRepoOffset        int
}

type deadCodeExactnessCertification struct {
	Certified                  bool
	ScopeRepoID                string
	ExactSources               []string
	CoveredFiles               int
	TotalFiles                 int
	ConsumerCoverageComplete   bool
	ProducerGenerationComplete bool
	Blockers                   []string
}

func (c deadCodeExactnessCertification) toMap() map[string]any {
	sources := c.ExactSources
	if sources == nil {
		sources = []string{}
	}
	blockers := c.Blockers
	if blockers == nil {
		blockers = []string{}
	}
	return map[string]any{
		"certified":                    c.Certified,
		"scope_claim":                  deadCodeExactnessScopeClaim,
		"scope_repo_id":                c.ScopeRepoID,
		"exact_sources":                sources,
		"covered_files":                c.CoveredFiles,
		"total_files":                  c.TotalFiles,
		"consumer_coverage_complete":   c.ConsumerCoverageComplete,
		"producer_generation_complete": c.ProducerGenerationComplete,
		"blockers":                     blockers,
	}
}

func applyDeadCodeExactness(
	analysis map[string]any,
	languageMaturity map[string]any,
	cert deadCodeExactnessCertification,
	profile QueryProfile,
	capability string,
	exactReason string,
	derivedReason string,
) *TruthEnvelope {
	if analysis != nil {
		analysis["dead_code_exactness_certification"] = cert.toMap()
	}
	if cert.Certified {
		if maturity, ok := analysis["dead_code_language_maturity"].(map[string]string); ok {
			maturity["go"] = "exact"
		}
		if languageMaturity != nil {
			if _, exists := languageMaturity["go"]; exists {
				languageMaturity["go"] = "exact"
			}
		}
		return querycontract.BuildTruthEnvelope(profile, capability, querycontract.TruthBasisAuthoritativeGraph, exactReason)
	}
	return querycontract.BuildTruthEnvelope(profile, capability, querycontract.TruthBasisHybrid, derivedReason)
}

func crossRepoExactnessSignals(
	evidence map[string][]CrossRepoDeadCodeEvidence,
	hiddenConsumers code.CrossRepoDeadCodeHiddenConsumers,
	boundaryVisible []CrossRepoDeadCodeEvidence,
	buckets map[string]any,
) (weakOrHidden bool, truncatedEv bool, usedBoundary bool) {
	usedBoundary = len(boundaryVisible) > 0
	if len(hiddenConsumers) > 0 {
		weakOrHidden = true
	}
	for _, items := range evidence {
		for _, item := range items {
			if item.NeedsEvidence && item.Reason == "consumer_evidence_truncated" {
				truncatedEv = true
				continue
			}
			if item.NeedsEvidence || item.Ambiguous || !strings.EqualFold(item.GenerationStatus, "active") {
				weakOrHidden = true
				continue
			}
			if item.Confidence <= codeprovenance.Confidence(codeprovenance.MethodRepoUniqueName) {
				weakOrHidden = true
			}
		}
	}
	for _, bucketName := range []string{"dead", "live_by_consumer", "unknown"} {
		rows, _ := buckets[bucketName].([]any)
		for _, raw := range rows {
			row, _ := raw.(map[string]any)
			if querycontract.IntVal(row, "hidden_consumer_evidence_count") > 0 {
				weakOrHidden = true
			}
			if bucketName == "unknown" {
				for _, reason := range querycontract.StringSliceVal(row, "needs_evidence_reasons") {
					switch reason {
					case "permission_hidden_consumer", "ambiguous_consumer_ownership", "candidate_ambiguous":
						weakOrHidden = true
					case "consumer_evidence_truncated":
						truncatedEv = true
					}
				}
			}
		}
	}
	return weakOrHidden, truncatedEv, usedBoundary
}

func (a *Analyzer) finalizeScanExactness(
	ctx context.Context,
	req DeadCodeRequest,
	scan DeadCodeCandidateScan,
	analysis map[string]any,
) (*TruthEnvelope, error) {
	cert, err := a.certifyDeadCodeExactness(ctx, deadCodeExactnessCertInput{
		RepoID:                 req.RepoID,
		RequestLanguage:        req.Language,
		CandidateScanTruncated: scan.CandidateScanTruncated,
		DisplayTruncated:       scan.DisplayTruncated,
		PolicyStats:            scan.PolicyStats,
		Observations:           scan.Exactness,
		Analysis:               analysis,
	})
	if err != nil {
		return nil, err
	}
	return applyDeadCodeExactness(
		analysis, nil, cert, a.deps.Profile, "code_quality.dead_code",
		deadCodeExactScanReason, deadCodeDerivedScanReason,
	), nil
}

func (a *Analyzer) finalizeInvestigationExactness(
	ctx context.Context,
	req DeadCodeInvestigationRequest,
	scan DeadCodeInvestigationScan,
	analysis map[string]any,
	languageMaturity map[string]any,
) (*TruthEnvelope, error) {
	cert, err := a.certifyDeadCodeExactness(ctx, deadCodeExactnessCertInput{
		RepoID:                 req.RepoID,
		RequestLanguage:        req.Language,
		CandidateScanTruncated: scan.CandidateScanTruncated,
		DisplayTruncated:       scan.DisplayTruncated,
		PolicyStats:            scan.PolicyStats,
		Observations:           scan.Exactness,
		Analysis:               analysis,
	})
	if err != nil {
		return nil, err
	}
	return applyDeadCodeExactness(
		analysis, languageMaturity, cert, a.deps.Profile, deadCodeInvestigationCapability,
		deadCodeExactInvestigateReason, deadCodeDerivedInvestigateReason,
	), nil
}

func (a *Analyzer) finalizeCrossRepoExactness(
	ctx context.Context,
	req CrossRepoDeadCodeRequest,
	scan CrossRepoDeadCodeScan,
	evidence map[string][]CrossRepoDeadCodeEvidence,
	hiddenConsumers code.CrossRepoDeadCodeHiddenConsumers,
	boundaryVisible []CrossRepoDeadCodeEvidence,
	coverage crossRepoDeadCodeConsumerCoverageResult,
	buckets map[string]any,
	analysis map[string]any,
	omissions []querycontract.TruthOmission,
) (*TruthEnvelope, error) {
	weakOrHidden, truncatedEv, usedBoundary := crossRepoExactnessSignals(evidence, hiddenConsumers, boundaryVisible, buckets)
	cert, err := a.certifyDeadCodeExactness(ctx, deadCodeExactnessCertInput{
		RepoID:                 req.RepoID,
		RequestLanguage:        req.Language,
		CandidateScanTruncated: scan.CandidateScanTruncated,
		DisplayTruncated:       scan.DisplayTruncated,
		PolicyStats:            scan.PolicyStats,
		Observations:           scan.Exactness,
		Analysis:               analysis,
		ConsumerRepoIDs:        req.ConsumerRepoIDs,
		HasCrossRepoCoverage:   true,
		CrossRepoCoverage:      coverage,
		ExtraWeakOrHidden:      weakOrHidden,
		TruncatedConsumerEv:    truncatedEv,
		UsedBoundaryFallback:   usedBoundary,
		CrossRepoOffset:        req.Offset,
	})
	if err != nil {
		return nil, err
	}
	truth := applyDeadCodeExactness(
		analysis, nil, cert, a.deps.Profile, crossRepoDeadCodeCapability,
		deadCodeExactCrossRepoReason, deadCodeDerivedCrossRepoReason,
	)
	truth.Omissions = omissions
	return truth, nil
}
