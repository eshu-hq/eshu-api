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

const (
	// divergenceFindingsMaxStatGroups bounds how many ranked phase-one stat
	// groups a single findings request hydrates across batches.
	divergenceFindingsMaxStatGroups = divergenceReportMaxGroupsPerKind * 4
	// divergenceFindingsWrapperStatCap bounds the fixed ranked stat prefix
	// eligible for wrapper-family qualification. Keeping this constant
	// independent of req.Offset and displayLimit guarantees every page
	// evaluates the exact same wrapper candidates, preventing newly qualified
	// wrappers from inserting before the offset and duplicating/skipping items.
	divergenceFindingsWrapperStatCap = 64
	// divergenceFindingsWrapperFamilyCap bounds how many nominated wrapper
	// families within divergenceFindingsWrapperStatCap are qualified via graph
	// queries, independent of req.Offset and displayLimit for deterministic
	// cross-page pagination.
	divergenceFindingsWrapperFamilyCap = 32
)

type wrapperQualificationBudget struct {
	remaining int
	capped    bool
}

type wrapperNomination struct {
	fingerprint string
	score       int
	survivors   []codedivergence.Member
}

// nextStatCannotBeatThreshold reports whether the next ranked non-wrapper stat
// (and every subsequent stat in score-desc, id-asc order) cannot outrank
// threshold even with zero suppression.
func nextStatCannotBeatThreshold(repoID string, next codedivergence.GroupStat, threshold codedivergence.Finding) bool {
	nextScore := codedivergence.StatScore(next)
	if nextScore != threshold.Score {
		return nextScore < threshold.Score
	}
	return codedivergence.StatID(repoID, next.Kind, next.Fingerprint) > threshold.ID
}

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
	wrapperOnly := len(kinds) == 1 && kinds[0] == codedivergence.KindWrapperBypass
	targetCount := req.Offset + displayLimit + 1
	batchSize := displayLimit * 2
	if batchSize < 32 {
		batchSize = 32
	}

	statCap := len(ranked)
	if statCap > divergenceFindingsMaxStatGroups {
		statCap = divergenceFindingsMaxStatGroups
	}

	assembled := make([]codedivergence.Finding, 0, min(targetCount, statCap))
	suppressions := map[string]int{}
	mergeCounts := func(counts map[string]int) {
		for rule, count := range counts {
			suppressions[rule] += count
		}
	}

	wrapperBudget := &wrapperQualificationBudget{remaining: divergenceFindingsWrapperFamilyCap}
	totalStatSurvivors := 0
	cursor := 0
	for cursor < statCap {
		end := cursor + batchSize
		if wrapperRequested && cursor < divergenceFindingsWrapperStatCap {
			// Hydrate the entire fixed wrapper-eligible prefix in one window so
			// wrapper nomination ranking and family capping are identical for
			// every (offset, limit) page request.
			end = divergenceFindingsWrapperStatCap
		}
		if end > statCap {
			end = statCap
		}
		batch := ranked[cursor:end]
		cursor = end

		batchFindings, err := h.hydrateDivergenceBatch(
			ctx, reader, req, batch, wrapperRequested, wrapperBudget, mergeCounts,
		)
		if err != nil {
			return divergenceFindingsData{}, err
		}
		totalStatSurvivors += len(batchFindings)
		assembled = append(assembled, batchFindings...)
		codedivergence.SortFindings(assembled)
		if len(assembled) > targetCount {
			assembled = assembled[:targetCount]
		}

		if wrapperRequested && cursor >= divergenceFindingsWrapperStatCap {
			wrapperBudget.remaining = 0
			if cursor < len(ranked) {
				wrapperBudget.capped = true
			}
		}

		if wrapperOnly && wrapperBudget.capped {
			break
		}

		// StatScore(stat) = members * tokens is an upper bound on the
		// post-suppression score of any non-wrapper finding assembled from
		// that stat, whereas wrapper-bypass findings score on the target's
		// direct callers (unbounded by the thin wrapper stat). Wrapper
		// qualification is restricted to the fixed prefix
		// [0, divergenceFindingsWrapperStatCap) and fixed family cap
		// divergenceFindingsWrapperFamilyCap independent of offset and limit,
		// so once cursor passes that prefix (or wrapper qualification is
		// disabled/capped) and no later non-wrapper stat can outrank
		// assembled[targetCount-1], early-stop fires cleanly with deterministic
		// cross-page ordering.
		if cursor < statCap && len(assembled) >= targetCount {
			wrapperCanExpand := wrapperRequested && cursor < divergenceFindingsWrapperStatCap && wrapperBudget.remaining > 0 && !wrapperBudget.capped
			if !wrapperCanExpand && nextStatCannotBeatThreshold(req.RepoID, ranked[cursor], assembled[targetCount-1]) {
				break
			}
		}
	}

	statTruncated := totalStatSurvivors > req.Offset+displayLimit || cursor < len(ranked)
	outlierEvaluated := !outlierRequested
	totalFound := totalStatSurvivors
	if outlierRequested && !statTruncated {
		track, counts, err := h.assembleOutlierTrack(ctx, req.RepoID, req.IncludeTests)
		if err != nil {
			if errors.Is(err, querycontract.ErrGraphUnavailable) {
				suppressions[codedivergence.RuleOutlierGraphUnavailable]++
			} else {
				return divergenceFindingsData{}, err
			}
		} else {
			outlierEvaluated = true
			mergeCounts(counts)
			if len(track) > 0 {
				totalFound += len(track)
				// Preserve already-emitted stat pages when outliers were
				// deferred to the tail page, while sorting the entire
				// un-emitted tail (or the full slice from offset 0) in
				// score-descending order before slicing the page.
				tailStart := 0
				if len(assembled) > displayLimit {
					tailStart = ((len(assembled) - 1) / displayLimit) * displayLimit
					if tailStart > req.Offset {
						tailStart = req.Offset
					}
				}
				assembled = append(assembled, track...)
				codedivergence.SortFindings(assembled[tailStart:])
			}
		}
	}

	exhausted := cursor == len(ranked) && !wrapperBudget.capped && outlierEvaluated && suppressions[codedivergence.RuleWrapperGraphUnavailable] == 0
	start := req.Offset
	if start > len(assembled) {
		start = len(assembled)
	}
	end := start + displayLimit
	if end > len(assembled) {
		end = len(assembled)
	}
	page := assembled[start:end]
	hasNextPage := req.Offset+len(page) < totalFound
	truncated := hasNextPage || cursor < len(ranked) || wrapperBudget.capped

	wrapperEmitted := false
	outlierEmitted := false
	findings := make([]map[string]any, 0, len(page))
	for _, finding := range page {
		if finding.Kind == codedivergence.KindWrapperBypass {
			wrapperEmitted = true
		}
		if finding.Kind == codedivergence.KindConventionOutlier {
			outlierEmitted = true
		}
		findings = append(findings, codedivergence.ResultMap(finding))
	}
	return divergenceFindingsData{
		findings:       findings,
		suppressions:   suppressions,
		truncated:      truncated,
		hasMore:        hasNextPage,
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
	wrapperBudget *wrapperQualificationBudget,
	mergeCounts func(map[string]int),
) ([]codedivergence.Finding, error) {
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
				return nil, err
			}
			memberLookup[kind] = members
			continue
		}
		if kind == codedivergence.KindDrifted {
			rows, err := reader.DriftedFindingRows(ctx, req.RepoID, fingerprints)
			if err != nil {
				return nil, err
			}
			for id, row := range rows {
				driftedRows[id] = row
			}
			continue
		}
		members, err := reader.DivergenceMembers(ctx, req.RepoID, kind, fingerprints)
		if err != nil {
			return nil, err
		}
		memberLookup[kind] = members
	}

	assembled := make([]codedivergence.Finding, 0, len(window))
	byKindGroups := map[codedivergence.Kind][]codedivergence.Group{}
	wrapperNominations := map[string]wrapperNomination{}
	for _, stat := range window {
		if stat.Kind == codedivergence.KindDrifted {
			continue
		}
		members := memberLookup[stat.Kind][stat.Fingerprint]
		if wrapperRequested && (stat.Kind == codedivergence.KindExact || stat.Kind == codedivergence.KindWrapperBypass) {
			survivors, counts, shaped := codedivergence.WrapperFamilySurvivors(members, req.IncludeTests)
			mergeCounts(counts)
			if shaped {
				if wrapperBudget != nil && wrapperBudget.remaining <= 0 {
					wrapperBudget.capped = true
					continue
				}
				score := codedivergence.StatScore(stat)
				if prev, exists := wrapperNominations[stat.Fingerprint]; !exists || score > prev.score {
					wrapperNominations[stat.Fingerprint] = wrapperNomination{
						fingerprint: stat.Fingerprint,
						score:       score,
						survivors:   survivors,
					}
				}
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

	if len(wrapperNominations) > 0 {
		nominated := make([]wrapperNomination, 0, len(wrapperNominations))
		for _, nom := range wrapperNominations {
			nominated = append(nominated, nom)
		}
		sort.Slice(nominated, func(i, j int) bool {
			if nominated[i].score != nominated[j].score {
				return nominated[i].score > nominated[j].score
			}
			return nominated[i].fingerprint < nominated[j].fingerprint
		})
		for _, nom := range nominated {
			if wrapperBudget != nil {
				if wrapperBudget.remaining <= 0 {
					wrapperBudget.capped = true
					break
				}
				wrapperBudget.remaining--
			}
			track, counts, err := h.assembleWrapperTrack(ctx, req.RepoID, nom.survivors, req.IncludeTests)
			if err != nil {
				if wrapperGraphUnavailable(err) {
					mergeCounts(map[string]int{codedivergence.RuleWrapperGraphUnavailable: len(nom.survivors)})
					continue
				}
				return nil, err
			}
			mergeCounts(counts)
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
	return assembled, nil
}
