// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codequery

import (
	"context"
	"errors"
	"sort"

	"github.com/eshu-hq/eshu-api/internal/query/codedivergence"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

// divergenceMaxHydrateStats caps how many ranked fingerprint groups a single
// POST /api/v0/code/divergence/findings request hydrates while filling a
// post-suppression page, bounding worst-case latency on huge repositories.
const divergenceMaxHydrateStats = 2000

// collectDivergenceFindings hydrates ranked phase-one stats in bounded batches,
// applies suppression and assembly before paging, and slices [offset:offset+limit]
// over the surviving findings so pagination never returns short pages while
// surviving items remain and never skips findings between pages.
func (h *CodeHandler) collectDivergenceFindings(
	ctx context.Context,
	reader divergenceStore,
	req DivergenceFindingsRequest,
	kinds []codedivergence.Kind,
	ranked []codedivergence.GroupStat,
	wrapperRequested bool,
	displayLimit int,
) (divergenceFindingsData, error) {
	outlierRequested := kindsContainDivergenceKind(kinds, codedivergence.KindConventionOutlier)
	targetCount := req.Offset + displayLimit + 1
	batchSize := displayLimit * 2
	if batchSize < 32 {
		batchSize = 32
	}

	assembled := make([]codedivergence.Finding, 0, targetCount)
	suppressions := map[string]int{}
	mergeCounts := func(counts map[string]int) {
		for rule, count := range counts {
			suppressions[rule] += count
		}
	}

	wrapperEmitted := false
	cursor := 0
	for cursor < len(ranked) && cursor < divergenceMaxHydrateStats {
		end := cursor + batchSize
		if end > len(ranked) {
			end = len(ranked)
		}
		if end > divergenceMaxHydrateStats {
			end = divergenceMaxHydrateStats
		}
		batch := ranked[cursor:end]
		cursor = end

		batchFindings, batchWrapper, err := h.hydrateDivergenceBatch(
			ctx, reader, req, batch, wrapperRequested, mergeCounts,
		)
		if err != nil {
			return divergenceFindingsData{}, err
		}
		if batchWrapper {
			wrapperEmitted = true
		}
		assembled = append(assembled, batchFindings...)
		codedivergence.SortFindings(assembled)

		// StatScore(stat) = members * tokens is an upper bound on the
		// post-suppression score of any finding assembled from that stat.
		// Once the (offset+limit+1)-th surviving finding strictly outscores
		// the next unhydrated stat (and no wrapper graph expansion is
		// requested), no later stat can enter the requested page.
		if !wrapperRequested && len(assembled) >= targetCount && cursor < len(ranked) {
			if codedivergence.StatScore(ranked[cursor]) < assembled[targetCount-1].Score {
				break
			}
		}
	}

	statTruncated := len(assembled) > req.Offset+displayLimit || cursor < len(ranked)
	outlierEmitted := false
	outlierEvaluated := !outlierRequested
	if outlierRequested && !statTruncated {
		outlierEvaluated = true
		track, counts, err := h.assembleOutlierTrack(ctx, req.RepoID, req.IncludeTests)
		if err != nil {
			if errors.Is(err, querycontract.ErrGraphUnavailable) {
				suppressions[codedivergence.RuleOutlierGraphUnavailable]++
			} else {
				return divergenceFindingsData{}, err
			}
		} else {
			mergeCounts(counts)
			if len(track) > 0 {
				outlierEmitted = true
				assembled = append(assembled, track...)
			}
		}
	}

	totalFound := len(assembled)
	exhausted := cursor == len(ranked) && outlierEvaluated
	start := req.Offset
	if start > totalFound {
		start = totalFound
	}
	end := start + displayLimit
	if end > totalFound {
		end = totalFound
	}
	page := assembled[start:end]
	truncated := end < totalFound || !exhausted

	findings := make([]map[string]any, 0, len(page))
	for _, finding := range page {
		findings = append(findings, codedivergence.ResultMap(finding))
	}
	return divergenceFindingsData{
		findings:       findings,
		suppressions:   suppressions,
		truncated:      truncated,
		consumed:       len(page),
		totalFound:     totalFound,
		exactTotal:     exhausted,
		wrapperEmitted: wrapperEmitted,
		outlierEmitted: outlierEmitted,
	}, nil
}

func (h *CodeHandler) hydrateDivergenceBatch(
	ctx context.Context,
	reader divergenceStore,
	req DivergenceFindingsRequest,
	window []codedivergence.GroupStat,
	wrapperRequested bool,
	mergeCounts func(map[string]int),
) ([]codedivergence.Finding, bool, error) {
	byKind := map[codedivergence.Kind][]string{}
	for _, stat := range window {
		byKind[stat.Kind] = append(byKind[stat.Kind], stat.Fingerprint)
	}
	memberLookup := make(map[codedivergence.Kind]map[string][]codedivergence.Member, len(byKind))
	driftedRows := map[string]codedivergence.DriftedRow{}
	for kind, fingerprints := range byKind {
		if kind == codedivergence.KindWrapperBypass {
			members, err := reader.DivergenceMembers(ctx, req.RepoID, codedivergence.KindExact, fingerprints)
			if err != nil {
				return nil, false, err
			}
			memberLookup[kind] = members
			continue
		}
		if kind == codedivergence.KindDrifted {
			rows, err := reader.DriftedFindingRows(ctx, req.RepoID, fingerprints)
			if err != nil {
				return nil, false, err
			}
			for id, row := range rows {
				driftedRows[id] = row
			}
			continue
		}
		members, err := reader.DivergenceMembers(ctx, req.RepoID, kind, fingerprints)
		if err != nil {
			return nil, false, err
		}
		memberLookup[kind] = members
	}

	assembled := make([]codedivergence.Finding, 0, len(window))
	byKindGroups := map[codedivergence.Kind][]codedivergence.Group{}
	wrapperNominations := map[string][]codedivergence.Member{}
	for _, stat := range window {
		if stat.Kind == codedivergence.KindDrifted {
			continue
		}
		members := memberLookup[stat.Kind][stat.Fingerprint]
		if wrapperRequested && (stat.Kind == codedivergence.KindExact || stat.Kind == codedivergence.KindWrapperBypass) {
			survivors, counts, shaped := codedivergence.WrapperFamilySurvivors(members, req.IncludeTests)
			mergeCounts(counts)
			if shaped {
				wrapperNominations[stat.Fingerprint] = survivors
				continue
			}
			if stat.Kind == codedivergence.KindWrapperBypass {
				mergeCounts(map[string]int{codedivergence.RuleNotWrapperFamily: len(members)})
				continue
			}
		}
		byKindGroups[stat.Kind] = append(byKindGroups[stat.Kind], codedivergence.Group{
			Fingerprint: stat.Fingerprint,
			Members:     members,
		})
	}
	for kind, kindGroups := range byKindGroups {
		page, counts := codedivergence.AssemblePage(req.RepoID, kind, kindGroups, req.IncludeTests)
		mergeCounts(counts)
		assembled = append(assembled, page...)
	}

	wrapperEmitted := false
	if len(wrapperNominations) > 0 {
		nominated := make([]string, 0, len(wrapperNominations))
		for fingerprint := range wrapperNominations {
			nominated = append(nominated, fingerprint)
		}
		sort.Strings(nominated)
		for _, fingerprint := range nominated {
			track, counts, err := h.assembleWrapperTrack(ctx, req.RepoID, wrapperNominations[fingerprint], req.IncludeTests)
			if err != nil {
				if wrapperGraphUnavailable(err) {
					mergeCounts(map[string]int{codedivergence.RuleWrapperGraphUnavailable: len(wrapperNominations[fingerprint])})
					continue
				}
				return nil, false, err
			}
			mergeCounts(counts)
			if len(track) > 0 {
				wrapperEmitted = true
			}
			assembled = append(assembled, track...)
		}
	}

	for _, stat := range window {
		if stat.Kind != codedivergence.KindDrifted {
			continue
		}
		row, ok := driftedRows[stat.Fingerprint]
		if !ok {
			continue
		}
		finding, ok := codedivergence.AssembleDriftedFinding(req.RepoID, row, req.IncludeTests)
		mergeCounts(finding.Suppressions)
		if !ok {
			continue
		}
		assembled = append(assembled, finding)
	}
	return assembled, wrapperEmitted, nil
}
