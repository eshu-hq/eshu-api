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
// responses. The contract is core's S5 mark+fence handoff handler and
// trigger at the pin (retirement/handler.go triggerResponse,
// triggerFailureBody; trigger.go partialMarkOutcomes), the OpenAPI
// fragment openapi/paths/status/repository_retirement.go, and the #333
// record (Idempotency and ledger):
//
//   - 202: status "accepted", the request's idempotency_key, a duplicate
//     flag, and one entry per requested repository in repository-id
//     order (the handler sorts the resolved set), each naming its
//     repository_id, scope_id, and the tombstone's retirement_id with
//     outcome "retiring". The fenced tombstone stays open (state
//     pending, phase fenced, fenced_at set, scope intact) for the
//     background reducer retirement runner.
//   - 409 on the already-open mark under a different idempotency key
//     (coreserve v0.9.0, eshu-hq/eshu#12148): the fixed conflict detail,
//     one entry per requested repository in order, the marked prefix and
//     the conflicting repository "refused", the remainder
//     "not_attempted". Marked repositories keep their open unfenced row
//     (state pending, phase fenced, fenced_at NULL, scope intact).

const (
	rrDetailFailed       = "repository retirement request failed"
	rrDetailConflict     = "repository retirement refused: a retirement is already open for this repository under a different idempotency key"
	rrDetailFenceRefused = "repository retirement refused at fence: "
)

// rrRowSnap is one repository's durable state: its single
// non-readmitted tombstone (the open-repo index allows at most one),
// whether fenced_at is set, and whether its ingestion scope still
// exists.
type rrRowSnap struct {
	row          bool
	id           string
	state, phase string
	fenced       bool
	scope        bool
}

// rrOverlapReq is one overlap request: its key and seeds in body order.
type rrOverlapReq struct {
	key   string
	seeds []rrSeed
}

// rrRepoExpect is the tombstone a repository must carry after the
// overlap: rrNoRow, rrMarkedRow (marked by a 409 prefix, unfenced), or
// rrRetiringRow (marked and fenced by a 202 retiring), with the owning
// retirement id and the key whose retry converges it.
type rrRepoExpect struct {
	kind string
	id   string
	key  string
}

const (
	rrNoRow       = "no row"
	rrMarkedRow   = "marked"
	rrRetiringRow = "retiring"
)

var (
	rrAcceptedKeys = []string{"duplicate", "idempotency_key", "retirements", "status"}
	rrFailureKeys  = []string{"detail", "duplicate", "error", "idempotency_key", "retirements"}
	rrEntryKeys    = []string{"outcome", "repository_id", "retirement_id", "scope_id"}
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

// rrCheckOutcomeEntry checks one 202 entry's S5 handoff shape: outcome
// must be "retiring" with the exact four-key entry shape (no blocked_*
// fields).
func rrCheckOutcomeEntry(entry map[string]any) error {
	if entry["outcome"] != "retiring" {
		return fmt.Errorf("202 outcome = %v, want retiring", entry["outcome"])
	}
	return rrKeysAre("retiring entry", entry, rrEntryKeys)
}

// rrCheckRow checks one repository's snapshot against its expectation,
// so every row is explained by an answer and every answer by a row.
func rrCheckRow(repo string, e rrRepoExpect, s rrRowSnap) error {
	switch e.kind {
	case rrNoRow:
		if s.row || !s.scope {
			return fmt.Errorf("%s: no answer marked it, yet row=%v (%s/%s) scope=%v", repo, s.row, s.state, s.phase, s.scope)
		}
	case rrMarkedRow:
		if !s.row || s.id != e.id || s.state != "pending" || s.phase != "fenced" || s.fenced || !s.scope {
			return fmt.Errorf("%s: want open unfenced tombstone %s with its scope, got row=%v id=%s %s/%s fenced=%v scope=%v",
				repo, e.id, s.row, s.id, s.state, s.phase, s.fenced, s.scope)
		}
	case rrRetiringRow:
		if !s.row || s.id != e.id || s.state != "pending" || s.phase != "fenced" || !s.fenced || !s.scope {
			return fmt.Errorf("%s: want fenced retiring tombstone %s with its scope, got row=%v id=%s %s/%s fenced=%v scope=%v",
				repo, e.id, s.row, s.id, s.state, s.phase, s.fenced, s.scope)
		}
	default:
		return fmt.Errorf("%s: unknown expectation %q", repo, e.kind)
	}
	return nil
}

// rrCheckOverlap checks the two overlapping requests against core's S5
// handoff contract and the snapshot taken before any retry. The shared
// repo can hold one tombstone, so exactly one request answers 202
// retiring; the other conflicts on its mark on the shared repo (409).
// It returns each repository's expectation for convergence.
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
		if err := rrCheckOutcomeEntry(entry); err != nil {
			return nil, fmt.Errorf("overlap 202: %w", err)
		}
		expect[entry["repository_id"].(string)] = rrRepoExpect{kind: rrRetiringRow, id: entry["retirement_id"].(string), key: reqs[winner].key}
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

// rrCheckLoser checks the non-202 overlap answer (409 Conflict) and
// records the open unfenced rows its mark prefix left.
func rrCheckLoser(reqs [2]rrOverlapReq, winner int, a skipAnswer, expect map[string]rrRepoExpect) error {
	req := reqs[1-winner]
	if a.code != http.StatusConflict {
		return fmt.Errorf("overlap loser = %d %s, want 409 Conflict (already open)", a.code, a.raw)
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
			expect[repo] = rrRepoExpect{kind: rrMarkedRow, id: entry["retirement_id"].(string), key: req.key}
		}
	}
	return nil
}

// rrCheckConverge checks one sequential subset retry of one repository
// under its expectation's key, and the row after it. A marked or
// already-retiring row resumes (duplicate, same id) to retiring; a repo
// with no row opens a fresh one (non-duplicate) and fences to retiring.
func rrCheckConverge(s rrSeed, e rrRepoExpect, a skipAnswer, after rrRowSnap) error {
	if a.code != http.StatusAccepted {
		return fmt.Errorf("%s: converge = %d %s, want 202", s.repo, a.code, a.raw)
	}
	resumed := e.kind != rrNoRow
	entries, err := rrBodyEntries(a, e.key, []rrSeed{s}, rrAcceptedKeys, &resumed)
	if err != nil {
		return fmt.Errorf("%s: converge: %w", s.repo, err)
	}
	if a.body["status"] != "accepted" {
		return fmt.Errorf("%s: converge status = %v", s.repo, a.body["status"])
	}
	if err := rrCheckOutcomeEntry(entries[0]); err != nil {
		return fmt.Errorf("%s: converge entry: %w", s.repo, err)
	}
	id := entries[0]["retirement_id"].(string)
	if resumed && id != e.id {
		return fmt.Errorf("%s: resumed retirement_id = %s, want the open row %s", s.repo, id, e.id)
	}
	return rrCheckRow(s.repo, rrRepoExpect{kind: rrRetiringRow, id: id}, after)
}

// rrCheckBurst checks the same-key burst for one repo against its final
// fenced retiring row: every 202 names the one tombstone with outcome
// "retiring", every failure body is core's fixed shape, exactly one
// answer opened the row (duplicate false and the row's id), and at
// least one answer reached retiring.
func rrCheckBurst(s rrSeed, answers []skipAnswer, final rrRowSnap) (retiring int, err error) {
	if err := rrCheckRow(s.repo, rrRepoExpect{kind: rrRetiringRow, id: final.id}, final); err != nil {
		return 0, err
	}
	opened := 0
	for _, a := range answers {
		envelope, outcomes := rrFailureKeys, []string{"refused", "failed"}
		switch a.code {
		case http.StatusAccepted:
			envelope = rrAcceptedKeys
		case http.StatusConflict:
			outcomes = []string{"refused"}
		case http.StatusInternalServerError:
		default:
			return 0, fmt.Errorf("burst answer = %d %s, want 202/409/500", a.code, a.raw)
		}
		entries, err := rrBodyEntries(a, s.key, []rrSeed{s}, envelope, nil)
		if err != nil {
			return 0, fmt.Errorf("burst %d: %w", a.code, err)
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
				return 0, fmt.Errorf("burst %d duplicate false names %v, neither the opener nor a lost mark", a.code, entry["retirement_id"])
			}
		}
		switch a.code {
		case http.StatusAccepted:
			if a.body["status"] != "accepted" {
				return 0, fmt.Errorf("burst 202 status = %v", a.body["status"])
			}
			if err := rrCheckOutcomeEntry(entry); err != nil {
				return 0, fmt.Errorf("burst 202: %w", err)
			}
			if entry["retirement_id"] != final.id {
				return 0, fmt.Errorf("burst 202 retirement_id = %v, want the one tombstone %s", entry["retirement_id"], final.id)
			}
			retiring++
			continue
		case http.StatusConflict:
			detail, _ := a.body["detail"].(string)
			reason, ok := strings.CutPrefix(detail, rrDetailFenceRefused)
			if a.body["error"] != http.StatusText(http.StatusConflict) || !ok ||
				!slices.Contains([]string{"lock_timeout", "claim_fence_busy", "projector_lease_live", "inflight_reducers"}, reason) {
				return 0, fmt.Errorf("burst 409 error/detail = %v/%q, want a bounded fence refusal", a.body["error"], detail)
			}
		default:
			if a.body["error"] != http.StatusText(http.StatusInternalServerError) || a.body["detail"] != rrDetailFailed {
				return 0, fmt.Errorf("burst 500 error/detail = %v/%v, want core's fixed failure", a.body["error"], a.body["detail"])
			}
		}
		if err := rrKeysAre("burst failure entry", entry, rrEntryKeys); err != nil {
			return 0, err
		}
		if outcome, _ := entry["outcome"].(string); !slices.Contains(outcomes, outcome) {
			return 0, fmt.Errorf("burst %d outcome = %v, want one of %v", a.code, entry["outcome"], outcomes)
		}
	}
	if opened != 1 {
		return 0, fmt.Errorf("burst answers with duplicate false = %d, want exactly the one that opened the row (duplicate false, row id)", opened)
	}
	if retiring < 1 {
		return 0, fmt.Errorf("burst retiring = %d of %d, want at least 1", retiring, len(answers))
	}
	return retiring, nil
}
