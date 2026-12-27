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
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// DetectChanges executes the hosted Neo4j + Postgres change-impact analysis for
// req and returns a validated DetectChangesData payload and hosted TruthEnvelope.
func DetectChanges(ctx context.Context, deps Dependencies, req sdkcg.DetectChangesRequest) (DetectChangesResult, error) {
	if err := sdkcg.ValidateDetectChangesRequest(req); err != nil {
		return DetectChangesResult{}, err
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
		truth := hostedTruthEnvelope(profile, sdkcg.CapabilityHostedDetectChanges, deps.now().Format(time.RFC3339),
			"caller repository scope does not grant access to the requested repository")
		return DetectChangesResult{Data: data, Truth: truth, AuthzDenied: true}, nil
	}

	observedAt := deps.resolveObservedAt(ctx, repoID)
	changedPaths := uniqueChangedPaths(changedFiles)

	var attributed []sdkcg.SymbolRecord
	if len(changedPaths) > 0 {
		cypher, params := BuildChangedFileSymbolsCypher(repoID, changedPaths, deps.Access)
		graphStart := time.Now()
		rows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: changed file symbols query: %w", err)
		}
		attributed = attributeChangedSymbols(rows, changedFiles, repoID)
	}

	var callerRows []map[string]any
	if len(attributed) > 0 {
		uids := make([]string, 0, len(attributed))
		for _, sym := range attributed {
			uids = append(uids, sym.UID)
		}
		cypher, params := BuildUpstreamCallersCypher(uids, maxDepth, maxCallers, deps.Access)
		graphStart := time.Now()
		rows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: upstream callers query: %w", err)
		}
		callerRows = rows
	}

	data, impactedRepos := buildDetectChangesData(req, repoID, changedFiles, attributed, callerRows, maxCallers, limit, offset)

	if len(impactedRepos) > 0 {
		cypher, params := BuildAffectedServicesCypher(impactedRepos, deps.Access)
		graphStart := time.Now()
		svcRows, err := deps.Graph.Run(ctx, cypher, params)
		querycontract.ObserveGraph(ctx, time.Since(graphStart))
		if err != nil {
			return DetectChangesResult{}, fmt.Errorf("codegraph: affected services query: %w", err)
		}
		data.AffectedServices = extractAffectedServices(svcRows)
	}

	truth := hostedTruthEnvelope(
		profile,
		sdkcg.CapabilityHostedDetectChanges,
		observedAt,
		"attributed changed files and bounded upstream call-graph blast radius from authoritative Neo4j graph",
	)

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

func buildDetectChangesData(
	req sdkcg.DetectChangesRequest,
	repoID string,
	changedFiles []sdkcg.ChangedFile,
	attributed []sdkcg.SymbolRecord,
	callerRows []map[string]any,
	maxCallers int,
	limit int,
	offset int,
) (sdkcg.DetectChangesData, []string) {
	byTarget := make(map[string][]sdkcg.TraversalHit, len(attributed))
	for _, row := range callerRows {
		targetUID := strings.TrimSpace(querycontract.StringVal(row, "target_uid"))
		if targetUID == "" {
			continue
		}
		sym := decodeSymbolRecord(row, "caller_uid", "")
		if sym.UID == "" {
			continue
		}
		depth := querycontract.IntVal(row, "depth")
		if depth < 1 {
			depth = 1
		}
		callLine := querycontract.IntVal(row, "call_line")
		if callLine < 0 {
			callLine = 0
		}
		byTarget[targetUID] = append(byTarget[targetUID], sdkcg.TraversalHit{
			Symbol:           sym,
			Depth:            depth,
			ResolutionMethod: normalizeResolutionMethod(querycontract.StringVal(row, "resolution_method")),
			CallLine:         callLine,
		})
	}

	allImpacts := make([]sdkcg.ChangedSymbolImpact, 0, len(attributed))
	directProdSet := map[string]struct{}{}
	allProdSet := map[string]struct{}{}
	crossModuleSet := map[string]struct{}{}
	testMap := map[string]sdkcg.SymbolRecord{}
	crossRepoMap := map[string]sdkcg.TraversalHit{}
	impactedRepoSet := map[string]struct{}{repoID: {}}
	exportedTouched := 0

	for _, sym := range attributed {
		if sym.Exported {
			exportedTouched++
		}
		hits := deduplicateHits(byTarget[sym.UID])
		prodHits := make([]sdkcg.TraversalHit, 0, len(hits))
		testHits := make([]sdkcg.TraversalHit, 0)
		for _, h := range hits {
			if h.Symbol.RepoID != "" {
				impactedRepoSet[h.Symbol.RepoID] = struct{}{}
			}
			if h.Symbol.IsTest {
				testHits = append(testHits, h)
				testMap[h.Symbol.UID] = h.Symbol
				continue
			}
			prodHits = append(prodHits, h)
			allProdSet[h.Symbol.UID] = struct{}{}
			if h.Depth == 1 {
				directProdSet[h.Symbol.UID] = struct{}{}
			}
			if h.Symbol.ModulePath != sym.ModulePath || (h.Symbol.RepoID != "" && h.Symbol.RepoID != repoID) {
				crossModuleSet[h.Symbol.UID] = struct{}{}
			}
			if h.Symbol.RepoID != "" && h.Symbol.RepoID != repoID {
				prev, exists := crossRepoMap[h.Symbol.UID]
				if !exists || h.Depth < prev.Depth {
					crossRepoMap[h.Symbol.UID] = h
				}
			}
		}

		totalCallers := len(prodHits) + len(testHits)
		truncatedCallers := false
		if len(prodHits) > maxCallers {
			prodHits = prodHits[:maxCallers]
			truncatedCallers = true
		}
		allImpacts = append(allImpacts, sdkcg.ChangedSymbolImpact{
			Symbol:           sym,
			Callers:          prodHits,
			AffectedTests:    testHits,
			TotalCallers:     totalCallers,
			CallersTruncated: truncatedCallers,
		})
	}

	affectedTests := sortedSymbols(testMap)
	crossRepoCallers := sortedTraversalHits(crossRepoMap)
	summary := sdkcg.DetectChangesSummary{
		ChangedFilesCount:   len(changedFiles),
		ChangedSymbolsCount: len(allImpacts),
		DirectCallersCount:  len(directProdSet),
		TotalCallersCount:   len(allProdSet),
		AffectedTestsCount:  len(affectedTests),
		ExportedTouched:     exportedTouched,
		CrossModuleCallers:  len(crossModuleSet),
	}
	risk, riskReasons := classifyChangeRisk(summary, len(crossRepoCallers))

	total := len(allImpacts)
	paged := []sdkcg.ChangedSymbolImpact{}
	if offset < total {
		end := offset + limit
		if end > total {
			end = total
		}
		paged = allImpacts[offset:end]
	}
	truncated := offset+len(paged) < total
	var nextOffset *int
	if truncated {
		v := offset + len(paged)
		nextOffset = &v
	}

	impactedRepos := make([]string, 0, len(impactedRepoSet))
	for id := range impactedRepoSet {
		impactedRepos = append(impactedRepos, id)
	}
	sort.Strings(impactedRepos)

	data := sdkcg.DetectChangesData{
		Store:            sdkcg.StoreNeo4j,
		FileListTruth:    sdkcg.FileListTruthExact,
		BaseRef:          strings.TrimSpace(req.BaseRef),
		Staged:           req.Staged,
		Risk:             risk,
		RiskReasons:      riskReasons,
		Summary:          summary,
		ChangedFiles:     changedFiles,
		ChangedSymbols:   paged,
		AffectedTests:    affectedTests,
		Count:            len(paged),
		Total:            total,
		Limit:            limit,
		Offset:           offset,
		Truncated:        truncated,
		NextOffset:       nextOffset,
		CrossRepoCallers: crossRepoCallers,
	}
	return data, impactedRepos
}

func emptyDetectChangesData(req sdkcg.DetectChangesRequest, changedFiles []sdkcg.ChangedFile, limit, offset int) sdkcg.DetectChangesData {
	return sdkcg.DetectChangesData{
		Store:          sdkcg.StoreNeo4j,
		FileListTruth:  sdkcg.FileListTruthExact,
		BaseRef:        strings.TrimSpace(req.BaseRef),
		Staged:         req.Staged,
		Risk:           sdkcg.RiskLow,
		RiskReasons:    []string{},
		Summary:        sdkcg.DetectChangesSummary{ChangedFilesCount: len(changedFiles)},
		ChangedFiles:   changedFiles,
		ChangedSymbols: []sdkcg.ChangedSymbolImpact{},
		AffectedTests:  []sdkcg.SymbolRecord{},
		Count:          0,
		Total:          0,
		Limit:          limit,
		Offset:         offset,
		Truncated:      false,
	}
}

func deduplicateHits(hits []sdkcg.TraversalHit) []sdkcg.TraversalHit {
	best := make(map[string]sdkcg.TraversalHit, len(hits))
	for _, h := range hits {
		prev, exists := best[h.Symbol.UID]
		if !exists || h.Depth < prev.Depth {
			best[h.Symbol.UID] = h
		}
	}
	return sortedTraversalHits(best)
}

func sortedTraversalHits(m map[string]sdkcg.TraversalHit) []sdkcg.TraversalHit {
	if len(m) == 0 {
		return nil
	}
	out := make([]sdkcg.TraversalHit, 0, len(m))
	for _, h := range m {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Depth != out[j].Depth {
			return out[i].Depth < out[j].Depth
		}
		if out[i].Symbol.RepoID != out[j].Symbol.RepoID {
			return out[i].Symbol.RepoID < out[j].Symbol.RepoID
		}
		if out[i].Symbol.Path != out[j].Symbol.Path {
			return out[i].Symbol.Path < out[j].Symbol.Path
		}
		return out[i].Symbol.UID < out[j].Symbol.UID
	})
	return out
}

func sortedSymbols(m map[string]sdkcg.SymbolRecord) []sdkcg.SymbolRecord {
	out := make([]sdkcg.SymbolRecord, 0, len(m))
	for _, s := range m {
		out = append(out, s)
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

func classifyChangeRisk(summary sdkcg.DetectChangesSummary, crossRepoCount int) (string, []string) {
	reasons := make([]string, 0, 5)
	high := false
	medium := false

	if crossRepoCount > 0 {
		high = true
		reasons = append(reasons, fmt.Sprintf("cross-repository callers impacted (%d)", crossRepoCount))
	}
	if summary.TotalCallersCount >= 10 {
		high = true
		reasons = append(reasons, fmt.Sprintf("high upstream fan-in (%d callers)", summary.TotalCallersCount))
	}
	if summary.ExportedTouched >= 3 {
		high = true
		reasons = append(reasons, fmt.Sprintf("multiple exported symbols touched (%d)", summary.ExportedTouched))
	} else if summary.ExportedTouched > 0 {
		medium = true
		reasons = append(reasons, fmt.Sprintf("exported symbol touched (%d)", summary.ExportedTouched))
	}
	if summary.CrossModuleCallers >= 5 {
		high = true
		reasons = append(reasons, fmt.Sprintf("wide cross-module blast radius (%d callers)", summary.CrossModuleCallers))
	} else if summary.CrossModuleCallers > 0 {
		medium = true
		reasons = append(reasons, fmt.Sprintf("cross-module callers impacted (%d)", summary.CrossModuleCallers))
	}
	if summary.DirectCallersCount > 0 {
		medium = true
		reasons = append(reasons, fmt.Sprintf("direct callers impacted (%d)", summary.DirectCallersCount))
	}
	if !high && !medium && summary.ChangedSymbolsCount >= 5 {
		medium = true
		reasons = append(reasons, fmt.Sprintf("multiple symbols modified (%d)", summary.ChangedSymbolsCount))
	}
	if high {
		return sdkcg.RiskHigh, reasons
	}
	if medium {
		return sdkcg.RiskMedium, reasons
	}
	return sdkcg.RiskLow, reasons
}

func extractAffectedServices(rows []map[string]any) []string {
	if len(rows) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(rows))
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(querycontract.StringVal(row, "service_name"))
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}
