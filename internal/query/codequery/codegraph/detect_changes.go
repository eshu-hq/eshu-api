// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// DetectChanges executes the hosted Neo4j + Postgres change-impact analysis for
// req and returns a validated DetectChangesData payload and hosted TruthEnvelope.
func DetectChanges(ctx context.Context, deps Dependencies, req sdkcg.DetectChangesRequest) (DetectChangesResult, error) {
	if err := sdkcg.ValidateDetectChangesRequest(req); err != nil {
		return DetectChangesResult{}, err
	}
	if err := ValidateHostedDetectChangesRequest(req); err != nil {
		return DetectChangesResult{}, err
	}
	if _, err := fields.Parse(req.Fields); err != nil {
		return DetectChangesResult{}, fmt.Errorf("%w: %w", sdkcg.ErrInvalidArgument, err)
	}
	repoID := strings.TrimSpace(req.RepoID)
	if repoID == "" {
		return DetectChangesResult{}, fmt.Errorf("%w: repo_id is required", sdkcg.ErrInvalidArgument)
	}
	if deps.Graph == nil {
		return DetectChangesResult{}, ErrGraphUnavailable
	}

	maxDepth := req.MaxDepth
	if maxDepth == 0 {
		maxDepth = sdkcg.DefaultDetectChangesMaxDepth
	}
	maxCallers := req.MaxCallersPerSymbol
	if maxCallers == 0 {
		maxCallers = sdkcg.DefaultMaxCallersPerSymbol
	}
	limit := req.Limit
	if limit == 0 {
		limit = sdkcg.DefaultDetectChangesLimit
	}
	offset := req.Offset

	changedFiles := normalizeChangedFiles(req.ChangedFiles)
	profile := deps.effectiveProfile()

	if !deps.allowsRepository(repoID) {
		data := emptyDetectChangesData(req, changedFiles, limit, offset)
		truth := hostedAuthzDeniedTruthEnvelope(profile, sdkcg.CapabilityHostedDetectChanges,
			"caller repository scope does not grant access to the requested repository")
		if err := sdkcg.ValidateDetectChangesData(data); err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: response validation failed: %w", err)
		}
		if err := sdkcg.ValidateDetectChangesTruth(toWireTruthEnvelope(truth), sdkcg.StoreNeo4j); err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: truth validation failed: %w", err)
		}
		return DetectChangesResult{Data: data, Truth: truth, AuthzDenied: true}, nil
	}

	freshness := deps.resolveFreshness(ctx, repoID)
	changedPaths := uniqueChangedPaths(changedFiles)
	var scanOmissions []querycontract.TruthOmission

	var attributed []sdkcg.SymbolRecord
	if len(changedPaths) > 0 {
		cypher, params := BuildChangedFileSymbolsCypher(repoID, changedPaths, deps.Access)
		graphStart := time.Now()
		rows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: changed file symbols query: %w", err)
		}
		if len(rows) > changedFileSymbolScanLimit {
			rows = rows[:changedFileSymbolScanLimit]
			scanOmissions = append(scanOmissions, querycontract.TruthOmission{
				Section: "changed_symbols",
				Detail:  omissionDetailScanCap,
				Total:   changedFileSymbolScanLimit,
			})
		}
		attributed = attributeChangedSymbols(rows, changedFiles, repoID)
	}

	var (
		byTarget         map[string][]sdkcg.TraversalHit
		truncatedTargets map[string]bool
	)
	if len(attributed) > 0 {
		uids := make([]string, 0, len(attributed))
		for _, sym := range attributed {
			uids = append(uids, sym.UID)
		}
		perTargetCap := upstreamPerTargetCap(len(uids), maxCallers)
		cypher, params := BuildUpstreamCallersCypher(uids, maxDepth, maxCallers, deps.Access)
		graphStart := time.Now()
		rows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: upstream callers query: %w", err)
		}
		var callersScanTruncated bool
		byTarget, truncatedTargets, callersScanTruncated = groupCallersByTarget(rows, perTargetCap)
		if callersScanTruncated {
			scanOmissions = append(scanOmissions, querycontract.TruthOmission{
				Section: "upstream_callers",
				Detail:  omissionDetailScanCap,
				Total:   perTargetCap,
			})
		}
	}

	data, impactedRepos := buildDetectChangesData(
		req, repoID, changedFiles, attributed, byTarget, truncatedTargets, maxCallers, limit, offset,
	)

	if len(impactedRepos) > 0 {
		cypher, params := BuildAffectedServicesCypher(impactedRepos, deps.Access)
		graphStart := time.Now()
		svcRows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: affected services query: %w", err)
		}
		if len(svcRows) > affectedServiceScanLimit {
			svcRows = svcRows[:affectedServiceScanLimit]
			scanOmissions = append(scanOmissions, querycontract.TruthOmission{
				Section: "affected_services",
				Detail:  omissionDetailScanCap,
				Total:   affectedServiceScanLimit,
			})
		}
		data.AffectedServices = extractAffectedServices(svcRows)
	}

	truth := hostedTruthEnvelope(
		profile,
		sdkcg.CapabilityHostedDetectChanges,
		freshness,
		"attributed changed files and bounded upstream call-graph blast radius from authoritative Neo4j graph",
	)
	applyScanCapOmissions(truth, scanOmissions)

	if err := sdkcg.ValidateDetectChangesData(data); err != nil {
		return DetectChangesResult{}, fmt.Errorf("codegraph: response validation failed: %w", err)
	}
	if err := sdkcg.ValidateDetectChangesTruth(toWireTruthEnvelope(truth), sdkcg.StoreNeo4j); err != nil {
		return DetectChangesResult{}, fmt.Errorf("codegraph: truth validation failed: %w", err)
	}
	return DetectChangesResult{Data: data, Truth: truth}, nil
}

func normalizeChangedFiles(in []sdkcg.ChangedFile) []sdkcg.ChangedFile {
	out := make([]sdkcg.ChangedFile, 0, len(in))
	for _, cf := range in {
		ranges := cf.Ranges
		if ranges == nil {
			ranges = []sdkcg.LineRange{}
		}
		out = append(out, sdkcg.ChangedFile{
			Path:   strings.TrimSpace(cf.Path),
			Status: cf.Status,
			Ranges: ranges,
		})
	}
	return out
}

func uniqueChangedPaths(files []sdkcg.ChangedFile) []string {
	seen := make(map[string]struct{}, len(files))
	out := make([]string, 0, len(files))
	for _, f := range files {
		if _, ok := seen[f.Path]; ok {
			continue
		}
		seen[f.Path] = struct{}{}
		out = append(out, f.Path)
	}
	sort.Strings(out)
	return out
}

func attributeChangedSymbols(rows []map[string]any, files []sdkcg.ChangedFile, repoID string) []sdkcg.SymbolRecord {
	fileByPath := make(map[string][]sdkcg.ChangedFile, len(files))
	for _, f := range files {
		fileByPath[f.Path] = append(fileByPath[f.Path], f)
	}
	seen := make(map[string]struct{}, len(rows))
	out := make([]sdkcg.SymbolRecord, 0, len(rows))
	for _, row := range rows {
		sym := decodeSymbolRecord(row, "uid", repoID)
		if sym.UID == "" {
			continue
		}
		if _, dup := seen[sym.UID]; dup {
			continue
		}
		matches := fileByPath[sym.Path]
		if !symbolOverlapsAnyChange(sym, matches) {
			continue
		}
		seen[sym.UID] = struct{}{}
		out = append(out, sym)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		if out[i].StartLine != out[j].StartLine {
			return out[i].StartLine < out[j].StartLine
		}
		return out[i].UID < out[j].UID
	})
	return out
}

func symbolOverlapsAnyChange(sym sdkcg.SymbolRecord, files []sdkcg.ChangedFile) bool {
	for _, cf := range files {
		if len(cf.Ranges) == 0 {
			return true
		}
		for _, r := range cf.Ranges {
			if r.Start <= sym.EndLine && r.End >= sym.StartLine {
				return true
			}
		}
	}
	return false
}
