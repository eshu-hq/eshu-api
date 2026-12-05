// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// The contention leg's checks are only as strong as the responses they
// reject. These tables drive rrCheckOverlap with every interleaving core
// can produce (each must pass) and with mutants of each contract clause
// (each must fail naming the clause), so a handler that drifts from the
// contract cannot ride a lucky interleaving through the live proof.

var (
	rrM1 = rrSeed{repo: "repository:r_o1", scope: "git-repository-scope:repository:r_o1"}
	rrM2 = rrSeed{repo: "repository:r_o2", scope: "git-repository-scope:repository:r_o2"}
	rrM3 = rrSeed{repo: "repository:r_o3", scope: "git-repository-scope:repository:r_o3"}
)

// rrWorld is one overlap outcome before JSON: both answers and the
// tombstone snapshot.
type rrWorld struct {
	codes [2]int
	body  [2]map[string]any
	snap  map[string]rrRowSnap
}

// rrE builds one entry; blocked carries the designed blocked fields.
func rrE(s rrSeed, id, outcome string) map[string]any {
	e := map[string]any{"retirement_id": id, "repository_id": s.repo, "scope_id": s.scope, "outcome": outcome}
	if outcome == "blocked" {
		e["blocked_reason"], e["blocked_detail"], e["blocking_statuses"] = "derive_lock_busy", "derive lock held", ""
	}
	return e
}

func rrAcceptedBody(key string, dup bool, entries ...map[string]any) map[string]any {
	return map[string]any{"status": "accepted", "idempotency_key": key, "duplicate": dup, "retirements": entries}
}

func rrFailureBody(code int, key string, dup bool, detail string, entries ...map[string]any) map[string]any {
	return map[string]any{"error": http.StatusText(code), "detail": detail, "idempotency_key": key, "duplicate": dup, "retirements": entries}
}

func rrUnresolvedBody(selectors ...string) map[string]any {
	parts := make([]string, len(selectors))
	for i, s := range selectors {
		b, _ := json.Marshal(s)
		parts[i] = string(b) + ": no repository matched"
	}
	return map[string]any{"error": "Bad Request", "detail": rrDetailUnresolved + strings.Join(parts, "; ")}
}

// rrAnswer round-trips a body through JSON so the checks see what
// rrPost decodes.
func rrAnswer(code int, body map[string]any) skipAnswer {
	raw, _ := json.Marshal(body)
	a := skipAnswer{code: code, raw: string(raw)}
	_ = json.Unmarshal(raw, &a.body)
	return a
}

func rrEntriesOf(body map[string]any) []map[string]any {
	return body["retirements"].([]map[string]any)
}

var rrOverlapReqs = [2]rrOverlapReq{{key: "o-key-a", seeds: []rrSeed{rrM1, rrM2}}, {key: "o-key-b", seeds: []rrSeed{rrM2, rrM3}}}

var (
	rrOpenSnap = func(id string) rrRowSnap {
		return rrRowSnap{row: true, id: id, state: "pending", phase: "fenced", scope: true}
	}
	rrDoneSnap = func(id string) rrRowSnap {
		return rrRowSnap{row: true, id: id, state: "complete", phase: "done"}
	}
	rrNoSnap = rrRowSnap{scope: true}
)

// rrScenarios are the interleavings core can produce at the pin.
var rrScenarios = map[string]func() rrWorld{
	// B marks the shared repo first; A marked r1 and is refused on r2 (409 since eshu#12148).
	"b wins, a 409 after marking r1": func() rrWorld {
		return rrWorld{
			codes: [2]int{409, 202},
			body: [2]map[string]any{
				rrFailureBody(409, "o-key-a", false, rrDetailConflict, rrE(rrM1, "rr_a1", "refused"), rrE(rrM2, "rr_a2", "refused")),
				rrAcceptedBody("o-key-b", false, rrE(rrM2, "rr_b2", "completed"), rrE(rrM3, "rr_b3", "completed")),
			},
			snap: map[string]rrRowSnap{rrM1.repo: rrOpenSnap("rr_a1"), rrM2.repo: rrDoneSnap("rr_b2"), rrM3.repo: rrDoneSnap("rr_b3")},
		}
	},
	// A marks the shared repo first; B is refused on its first repo.
	"a wins, b 409 marking nothing": func() rrWorld {
		return rrWorld{
			codes: [2]int{202, 409},
			body: [2]map[string]any{
				rrAcceptedBody("o-key-a", false, rrE(rrM1, "rr_a1", "completed"), rrE(rrM2, "rr_a2", "completed")),
				rrFailureBody(409, "o-key-b", false, rrDetailConflict, rrE(rrM2, "rr_b2", "refused"), rrE(rrM3, "rr_b3", "not_attempted")),
			},
			snap: map[string]rrRowSnap{rrM1.repo: rrDoneSnap("rr_a1"), rrM2.repo: rrDoneSnap("rr_a2"), rrM3.repo: rrNoSnap},
		}
	},
	// A purged the shared repo before B resolved it.
	"a wins, b 400 post-purge": func() rrWorld {
		return rrWorld{
			codes: [2]int{202, 400},
			body: [2]map[string]any{
				rrAcceptedBody("o-key-a", false, rrE(rrM1, "rr_a1", "completed"), rrE(rrM2, "rr_a2", "completed")),
				rrUnresolvedBody(rrM2.scope),
			},
			snap: map[string]rrRowSnap{rrM1.repo: rrDoneSnap("rr_a1"), rrM2.repo: rrDoneSnap("rr_a2"), rrM3.repo: rrNoSnap},
		}
	},
	"b wins, a 400 post-purge": func() rrWorld {
		return rrWorld{
			codes: [2]int{400, 202},
			body: [2]map[string]any{
				rrUnresolvedBody(rrM2.scope),
				rrAcceptedBody("o-key-b", false, rrE(rrM2, "rr_b2", "completed"), rrE(rrM3, "rr_b3", "completed")),
			},
			snap: map[string]rrRowSnap{rrM1.repo: rrNoSnap, rrM2.repo: rrDoneSnap("rr_b2"), rrM3.repo: rrDoneSnap("rr_b3")},
		}
	},
	// A's purge of r2 hits a designed exit: the row stays open.
	"a wins with r2 blocked, b 409": func() rrWorld {
		return rrWorld{
			codes: [2]int{202, 409},
			body: [2]map[string]any{
				rrAcceptedBody("o-key-a", false, rrE(rrM1, "rr_a1", "completed"), rrE(rrM2, "rr_a2", "blocked")),
				rrFailureBody(409, "o-key-b", false, rrDetailConflict, rrE(rrM2, "rr_b2", "refused"), rrE(rrM3, "rr_b3", "not_attempted")),
			},
			snap: map[string]rrRowSnap{rrM1.repo: rrDoneSnap("rr_a1"), rrM2.repo: rrOpenSnap("rr_a2"), rrM3.repo: rrNoSnap},
		}
	},
}

func rrRunOverlap(w rrWorld) (map[string]rrRepoExpect, error) {
	return rrCheckOverlap(rrOverlapReqs, [2]skipAnswer{rrAnswer(w.codes[0], w.body[0]), rrAnswer(w.codes[1], w.body[1])}, w.snap)
}

func TestRRContentionOverlapScenariosPass(t *testing.T) {
	t.Parallel()
	want := map[string]map[string]string{
		"b wins, a 409 after marking r1": {rrM1.repo: rrOpenRow, rrM2.repo: rrCompleteRow, rrM3.repo: rrCompleteRow},
		"a wins, b 409 marking nothing":  {rrM1.repo: rrCompleteRow, rrM2.repo: rrCompleteRow, rrM3.repo: rrNoRow},
		"a wins, b 400 post-purge":       {rrM1.repo: rrCompleteRow, rrM2.repo: rrCompleteRow, rrM3.repo: rrNoRow},
		"b wins, a 400 post-purge":       {rrM1.repo: rrNoRow, rrM2.repo: rrCompleteRow, rrM3.repo: rrCompleteRow},
		"a wins with r2 blocked, b 409":  {rrM1.repo: rrCompleteRow, rrM2.repo: rrOpenRow, rrM3.repo: rrNoRow},
	}
	for name, build := range rrScenarios {
		expect, err := rrRunOverlap(build())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for repo, kind := range want[name] {
			if expect[repo].kind != kind {
				t.Fatalf("%s: %s expect %q, want %q", name, repo, expect[repo].kind, kind)
			}
		}
	}
}

func TestRRContentionOverlapMutantsFail(t *testing.T) {
	t.Parallel()
	bWins, aWins := "b wins, a 409 after marking r1", "a wins, b 409 marking nothing"
	a400, b400, blocked := "a wins, b 400 post-purge", "b wins, a 400 post-purge", "a wins with r2 blocked, b 409"
	mutants := []struct {
		name, base, want string
		mutate           func(*rrWorld)
	}{
		{"202 names the shared repo twice and drops r3 (P2-1)", bWins, "entry 1 names", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[1] = rrE(rrM2, "rr_b3", "completed")
		}},
		{"202 drops a selector", bWins, "one entry per requested", func(w *rrWorld) {
			w.body[1]["retirements"] = rrEntriesOf(w.body[1])[:1]
		}},
		{"202 adds a repo it was not asked for", aWins, "one entry per requested", func(w *rrWorld) {
			w.body[0]["retirements"] = append(rrEntriesOf(w.body[0]), rrE(rrM3, "rr_a3", "completed"))
		}},
		{"202 out of repository order", bWins, "repository order", func(w *rrWorld) {
			e := rrEntriesOf(w.body[1])
			e[0], e[1] = e[1], e[0]
		}},
		{"202 blocked for a completed tombstone (P2-2)", bWins, "want open fenced tombstone", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[1] = rrE(rrM3, "rr_b3", "blocked")
		}},
		{"202 completed for an open tombstone", blocked, "want completed tombstone", func(w *rrWorld) {
			rrEntriesOf(w.body[0])[1] = rrE(rrM2, "rr_a2", "completed")
		}},
		{"202 completed but the scope survived", bWins, "want completed tombstone", func(w *rrWorld) {
			s := w.snap[rrM3.repo]
			s.scope = true
			w.snap[rrM3.repo] = s
		}},
		{"202 completed with no tombstone", bWins, "want completed tombstone", func(w *rrWorld) { w.snap[rrM3.repo] = rrNoSnap }},
		{"202 names a retirement id the row does not carry", bWins, "want completed tombstone rr_bX", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[1]["retirement_id"] = "rr_bX"
		}},
		{"202 retirement id not a server id", bWins, "server rr_ id", func(w *rrWorld) { rrEntriesOf(w.body[1])[0]["retirement_id"] = "" }},
		{"202 duplicate on a fresh key", bWins, "duplicate = true", func(w *rrWorld) { w.body[1]["duplicate"] = true }},
		{"202 duplicate missing", bWins, "body keys", func(w *rrWorld) { delete(w.body[1], "duplicate") }},
		{"202 echoes the other key", bWins, "idempotency_key", func(w *rrWorld) { w.body[1]["idempotency_key"] = "o-key-a" }},
		{"202 leaks a backend field", bWins, "body keys", func(w *rrWorld) { w.body[1]["cause"] = "pq: duplicate key" }},
		{"202 status not accepted", bWins, "status", func(w *rrWorld) { w.body[1]["status"] = "done" }},
		{"202 outcome outside completed/blocked", bWins, "want completed or blocked", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[0]["outcome"] = "refused"
		}},
		{"blocked with an undesigned reason", blocked, "blocked_reason", func(w *rrWorld) {
			rrEntriesOf(w.body[0])[1]["blocked_reason"] = "lock_timeout"
		}},
		{"blocked without its detail", blocked, "blocked_detail", func(w *rrWorld) { rrEntriesOf(w.body[0])[1]["blocked_detail"] = "" }},
		{"completed carrying blocked fields", bWins, "completed entry keys", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[0]["blocked_reason"] = "scope_lock_busy"
		}},
		{"both requests 202", bWins, "both overlapping", func(w *rrWorld) {
			w.codes[0], w.body[0] = 202, rrAcceptedBody("o-key-a", false, rrE(rrM1, "rr_a1", "completed"), rrE(rrM2, "rr_a2", "completed"))
		}},
		{"no request 202", bWins, "no overlapping request", func(w *rrWorld) { w.codes[1] = 409 }},
		{"loser 500", bWins, "409 Conflict (already open)", func(w *rrWorld) { w.codes[0] = 500 }},
		{"409 with backend detail", bWins, "want Conflict /", func(w *rrWorld) { w.body[0]["detail"] = "pq: unique violation" }},
		{"409 claims it marked the shared repo", aWins, "which the 202 also owns", func(w *rrWorld) {
			rrEntriesOf(w.body[1])[1]["outcome"] = "refused"
		}},
		{"409 refuses a repo the 202 never marked", bWins, "which the 202 did not mark", func(w *rrWorld) {
			rrEntriesOf(w.body[0])[1]["outcome"] = "not_attempted"
		}},
		{"409 not_attempted before refused", aWins, "refused after not_attempted", func(w *rrWorld) {
			e := rrEntriesOf(w.body[1])
			e[0]["outcome"], e[1]["outcome"] = "not_attempted", "refused"
		}},
		{"409 names no refused repo", aWins, "no refused repository", func(w *rrWorld) { rrEntriesOf(w.body[1])[0]["outcome"] = "not_attempted" }},
		{"409 outcome failed", aWins, "want refused or not_attempted", func(w *rrWorld) { rrEntriesOf(w.body[1])[0]["outcome"] = "failed" }},
		{"409 drops an entry", aWins, "one entry per requested", func(w *rrWorld) { w.body[1]["retirements"] = rrEntriesOf(w.body[1])[:1] }},
		{"409 marked prefix with no row", bWins, "want open fenced tombstone", func(w *rrWorld) { w.snap[rrM1.repo] = rrNoSnap }},
		{"409 marked prefix row already complete", bWins, "want open fenced tombstone", func(w *rrWorld) { w.snap[rrM1.repo] = rrDoneSnap("rr_a1") }},
		{"row no answer explains", aWins, "no answer marked it", func(w *rrWorld) { w.snap[rrM3.repo] = rrOpenSnap("rr_b3") }},
		{"no-row repo lost its scope", aWins, "no answer marked it", func(w *rrWorld) { w.snap[rrM3.repo] = rrRowSnap{} }},
		{"400 names a selector the winner never purged", a400, "which no 202 completed", func(w *rrWorld) {
			w.body[1] = rrUnresolvedBody(rrM3.scope)
		}},
		{"400 names a selector twice", a400, "names no remaining request selector", func(w *rrWorld) {
			w.body[1] = rrUnresolvedBody(rrM2.scope, rrM2.scope)
		}},
		{"400 names a foreign selector", a400, "names no remaining request selector", func(w *rrWorld) {
			w.body[1] = rrUnresolvedBody(rrM1.scope)
		}},
		{"400 for another cause", a400, "unresolved-selector refusal", func(w *rrWorld) {
			w.body[1]["detail"] = "reason is required and must explain why the retirement is safe"
		}},
		{"400 recorded a row", b400, "no answer marked it", func(w *rrWorld) { w.snap[rrM1.repo] = rrOpenSnap("rr_a1") }},
		{"400 for a blocked, not purged, repo", blocked, "which no 202 completed", func(w *rrWorld) {
			w.codes[1], w.body[1] = 400, rrUnresolvedBody(rrM2.scope)
		}},
	}
	for _, m := range mutants {
		w := rrScenarios[m.base]()
		m.mutate(&w)
		_, err := rrRunOverlap(w)
		if err == nil || !strings.Contains(err.Error(), m.want) {
			t.Errorf("mutant %q survived or failed for the wrong clause: err = %v, want %q", m.name, err, m.want)
		}
	}
}
