// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strings"
	"testing"
)

// Convergence and same-key burst halves of the contention mutant table:
// the designed answers pass, and each mutant of a contract clause fails
// naming that clause.

func TestRRContentionConvergeContract(t *testing.T) {
	t.Parallel()
	type conv struct {
		e     rrRepoExpect
		code  int
		body  map[string]any
		after rrRowSnap
	}
	designed := map[string]func() conv{
		"no row opens and completes": func() conv {
			return conv{
				rrRepoExpect{kind: rrNoRow, key: "o-key-b"},
				202,
				rrAcceptedBody("o-key-b", false, rrE(rrM3, "rr_n3", "completed")), rrDoneSnap("rr_n3"),
			}
		},
		"open row resumes and completes": func() conv {
			return conv{
				rrRepoExpect{kind: rrOpenRow, id: "rr_a1", key: "o-key-b"},
				202,
				rrAcceptedBody("o-key-b", true, rrE(rrM3, "rr_a1", "completed")), rrDoneSnap("rr_a1"),
			}
		},
		"completed re-POST is the terminal 400": func() conv {
			return conv{
				rrRepoExpect{kind: rrCompleteRow, id: "rr_b3", key: "o-key-b"},
				400,
				rrUnresolvedBody(rrM3.scope), rrDoneSnap("rr_b3"),
			}
		},
	}
	run := func(c conv) error { return rrCheckConverge(rrM3, c.e, rrAnswer(c.code, c.body), c.after) }
	for name, build := range designed {
		if err := run(build()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	open, none, done := "open row resumes and completes", "no row opens and completes", "completed re-POST is the terminal 400"
	mutants := []struct {
		name, base, want string
		mutate           func(*conv)
	}{
		{"resume names a new row", open, "resumed retirement_id", func(c *conv) {
			rrEntriesOf(c.body)[0]["retirement_id"], c.after.id = "rr_new", "rr_new"
		}},
		{"resume reports fresh", open, "duplicate = false", func(c *conv) { c.body["duplicate"] = false }},
		{"fresh open reports duplicate", none, "duplicate = true", func(c *conv) { c.body["duplicate"] = true }},
		{"converge 202 blocked", none, "want completed", func(c *conv) { rrEntriesOf(c.body)[0] = rrE(rrM3, "rr_n3", "blocked") }},
		{"converge 202 but the row stayed open", none, "want completed tombstone", func(c *conv) { c.after = rrOpenSnap("rr_n3") }},
		{"converge 202 but the scope survived", open, "want completed tombstone", func(c *conv) { c.after.scope = true }},
		{"converge names another repo", none, "entry 0 names", func(c *conv) { rrEntriesOf(c.body)[0] = rrE(rrM2, "rr_n3", "completed") }},
		{"converge non-202", none, "want 202", func(c *conv) { c.code = 500 }},
		{"completed re-POST replays 202", done, "terminal 400", func(c *conv) {
			c.code, c.body = 202, rrAcceptedBody("o-key-b", true, rrE(rrM3, "rr_b3", "completed"))
		}},
		{"completed re-POST opened a row", done, "want completed tombstone rr_b3", func(c *conv) { c.after = rrOpenSnap("rr_x") }},
		{"completed re-POST 400 for another cause", done, "unresolved-selector refusal", func(c *conv) {
			c.body["detail"] = "idempotency_key is required to make retirement safe under retries"
		}},
	}
	for _, m := range mutants {
		c := designed[m.base]()
		m.mutate(&c)
		if err := run(c); err == nil || !strings.Contains(err.Error(), m.want) {
			t.Errorf("mutant %q survived or failed for the wrong clause: err = %v, want %q", m.name, err, m.want)
		}
	}
}

func TestRRContentionBurstContract(t *testing.T) {
	t.Parallel()
	s := rrSeed{repo: "repository:r_c", scope: "git-repository-scope:repository:r_c", key: "c-key"}
	type burst struct {
		codes  []int
		bodies []map[string]any
		final  rrRowSnap
	}
	designed := func() burst {
		return burst{
			codes: []int{202, 500, 202, 400, 409, 202, 500},
			bodies: []map[string]any{
				rrAcceptedBody("c-key", false, rrE(s, "rr_c", "completed")),
				rrFailureBody(500, "c-key", true, rrDetailFailed, rrE(s, "rr_own", "refused")),
				rrAcceptedBody("c-key", true, rrE(s, "rr_c", "blocked")),
				rrUnresolvedBody(s.scope),
				rrFailureBody(409, "c-key", true, rrDetailFenceRefused+"lock_timeout", rrE(s, "rr_own2", "refused")),
				rrAcceptedBody("c-key", true, rrE(s, "rr_c", "completed")),
				// A same-key mark that lost the insert race (measured).
				rrFailureBody(500, "c-key", false, rrDetailFailed, rrE(s, "rr_lost", "failed")),
			},
			final: rrDoneSnap("rr_c"),
		}
	}
	run := func(b burst) error {
		answers := make([]skipAnswer, len(b.codes))
		for i := range answers {
			answers[i] = rrAnswer(b.codes[i], b.bodies[i])
		}
		_, _, err := rrCheckBurst(s, answers, b.final)
		return err
	}
	if err := run(designed()); err != nil {
		t.Fatalf("designed burst: %v", err)
	}
	mutants := []struct {
		name, want string
		mutate     func(*burst)
	}{
		{"two answers opened the row", "exactly the one", func(b *burst) { b.bodies[5]["duplicate"] = false }},
		{"fresh refusal that is not the opener", "neither the opener nor a lost mark", func(b *burst) { b.bodies[1]["duplicate"] = false }},
		{"fresh 409 that is not the opener", "neither the opener nor a lost mark", func(b *burst) { b.bodies[4]["duplicate"] = false }},
		{"no answer opened the row", "exactly the one", func(b *burst) { b.bodies[0]["duplicate"] = true }},
		{"202 names another tombstone", "the one tombstone", func(b *burst) { rrEntriesOf(b.bodies[5])[0]["retirement_id"] = "rr_other" }},
		{"202 blocked terminal_not_reached", "blocked_reason", func(b *burst) { rrEntriesOf(b.bodies[2])[0]["blocked_reason"] = "terminal_not_reached" }},
		{"no completion", "at least 1", func(b *burst) {
			rrEntriesOf(b.bodies[0])[0] = rrE(s, "rr_c", "blocked")
			rrEntriesOf(b.bodies[5])[0] = rrE(s, "rr_c", "blocked")
		}},
		{"500 with backend text", "fixed failure", func(b *burst) { b.bodies[1]["detail"] = "pq: deadlock detected" }},
		{"500 outcome completed", "want one of", func(b *burst) { rrEntriesOf(b.bodies[1])[0]["outcome"] = "completed" }},
		{"409 unbounded reason", "bounded fence refusal", func(b *burst) { b.bodies[4]["detail"] = rrDetailFenceRefused + "pq: canceling" }},
		{"409 outcome failed", "want one of", func(b *burst) { rrEntriesOf(b.bodies[4])[0]["outcome"] = "failed" }},
		{"final row not complete", "want completed tombstone", func(b *burst) { b.final = rrOpenSnap("rr_c") }},
		{"undesigned status", "want 202/400/409/500", func(b *burst) { b.codes[1] = 503 }},
		{"202 with two entries", "one entry per requested", func(b *burst) {
			b.bodies[0]["retirements"] = append(rrEntriesOf(b.bodies[0]), rrE(s, "rr_c", "completed"))
		}},
		{"400 names another selector", "names no remaining request selector", func(b *burst) { b.bodies[3] = rrUnresolvedBody("other") }},
		{"failure body names another key", "idempotency_key", func(b *burst) { b.bodies[1]["idempotency_key"] = "x" }},
	}
	for _, m := range mutants {
		b := designed()
		m.mutate(&b)
		if err := run(b); err == nil || !strings.Contains(err.Error(), m.want) {
			t.Errorf("mutant %q survived or failed for the wrong clause: err = %v, want %q", m.name, err, m.want)
		}
	}
}
