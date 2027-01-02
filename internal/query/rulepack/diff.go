// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	sdkrulepack "github.com/eshu-hq/eshu-sdk/rulepack"
	"github.com/eshu-hq/eshu-sdk/rulepack/evaluator"
)

func collectPackFactKinds(packs ...sdkrulepack.Pack) []string {
	seen := map[string]struct{}{}
	out := make([]string, 0)
	for _, p := range packs {
		for _, in := range p.Inputs {
			kind := strings.TrimSpace(in.FactKind)
			if kind == "" {
				continue
			}
			if _, ok := seen[kind]; !ok {
				seen[kind] = struct{}{}
				out = append(out, kind)
			}
		}
	}
	slices.Sort(out)
	return out
}

func computeIntentDiff(before, after []evaluator.Intent) (DiffIntentSet, DiffSummary, error) {
	beforeMap, err := indexEvaluatorIntents("baseline", before)
	if err != nil {
		return DiffIntentSet{}, DiffSummary{}, err
	}
	afterMap, err := indexEvaluatorIntents("candidate", after)
	if err != nil {
		return DiffIntentSet{}, DiffSummary{}, err
	}

	var (
		added     = make([]DiffIntentEntry, 0)
		removed   = make([]DiffIntentEntry, 0)
		changed   = make([]DiffIntentChange, 0)
		unchanged int
	)
	for _, key := range slices.Sorted(maps.Keys(afterMap)) {
		afterEntry := afterMap[key]
		beforeEntry, existed := beforeMap[key]
		if !existed {
			added = append(added, afterEntry)
			continue
		}
		if reflect.DeepEqual(beforeEntry, afterEntry) {
			unchanged++
		} else {
			changed = append(changed, DiffIntentChange{
				Key:    key,
				Before: beforeEntry,
				After:  afterEntry,
			})
		}
	}
	for _, key := range slices.Sorted(maps.Keys(beforeMap)) {
		if _, exists := afterMap[key]; !exists {
			removed = append(removed, beforeMap[key])
		}
	}

	summary := DiffSummary{
		AddedIntents:     len(added),
		RemovedIntents:   len(removed),
		ChangedIntents:   len(changed),
		UnchangedIntents: unchanged,
	}

	truncated := false
	if len(added) > DiffMaxOutputItems {
		added = added[:DiffMaxOutputItems]
		truncated = true
	}
	if len(removed) > DiffMaxOutputItems {
		removed = removed[:DiffMaxOutputItems]
		truncated = true
	}
	if len(changed) > DiffMaxOutputItems {
		changed = changed[:DiffMaxOutputItems]
		truncated = true
	}

	return DiffIntentSet{
		Added:     added,
		Removed:   removed,
		Changed:   changed,
		Truncated: truncated,
	}, summary, nil
}

func computeDecisionDiff(before, after []evaluator.Decision) (DiffDecisionSet, DiffSummary, error) {
	beforeMap, err := indexEvaluatorDecisions("baseline", before)
	if err != nil {
		return DiffDecisionSet{}, DiffSummary{}, err
	}
	afterMap, err := indexEvaluatorDecisions("candidate", after)
	if err != nil {
		return DiffDecisionSet{}, DiffSummary{}, err
	}

	var (
		added     = make([]DiffDecisionEntry, 0)
		removed   = make([]DiffDecisionEntry, 0)
		changed   = make([]DiffDecisionChange, 0)
		unchanged int
	)
	for _, id := range slices.Sorted(maps.Keys(afterMap)) {
		afterEntry := afterMap[id]
		beforeEntry, existed := beforeMap[id]
		if !existed {
			added = append(added, afterEntry)
			continue
		}
		if reflect.DeepEqual(beforeEntry, afterEntry) {
			unchanged++
		} else {
			changed = append(changed, DiffDecisionChange{
				ID:     id,
				Before: beforeEntry,
				After:  afterEntry,
			})
		}
	}
	for _, id := range slices.Sorted(maps.Keys(beforeMap)) {
		if _, exists := afterMap[id]; !exists {
			removed = append(removed, beforeMap[id])
		}
	}

	summary := DiffSummary{
		AddedDecisions:     len(added),
		RemovedDecisions:   len(removed),
		ChangedDecisions:   len(changed),
		UnchangedDecisions: unchanged,
	}

	truncated := false
	if len(added) > DiffMaxOutputItems {
		added = added[:DiffMaxOutputItems]
		truncated = true
	}
	if len(removed) > DiffMaxOutputItems {
		removed = removed[:DiffMaxOutputItems]
		truncated = true
	}
	if len(changed) > DiffMaxOutputItems {
		changed = changed[:DiffMaxOutputItems]
		truncated = true
	}

	return DiffDecisionSet{
		Added:     added,
		Removed:   removed,
		Changed:   changed,
		Truncated: truncated,
	}, summary, nil
}

func indexEvaluatorIntents(side string, intents []evaluator.Intent) (map[string]DiffIntentEntry, error) {
	out := make(map[string]DiffIntentEntry, len(intents))
	for _, in := range intents {
		entry := toDiffIntentEntry(in)
		if prev, exists := out[entry.Key]; exists {
			if !reflect.DeepEqual(prev, entry) {
				return nil, fmt.Errorf("%s duplicate intent key %q with conflicting payloads", side, entry.Key)
			}
			continue
		}
		out[entry.Key] = entry
	}
	return out, nil
}

func indexEvaluatorDecisions(side string, decisions []evaluator.Decision) (map[string]DiffDecisionEntry, error) {
	out := make(map[string]DiffDecisionEntry, len(decisions))
	for _, d := range decisions {
		entry := toDiffDecisionEntry(d)
		if prev, exists := out[entry.ID]; exists {
			if !reflect.DeepEqual(prev, entry) {
				return nil, fmt.Errorf("%s duplicate decision id %q with conflicting payloads", side, entry.ID)
			}
			continue
		}
		out[entry.ID] = entry
	}
	return out, nil
}

func toDiffIntentEntry(in evaluator.Intent) DiffIntentEntry {
	return DiffIntentEntry{
		Key:            canonicalIntentKey(in),
		Kind:           string(in.Kind),
		ID:             in.ID,
		Label:          in.Label,
		From:           in.From,
		FromKeys:       cloneSortedStringMap(in.FromKeys),
		To:             in.To,
		ToKeys:         cloneSortedStringMap(in.ToKeys),
		Properties:     cloneSortedStringMap(in.Properties),
		ListProperties: cloneStringSliceMap(in.ListProperties),
		State:          string(in.State),
		TruthLevel:     string(in.TruthLevel),
		RetractionKey:  in.RetractionKey,
		MatchedRules:   slices.Clone(in.MatchedRules),
	}
}

func toDiffDecisionEntry(d evaluator.Decision) DiffDecisionEntry {
	return DiffDecisionEntry{
		ID:            d.ID,
		Rule:          d.Rule,
		State:         string(d.State),
		Reason:        d.Reason,
		Confidence:    d.Confidence,
		Key:           d.Key,
		LeftFactID:    d.LeftFactID,
		RightFactID:   d.RightFactID,
		TruthLevel:    string(d.TruthLevel),
		TruthClamped:  d.TruthClamped,
		RetractionKey: d.RetractionKey,
		MatchedRules:  slices.Clone(d.MatchedRules),
		CompetingWith: slices.Clone(d.CompetingWith),
		Explanation:   cloneSortedStringMap(d.Explanation),
	}
}

func canonicalIntentKey(in evaluator.Intent) string {
	parts := []string{string(in.Kind)}
	if in.Label != "" {
		parts = append(parts, "label="+in.Label)
	}
	if in.ID != "" {
		parts = append(parts, "id="+in.ID)
	}
	if in.From != "" {
		parts = append(parts, "from="+in.From)
	}
	if len(in.FromKeys) > 0 {
		parts = append(parts, "from_keys="+formatStringMap(in.FromKeys))
	}
	if in.To != "" {
		parts = append(parts, "to="+in.To)
	}
	if len(in.ToKeys) > 0 {
		parts = append(parts, "to_keys="+formatStringMap(in.ToKeys))
	}
	if in.Kind == evaluator.IntentAdmissionDecision && in.DecisionID != "" {
		parts = append(parts, "decision="+in.DecisionID)
	}
	if in.RetractionKey != "" {
		parts = append(parts, "retract="+in.RetractionKey)
	}
	return strings.Join(parts, "|")
}

func formatStringMap(m map[string]string) string {
	keys := slices.Sorted(maps.Keys(m))
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+m[k])
	}
	return strings.Join(parts, ",")
}

func cloneSortedStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out[k] = m[k]
	}
	return out
}

func cloneStringSliceMap(m map[string][]string) map[string][]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string][]string, len(m))
	for _, k := range slices.Sorted(maps.Keys(m)) {
		out[k] = slices.Clone(m[k])
	}
	return out
}
