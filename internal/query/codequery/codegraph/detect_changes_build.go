// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"fmt"
	"sort"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

func groupCallersByTarget(
	callerRows []map[string]any,
	perTargetCap int,
) (map[string][]sdkcg.TraversalHit, map[string]bool, bool) {
	rawByTarget := make(map[string][]map[string]any)
	for _, row := range callerRows {
		targetUID := strings.TrimSpace(querycontract.StringVal(row, "target_uid"))
		if targetUID == "" {
			continue
		}
		rawByTarget[targetUID] = append(rawByTarget[targetUID], row)
	}

	byTarget := make(map[string][]sdkcg.TraversalHit, len(rawByTarget))
	truncatedTargets := make(map[string]bool)
	anyScanTruncated := false
	for targetUID, rows := range rawByTarget {
		if perTargetCap > 0 && len(rows) > perTargetCap {
			rows = rows[:perTargetCap]
			truncatedTargets[targetUID] = true
			anyScanTruncated = true
		}
		hits := make([]sdkcg.TraversalHit, 0, len(rows))
		for _, row := range rows {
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
			hits = append(hits, sdkcg.TraversalHit{
				Symbol:           sym,
				Depth:            depth,
				ResolutionMethod: normalizeResolutionMethod(querycontract.StringVal(row, "resolution_method")),
				CallLine:         callLine,
			})
		}
		byTarget[targetUID] = hits
	}
	return byTarget, truncatedTargets, anyScanTruncated
}

func buildDetectChangesData(
	req sdkcg.DetectChangesRequest,
	repoID string,
	changedFiles []sdkcg.ChangedFile,
	attributed []sdkcg.SymbolRecord,
	byTarget map[string][]sdkcg.TraversalHit,
	truncatedTargets map[string]bool,
	maxCallers int,
	limit int,
	offset int,
) (sdkcg.DetectChangesData, []string) {
	allImpacts := make([]sdkcg.ChangedSymbolImpact, 0, len(attributed))
	directProdSet := map[string]struct{}{}
	allProdSet := map[string]struct{}{}
	crossModuleSet := map[string]struct{}{}
	testMap := map[string]sdkcg.SymbolRecord{}
	crossRepoMap := map[string]sdkcg.TraversalHit{}
	impactedRepoSet := map[string]struct{}{}
	if len(changedFiles) > 0 {
		impactedRepoSet[repoID] = struct{}{}
	}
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
		truncatedCallers := truncatedTargets[sym.UID]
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
