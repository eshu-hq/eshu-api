// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// The contention leg's response contract, as pure checks over answers
// and a tombstone snapshot so the mutant table can drive them with fake
// responses. The contract is core's handler and trigger at the pin
// (retirement/handler.go triggerResponse, triggerFailureBody,
// resolveRepositories; trigger.go partialMarkOutcomes), the OpenAPI
// fragment openapi/paths/status/repository_retirement.go, and the #333
// record (Idempotency and ledger):
//
//   - 202: status "accepted", the request's idempotency_key, a duplicate
//     flag, and one entry per requested repository in repository-id
//     order (the handler sorts the resolved set), each naming its
//     repository_id, scope_id, and the tombstone's retirement_id.
//     "completed" means purged and tombstoned (state complete, phase
//     done, scope gone); "blocked" means the fenced tombstone stays open
//     (state pending, phase fenced, scope intact) with a designed
//     blocked_reason.
//   - 409 on the already-open mark under a different idempotency key
//     (coreserve v0.9.0, eshu-hq/eshu#12148): the fixed conflict detail,
//     one entry per requested repository in order, the marked prefix and
//     the conflicting repository "refused", the remainder
//     "not_attempted". Marked repositories keep their open row.
//   - 400 when a selector stopped resolving: the fixed prefix plus one
//     `"<selector>": no repository matched` part per unmatched selector
//     in request order, and nothing recorded.

const (
	rrDetailFailed       = "repository retirement request failed"
	rrDetailConflict     = "repository retirement refused: a retirement is already open for this repository under a different idempotency key"
	rrDetailUnresolved   = "no retirement recorded; every repository must resolve to one git repository: "
	rrDetailFenceRefused = "repository retirement refused at fence: "
)

// rrRowSnap is one repository's durable state: its single
// non-readmitted tombstone (the open-repo index allows at most one) and
// whether its ingestion scope still exists.
type rrRowSnap struct {
	row          bool
	id           string
	state, phase string
	scope        bool
}

// rrOverlapReq is one overlap request: its key and seeds in body order.
type rrOverlapReq struct {
	key   string
	seeds []rrSeed
}

// rrRepoExpect is the tombstone a repository must carry after the
// overlap: rrNoRow, rrOpenRow, or rrCompleteRow, with the owning
// retirement id and the key whose retry converges it.
type rrRepoExpect struct {
	kind string
	id   string
	key  string
}

const (
	rrNoRow       = "no row"
	rrOpenRow     = "open"
	rrCompleteRow = "complete"
)

var (
	rrAcceptedKeys = []string{"duplicate", "idempotency_key", "retirements", "status"}
	rrFailureKeys  = []string{"detail", "duplicate", "error", "idempotency_key", "retirements"}
	rrErrorKeys    = []string{"detail", "error"}
	rrEntryKeys    = []string{"outcome", "repository_id", "retirement_id", "scope_id"}
	rrBlockedKeys  = []string{"blocked_detail", "blocked_reason", "blocking_statuses", "outcome", "repository_id", "retirement_id", "scope_id"}
)

// rrSortedSeeds returns seeds in the handler's entry order.
func rrSortedSeeds(seeds []rrSeed) []rrSeed {
	sorted := slices.Clone(seeds)
	slices.SortFunc(sorted, func(a, b rrSeed) int { return strings.Compare(a.repo, b.repo) })
	return sorted
}

// rrKeysAre fails unless m has exactly the want keys.
func rrKeysAre(what string, m map[string]any, want []string) error {
	got := slices.Sorted(maps.Keys(m))
	if !slices.Equal(got, want) {
		return fmt.Errorf("%s keys = %v, want %v", what, got, want)
	}
	return nil
}

// rrBodyEntries checks the envelope shared by 202 and failure bodies and
// returns the entries, each matched to the requested repositories in
// order: the selector set exactly, no duplicate, none missing.
func rrBodyEntries(a skipAnswer, key string, seeds []rrSeed, envelope []string, duplicate *bool) ([]map[string]any, error) {
	if err := rrKeysAre(fmt.Sprintf("%d body", a.code), a.body, envelope); err != nil {
		return nil, err
	}
	if a.body["idempotency_key"] != key {
		return nil, fmt.Errorf("idempotency_key = %v, want %q", a.body["idempotency_key"], key)
	}
	dup, ok := a.body["duplicate"].(bool)
	if !ok {
		return nil, fmt.Errorf("duplicate = %v, want a bool", a.body["duplicate"])
	}
	if duplicate != nil && dup != *duplicate {
		return nil, fmt.Errorf("duplicate = %v, want %v", dup, *duplicate)
	}
	raw, ok := a.body["retirements"].([]any)
	sorted := rrSortedSeeds(seeds)
	if !ok || len(raw) != len(sorted) {
		return nil, fmt.Errorf("retirements = %v, want one entry per requested repository (%d)", a.body["retirements"], len(sorted))
	}
	entries := make([]map[string]any, len(raw))
	for i, item := range raw {
		entry, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("entry %d is not an object: %v", i, item)
		}
		if entry["repository_id"] != sorted[i].repo || entry["scope_id"] != sorted[i].scope {
			return nil, fmt.Errorf("entry %d names %v/%v, want %s/%s in repository order",
				i, entry["repository_id"], entry["scope_id"], sorted[i].repo, sorted[i].scope)
		}
		if id, _ := entry["retirement_id"].(string); !strings.HasPrefix(id, "rr_") {
			return nil, fmt.Errorf("entry %d retirement_id = %v, want a server rr_ id", i, entry["retirement_id"])
		}
		entries[i] = entry
	}
	return entries, nil
}

// rrCheckOutcomeEntry checks one 202 entry's outcome shape and returns
// the tombstone it promises.
func rrCheckOutcomeEntry(entry map[string]any, reasons []string) (string, error) {
	switch entry["outcome"] {
	case "completed":
		return rrCompleteRow, rrKeysAre("completed entry", entry, rrEntryKeys)
	case "blocked":
		if err := rrKeysAre("blocked entry", entry, rrBlockedKeys); err != nil {
			return "", err
		}
		reason, _ := entry["blocked_reason"].(string)
		if !slices.Contains(reasons, reason) {
			return "", fmt.Errorf("blocked_reason = %v, want one of %v", entry["blocked_reason"], reasons)
		}
		if detail, _ := entry["blocked_detail"].(string); detail == "" {
			return "", fmt.Errorf("blocked entry has no blocked_detail: %v", entry)
		}
		return rrOpenRow, nil
	default:
		return "", fmt.Errorf("202 outcome = %v, want completed or blocked", entry["outcome"])
	}
}

// rrCheckUnmatched checks a 400 for an unresolved selector: the exact
// detail, every named selector one of the request's in request order,
// each named once, and each one a repository the winner completed.
func rrCheckUnmatched(a skipAnswer, selectors []string, purged func(string) bool) error {
	if err := rrKeysAre("400 body", a.body, rrErrorKeys); err != nil {
		return err
	}
	if a.body["error"] != http.StatusText(http.StatusBadRequest) {
		return fmt.Errorf("400 error = %v", a.body["error"])
	}
	detail, _ := a.body["detail"].(string)
	rest, ok := strings.CutPrefix(detail, rrDetailUnresolved)
	if !ok || rest == "" {
		return fmt.Errorf("400 detail = %q, want the unresolved-selector refusal", detail)
	}
	next := 0
	for _, part := range strings.Split(rest, "; ") {
		named := -1
		for i := next; i < len(selectors); i++ {
			if part == fmt.Sprintf("%q: no repository matched", selectors[i]) {
				named = i
				break
			}
		}
		if named < 0 {
			return fmt.Errorf("400 part %q names no remaining request selector in order (%v)", part, selectors[next:])
		}
		if !purged(selectors[named]) {
			return fmt.Errorf("400 names %s, which no 202 completed", selectors[named])
		}
		next = named + 1
	}
	return nil
}

// rrCheckRow checks one repository's snapshot against its expectation,
// so every row is explained by an answer and every answer by a row.
func rrCheckRow(repo string, e rrRepoExpect, s rrRowSnap) error {
	switch e.kind {
	case rrNoRow:
		if s.row || !s.scope {
			return fmt.Errorf("%s: no answer marked it, yet row=%v (%s/%s) scope=%v", repo, s.row, s.state, s.phase, s.scope)
		}
	case rrOpenRow:
		if !s.row || s.id != e.id || s.state != "pending" || s.phase != "fenced" || !s.scope {
			return fmt.Errorf("%s: want open fenced tombstone %s with its scope, got row=%v id=%s %s/%s scope=%v",
				repo, e.id, s.row, s.id, s.state, s.phase, s.scope)
		}
	case rrCompleteRow:
		if !s.row || s.id != e.id || s.state != "complete" || s.phase != "done" || s.scope {
			return fmt.Errorf("%s: want completed tombstone %s and no scope, got row=%v id=%s %s/%s scope=%v",
				repo, e.id, s.row, s.id, s.state, s.phase, s.scope)
		}
	default:
		return fmt.Errorf("%s: unknown expectation %q", repo, e.kind)
	}
	return nil
}

// rrCheckOverlap checks the two overlapping requests against core's
// contract and the snapshot taken before any retry. The shared repo can
// hold one tombstone, so exactly one request answers 202; the other
// conflicts on its mark on the shared repo (409) or finds it already
// purged (400). It returns each repository's expectation for convergence.
func rrCheckOverlap(reqs [2]rrOverlapReq, answers [2]skipAnswer, snap map[string]rrRowSnap) (map[string]rrRepoExpect, error) {
	winner := -1
	for i, a := range answers {
		if a.code == http.StatusAccepted {
			if winner >= 0 {
				return nil, fmt.Errorf("both overlapping requests answered 202; the shared repository holds one tombstone")
			}
			winner = i
		}
	}
	if winner < 0 {
		return nil, fmt.Errorf("no overlapping request answered 202: %d %s / %d %s", answers[0].code, answers[0].raw, answers[1].code, answers[1].raw)
	}
	loser := 1 - winner
	expect := map[string]rrRepoExpect{}
	for _, i := range []int{loser, winner} {
		for _, s := range reqs[i].seeds {
			expect[s.repo] = rrRepoExpect{kind: rrNoRow, key: reqs[i].key}
		}
	}
	fresh := false
	entries, err := rrBodyEntries(answers[winner], reqs[winner].key, reqs[winner].seeds, rrAcceptedKeys, &fresh)
	if err != nil {
		return nil, fmt.Errorf("overlap 202: %w", err)
	}
	if answers[winner].body["status"] != "accepted" {
		return nil, fmt.Errorf("overlap 202 status = %v", answers[winner].body["status"])
	}
	for _, entry := range entries {
		kind, err := rrCheckOutcomeEntry(entry, []string{"terminal_not_reached", "scope_lock_busy", "derive_lock_busy"})
		if err != nil {
			return nil, fmt.Errorf("overlap 202: %w", err)
		}
		expect[entry["repository_id"].(string)] = rrRepoExpect{kind: kind, id: entry["retirement_id"].(string), key: reqs[winner].key}
	}
	if err := rrCheckLoser(reqs, winner, answers[loser], expect); err != nil {
		return nil, err
	}
	for _, repo := range slices.Sorted(maps.Keys(expect)) {
		if err := rrCheckRow(repo, expect[repo], snap[repo]); err != nil {
			return nil, err
		}
	}
	return expect, nil
}

// rrCheckLoser checks the non-202 overlap answer and records the open
// rows its mark prefix left.
func rrCheckLoser(reqs [2]rrOverlapReq, winner int, a skipAnswer, expect map[string]rrRepoExpect) error {
	req := reqs[1-winner]
	switch a.code {
	case http.StatusBadRequest:
		selectors := make([]string, len(req.seeds))
		repoBySelector := map[string]string{}
		for i, s := range req.seeds {
			selectors[i] = s.scope
			repoBySelector[s.scope] = s.repo
		}
		purged := func(sel string) bool {
			e := expect[repoBySelector[sel]]
			return e.kind == rrCompleteRow && e.key == reqs[winner].key
		}
		if err := rrCheckUnmatched(a, selectors, purged); err != nil {
			return fmt.Errorf("overlap 400: %w", err)
		}
		return nil
	case http.StatusConflict:
	default:
		return fmt.Errorf("overlap loser = %d %s, want 409 Conflict (already open) or post-purge 400", a.code, a.raw)
	}
	fresh := false
	entries, err := rrBodyEntries(a, req.key, req.seeds, rrFailureKeys, &fresh)
	if err != nil {
		return fmt.Errorf("overlap 409: %w", err)
	}
	if a.body["error"] != http.StatusText(http.StatusConflict) || a.body["detail"] != rrDetailConflict {
		return fmt.Errorf("overlap 409 error/detail = %v/%v, want Conflict / %q", a.body["error"], a.body["detail"], rrDetailConflict)
	}
	failedAt := -1
	for i, entry := range entries {
		if err := rrKeysAre("409 entry", entry, rrEntryKeys); err != nil {
			return err
		}
		switch entry["outcome"] {
		case "refused":
			if failedAt != i-1 {
				return fmt.Errorf("overlap 409 entry %d refused after not_attempted: %s", i, a.raw)
			}
			failedAt = i
		case "not_attempted":
		default:
			return fmt.Errorf("overlap 409 outcome = %v, want refused or not_attempted", entry["outcome"])
		}
	}
	if failedAt < 0 {
		return fmt.Errorf("overlap 409 names no refused repository: %s", a.raw)
	}
	for i, entry := range entries[:failedAt+1] {
		repo := entry["repository_id"].(string)
		owned := expect[repo].kind != rrNoRow
		if i == failedAt && !owned {
			return fmt.Errorf("overlap 409 refused on %s, which the 202 did not mark", repo)
		}
		if i < failedAt {
			if owned {
				return fmt.Errorf("overlap 409 marked %s, which the 202 also owns", repo)
			}
			expect[repo] = rrRepoExpect{kind: rrOpenRow, id: entry["retirement_id"].(string), key: req.key}
		}
	}
	return nil
}

// rrCheckConverge checks one sequential subset retry of one repository
// under its expectation's key, and the row after it. A completed repo's
// same-key re-POST is the strict terminal 400 and changes nothing; an
// open row resumes (duplicate, same id) and completes; a repo with no
// row opens a fresh one and completes.
func rrCheckConverge(s rrSeed, e rrRepoExpect, a skipAnswer, after rrRowSnap) error {
	if e.kind == rrCompleteRow {
		if a.code != http.StatusBadRequest {
			return fmt.Errorf("%s: completed re-POST = %d %s, want the terminal 400", s.repo, a.code, a.raw)
		}
		if err := rrCheckUnmatched(a, []string{s.scope}, func(string) bool { return true }); err != nil {
			return fmt.Errorf("%s: completed re-POST: %w", s.repo, err)
		}
		return rrCheckRow(s.repo, e, after)
	}
	if a.code != http.StatusAccepted {
		return fmt.Errorf("%s: converge = %d %s, want 202", s.repo, a.code, a.raw)
	}
	resumed := e.kind == rrOpenRow
	entries, err := rrBodyEntries(a, e.key, []rrSeed{s}, rrAcceptedKeys, &resumed)
	if err != nil {
		return fmt.Errorf("%s: converge: %w", s.repo, err)
	}
	if a.body["status"] != "accepted" {
		return fmt.Errorf("%s: converge status = %v", s.repo, a.body["status"])
	}
	if kind, err := rrCheckOutcomeEntry(entries[0], nil); err != nil || kind != rrCompleteRow {
		return fmt.Errorf("%s: converge entry = %v (%v), want completed", s.repo, entries[0], err)
	}
	id := entries[0]["retirement_id"].(string)
	if resumed && id != e.id {
		return fmt.Errorf("%s: resumed retirement_id = %s, want the open row %s", s.repo, id, e.id)
	}
	return rrCheckRow(s.repo, rrRepoExpect{kind: rrCompleteRow, id: id}, after)
}

// rrCheckBurst checks the same-key burst for one repo against its final
// row: every 202 names the one tombstone, every failure body is core's
// fixed shape, exactly one answer opened the row (duplicate false and
// the row's id), and at least one answer completed it.
func rrCheckBurst(s rrSeed, answers []skipAnswer, final rrRowSnap) (completed, blocked int, err error) {
	if err := rrCheckRow(s.repo, rrRepoExpect{kind: rrCompleteRow, id: final.id}, final); err != nil {
		return 0, 0, err
	}
	opened := 0
	for _, a := range answers {
		if a.code == http.StatusBadRequest {
			if err := rrCheckUnmatched(a, []string{s.scope}, func(string) bool { return true }); err != nil {
				return 0, 0, fmt.Errorf("burst 400: %w", err)
			}
			continue
		}
		envelope, outcomes := rrFailureKeys, []string{"refused", "failed"}
		switch a.code {
		case http.StatusAccepted:
			envelope = rrAcceptedKeys
		case http.StatusConflict:
			outcomes = []string{"refused"}
		case http.StatusInternalServerError:
		default:
			return 0, 0, fmt.Errorf("burst answer = %d %s, want 202/400/409/500", a.code, a.raw)
		}
		entries, err := rrBodyEntries(a, s.key, []rrSeed{s}, envelope, nil)
		if err != nil {
			return 0, 0, fmt.Errorf("burst %d: %w", a.code, err)
		}
		entry := entries[0]
		if !a.body["duplicate"].(bool) {
			// The opener's entry carries the row's id whatever step it
			// ended on. Any other fresh answer must be a same-key mark
			// that lost the insert race at its first repo: 500 failed,
			// its own id, nothing recorded (measured 1 in 1,600 runs,
			// core's masked store error). That is accepted as current
			// core behaviour, not intended: a same-key retry should
			// resume (eshu-hq/eshu#11949).
			switch {
			case entry["retirement_id"] == final.id:
				opened++
			case a.code != http.StatusInternalServerError || entry["outcome"] != "failed":
				return 0, 0, fmt.Errorf("burst %d duplicate false names %v, neither the opener nor a lost mark", a.code, entry["retirement_id"])
			}
		}
		switch a.code {
		case http.StatusAccepted:
			if a.body["status"] != "accepted" {
				return 0, 0, fmt.Errorf("burst 202 status = %v", a.body["status"])
			}
			kind, err := rrCheckOutcomeEntry(entry, []string{"scope_lock_busy", "derive_lock_busy"})
			if err != nil {
				return 0, 0, fmt.Errorf("burst 202: %w", err)
			}
			if entry["retirement_id"] != final.id {
				return 0, 0, fmt.Errorf("burst 202 retirement_id = %v, want the one tombstone %s", entry["retirement_id"], final.id)
			}
			if kind == rrCompleteRow {
				completed++
			} else {
				blocked++
			}
			continue
		case http.StatusConflict:
			detail, _ := a.body["detail"].(string)
			reason, ok := strings.CutPrefix(detail, rrDetailFenceRefused)
			if a.body["error"] != http.StatusText(http.StatusConflict) || !ok ||
				!slices.Contains([]string{"lock_timeout", "claim_fence_busy", "projector_lease_live", "inflight_reducers"}, reason) {
				return 0, 0, fmt.Errorf("burst 409 error/detail = %v/%q, want a bounded fence refusal", a.body["error"], detail)
			}
		default:
			if a.body["error"] != http.StatusText(http.StatusInternalServerError) || a.body["detail"] != rrDetailFailed {
				return 0, 0, fmt.Errorf("burst 500 error/detail = %v/%v, want core's fixed failure", a.body["error"], a.body["detail"])
			}
		}
		if err := rrKeysAre("burst failure entry", entry, rrEntryKeys); err != nil {
			return 0, 0, err
		}
		if outcome, _ := entry["outcome"].(string); !slices.Contains(outcomes, outcome) {
			return 0, 0, fmt.Errorf("burst %d outcome = %v, want one of %v", a.code, entry["outcome"], outcomes)
		}
	}
	if opened != 1 {
		return 0, 0, fmt.Errorf("burst answers with duplicate false = %d, want exactly the one that opened the row (duplicate false, row id)", opened)
	}
	if completed < 1 {
		return 0, 0, fmt.Errorf("burst completed = %d of %d, want at least 1", completed, len(answers))
	}
	return completed, blocked, nil
}
