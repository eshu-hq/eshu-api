// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// ErrGraphUnavailable indicates Neo4j graph reads are not configured on the handler.
var ErrGraphUnavailable = errors.New("codegraph: authoritative graph backend is unavailable")

// Query bounds and canonical schema ceilings.
const (
	// MaxRepoMapBytes re-exports the hard <= 6000 byte envelope ceiling for
	// OpenAPI conformance scalar bound citations and local enforcement.
	MaxRepoMapBytes = sdkcg.MaxRepoMapBytes

	changedFileSymbolScanLimit = 2000
	maxUpstreamCallerScanLimit = 10000
	affectedServiceScanLimit   = 200
	repoMapSymbolScanLimit     = 5000
	repoMapImportScanLimit     = 5000
	maxClusterTopSymbols       = 5
	maxClusterImportsOut       = 10

	omissionDetailByteBudget = "response_byte_budget"
	omissionDetailScanCap    = "graph_scan_cap"
)

// FreshnessReader optionally resolves the latest content_files.indexed_at
// timestamp for one repository from Postgres.
type FreshnessReader interface {
	RepositoryFilesLastIndexedAt(ctx context.Context, repoID string) (time.Time, error)
}

// Dependencies holds the narrow read-only ports required by hosted codegraph queries.
type Dependencies struct {
	Graph     querycontract.GraphQuery
	Freshness FreshnessReader
	Profile   querycontract.QueryProfile
	Access    querycontract.RepositoryAccessFilter
	Logger    *slog.Logger
}

// DetectChangesResult carries the canonical response payload, hosted truth
// envelope, and operator-telemetry summary flags for one detect-changes run.
type DetectChangesResult struct {
	Data        sdkcg.DetectChangesData
	Truth       *querycontract.TruthEnvelope
	AuthzDenied bool
}

// RepoMapResult carries the canonical response payload, optional sparse-fieldset
// projection, hosted truth envelope, and operator-telemetry summary flags for
// one repo-map run.
type RepoMapResult struct {
	Data        sdkcg.RepoMapData
	Projected   any
	Truth       *querycontract.TruthEnvelope
	Trimmed     bool
	AuthzDenied bool
}

// ValidateHostedDetectChangesRequest enforces hosted-mode input invariants on
// top of sdkcg.ValidateDetectChangesRequest. Hosted eshu-api has no local git
// worktree, so local-git-only diff flags must fail closed with ErrInvalidArgument.
func ValidateHostedDetectChangesRequest(req sdkcg.DetectChangesRequest) error {
	if strings.TrimSpace(req.CommitRange) != "" {
		return fmt.Errorf("%w: commit_range is not supported in hosted mode; provide changed_files instead", sdkcg.ErrInvalidArgument)
	}
	if req.IncludeUntracked {
		return fmt.Errorf("%w: include_untracked is not supported in hosted mode; provide changed_files instead", sdkcg.ErrInvalidArgument)
	}
	if len(req.ChangedFiles) == 0 && (strings.TrimSpace(req.BaseRef) != "" || req.Staged) {
		return fmt.Errorf("%w: base_ref and staged require changed_files in hosted mode because hosted mode cannot read a local git worktree", sdkcg.ErrInvalidArgument)
	}
	return nil
}

func (d Dependencies) effectiveProfile() querycontract.QueryProfile {
	if d.Profile == "" {
		return querycontract.ProfileProduction
	}
	return querycontract.NormalizeQueryProfile(string(d.Profile))
}

func (d Dependencies) resolveFreshness(ctx context.Context, repoID string) querycontract.TruthFreshness {
	if d.Freshness == nil || strings.TrimSpace(repoID) == "" {
		return querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "repository index freshness reader not configured",
		}
	}
	pgStart := time.Now()
	ts, err := d.Freshness.RepositoryFilesLastIndexedAt(ctx, repoID)
	querycontract.ObservePG(ctx, time.Since(pgStart))
	if err != nil {
		if d.Logger != nil {
			d.Logger.WarnContext(ctx, "codegraph freshness query failed; surfacing unavailable freshness",
				"repo_id", repoID,
				"error", err)
		}
		return querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "repository index freshness lookup failed",
		}
	}
	if ts.IsZero() {
		return querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "repository index freshness timestamp not recorded",
		}
	}
	return querycontract.TruthFreshness{
		State:      querycontract.FreshnessFresh,
		ObservedAt: ts.UTC().Format(time.RFC3339),
	}
}

func (d Dependencies) allowsRepository(repoID string) bool {
	if d.Access.Empty() {
		return false
	}
	if d.Access.Scoped() && !d.Access.AllowsRepositoryID(repoID) {
		return false
	}
	return true
}

func normalizeKind(labels []string) string {
	for _, label := range labels {
		switch label {
		case "Function":
			return "function"
		case "Class":
			return "class"
		case "Struct":
			return "struct"
		case "Interface":
			return "interface"
		case "TypeAlias":
			return "type"
		case "File":
			return "file"
		}
	}
	return "symbol"
}

func normalizeExtractor(raw string) string {
	switch strings.TrimSpace(strings.ToLower(raw)) {
	case sdkcg.ExtractorGoAST:
		return sdkcg.ExtractorGoAST
	case sdkcg.ExtractorTreeSitter:
		return sdkcg.ExtractorTreeSitter
	case sdkcg.ExtractorLexical:
		return sdkcg.ExtractorLexical
	case sdkcg.ExtractorSCIP:
		return sdkcg.ExtractorSCIP
	default:
		return sdkcg.ExtractorTreeSitter
	}
}

func normalizeResolutionMethod(raw string) string {
	method := strings.TrimSpace(strings.ToLower(raw))
	if sdkcg.IsValidResolutionMethod(method) {
		return method
	}
	return sdkcg.ResolutionDeclared
}

func deriveModulePath(rawModule, relPath string) string {
	if m := strings.TrimSpace(rawModule); m != "" {
		return m
	}
	clean := path.Clean(strings.TrimSpace(relPath))
	if clean == "" || clean == "." {
		return "."
	}
	dir := path.Dir(clean)
	if dir == "" {
		return "."
	}
	return dir
}

func deriveQualifiedName(rawQualified, modulePath, name string) string {
	if q := strings.TrimSpace(rawQualified); q != "" {
		return q
	}
	if modulePath != "" && modulePath != "." && name != "" {
		return modulePath + "." + name
	}
	return name
}

func deriveIsTest(row map[string]any, relPath, name string) bool {
	if raw, ok := row["is_test"]; ok {
		if b, ok := raw.(bool); ok {
			return b
		}
	}
	lowerPath := strings.ToLower(relPath)
	if strings.HasSuffix(lowerPath, "_test.go") ||
		strings.Contains(lowerPath, ".test.") ||
		strings.Contains(lowerPath, ".spec.") ||
		strings.Contains(lowerPath, "/tests/") ||
		strings.Contains(lowerPath, "/__tests__/") ||
		strings.HasPrefix(lowerPath, "tests/") ||
		strings.HasPrefix(lowerPath, "test_") {
		return true
	}
	return strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Benchmark") || strings.HasPrefix(name, "test_")
}

func deriveExported(row map[string]any, language, name string) bool {
	if raw, ok := row["exported"]; ok {
		if b, ok := raw.(bool); ok {
			return b
		}
	}
	if name == "" {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(language), "go") {
		for _, r := range name {
			return unicode.IsUpper(r)
		}
	}
	return !strings.HasPrefix(name, "_")
}

func decodeSymbolRecord(row map[string]any, uidKey, fallbackRepoID string) sdkcg.SymbolRecord {
	uid := strings.TrimSpace(querycontract.StringVal(row, uidKey))
	if uid == "" {
		uid = strings.TrimSpace(querycontract.StringVal(row, "uid"))
	}
	if uid == "" {
		uid = strings.TrimSpace(querycontract.StringVal(row, "id"))
	}
	name := strings.TrimSpace(querycontract.StringVal(row, "name"))
	relPath := strings.TrimSpace(querycontract.StringVal(row, "path"))
	lang := strings.TrimSpace(querycontract.StringVal(row, "language"))
	modPath := deriveModulePath(querycontract.StringVal(row, "module_path"), relPath)
	startLine := querycontract.IntVal(row, "start_line")
	if startLine < 1 {
		startLine = 1
	}
	endLine := querycontract.IntVal(row, "end_line")
	if endLine < startLine {
		endLine = startLine
	}
	repoID := strings.TrimSpace(querycontract.StringVal(row, "repo_id"))
	if repoID == "" {
		repoID = fallbackRepoID
	}
	return sdkcg.SymbolRecord{
		UID:         uid,
		Path:        relPath,
		Name:        name,
		Qualified:   deriveQualifiedName(querycontract.StringVal(row, "qualified_name"), modPath, name),
		Kind:        normalizeKind(querycontract.StringSliceVal(row, "labels")),
		Language:    lang,
		Extractor:   normalizeExtractor(querycontract.StringVal(row, "extractor")),
		Exported:    deriveExported(row, lang, name),
		IsTest:      deriveIsTest(row, relPath, name),
		StartLine:   startLine,
		EndLine:     endLine,
		Signature:   strings.TrimSpace(querycontract.StringVal(row, "signature")),
		Receiver:    strings.TrimSpace(querycontract.StringVal(row, "receiver")),
		ModulePath:  modPath,
		ContentHash: strings.TrimSpace(querycontract.StringVal(row, "content_hash")),
		RepoID:      repoID,
	}
}

func hostedTruthEnvelope(profile querycontract.QueryProfile, capability string, freshness querycontract.TruthFreshness, reason string) *querycontract.TruthEnvelope {
	truth := &querycontract.TruthEnvelope{
		Level:      querycontract.TruthLevelExact,
		Capability: capability,
		Profile:    profile,
		Basis:      querycontract.TruthBasisAuthoritativeGraph,
		Backend:    querycontract.GraphBackendNeo4j,
		Freshness:  freshness,
		Reason:     reason,
	}
	return truth
}

func hostedAuthzDeniedTruthEnvelope(profile querycontract.QueryProfile, capability, reason string) *querycontract.TruthEnvelope {
	return &querycontract.TruthEnvelope{
		Level:      querycontract.TruthLevelFallback,
		Capability: capability,
		Profile:    profile,
		Basis:      querycontract.TruthBasisAuthoritativeGraph,
		Backend:    querycontract.GraphBackendNeo4j,
		Freshness: querycontract.TruthFreshness{
			State:  querycontract.FreshnessUnavailable,
			Detail: "repository scope denied before graph read",
		},
		Reason: reason,
	}
}

func applyScanCapOmissions(truth *querycontract.TruthEnvelope, omissions []querycontract.TruthOmission) {
	if truth == nil || len(omissions) == 0 {
		return
	}
	truth.Level = querycontract.TruthLevelPartial
	truth.Truncated = true
	truth.Omissions = append(truth.Omissions, omissions...)
}

func toWireTruthEnvelope(t *querycontract.TruthEnvelope) *wirecontract.TruthEnvelope {
	if t == nil {
		return nil
	}
	var omissions []wirecontract.TruthOmission
	if len(t.Omissions) > 0 {
		omissions = make([]wirecontract.TruthOmission, 0, len(t.Omissions))
		for _, o := range t.Omissions {
			omissions = append(omissions, wirecontract.TruthOmission{
				Section: o.Section,
				Detail:  o.Detail,
				Total:   o.Total,
			})
		}
	}
	return &wirecontract.TruthEnvelope{
		Level:      wirecontract.TruthLevel(t.Level),
		Capability: t.Capability,
		Profile:    wirecontract.QueryProfile(t.Profile),
		Basis:      wirecontract.TruthBasis(t.Basis),
		Backend:    wirecontract.GraphBackend(t.Backend),
		Freshness: wirecontract.TruthFreshness{
			State:      wirecontract.FreshnessState(t.Freshness.State),
			ObservedAt: t.Freshness.ObservedAt,
			Detail:     t.Freshness.Detail,
			Cause:      wirecontract.FreshnessCause(t.Freshness.Cause),
		},
		Reason:    t.Reason,
		Truncated: t.Truncated,
		Omissions: omissions,
	}
}
