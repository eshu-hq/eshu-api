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
		"no row opens and retires": func() conv {
			return conv{
				rrRepoExpect{kind: rrNoRow, key: "o-key-b"},
				202,
				rrAcceptedBody("o-key-b", false, rrE(rrM3, "rr_n3", "retiring")), rrRetiringSnap("rr_n3"),
			}
		},
		"marked row resumes and retires": func() conv {
			return conv{
				rrRepoExpect{kind: rrMarkedRow, id: "rr_a1", key: "o-key-b"},
				202,
				rrAcceptedBody("o-key-b", true, rrE(rrM3, "rr_a1", "retiring")), rrRetiringSnap("rr_a1"),
			}
		},
		"retiring row replays duplicate": func() conv {
			return conv{
				rrRepoExpect{kind: rrRetiringRow, id: "rr_b3", key: "o-key-b"},
				202,
				rrAcceptedBody("o-key-b", true, rrE(rrM3, "rr_b3", "retiring")), rrRetiringSnap("rr_b3"),
			}
		},
	}
	run := func(c conv) error { return rrCheckConverge(rrM3, c.e, rrAnswer(c.code, c.body), c.after) }
	for name, build := range designed {
		if err := run(build()); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	marked, none, retiring := "marked row resumes and retires", "no row opens and retires", "retiring row replays duplicate"
	mutants := []struct {
		name, base, want string
		mutate           func(*conv)
	}{
		{"resume names a new row", marked, "resumed retirement_id", func(c *conv) {
			rrEntriesOf(c.body)[0]["retirement_id"], c.after.id = "rr_new", "rr_new"
		}},
		{"resume reports fresh", marked, "duplicate = false", func(c *conv) { c.body["duplicate"] = false }},
		{"retiring replay reports fresh", retiring, "duplicate = false", func(c *conv) { c.body["duplicate"] = false }},
		{"retiring replay names a new row", retiring, "resumed retirement_id", func(c *conv) {
			rrEntriesOf(c.body)[0]["retirement_id"], c.after.id = "rr_new", "rr_new"
		}},
		{"fresh open reports duplicate", none, "duplicate = true", func(c *conv) { c.body["duplicate"] = true }},
		{"converge 202 completed", none, "want retiring", func(c *conv) { rrEntriesOf(c.body)[0] = rrE(rrM3, "rr_n3", "completed") }},
		{"converge 202 blocked", none, "want retiring", func(c *conv) { rrEntriesOf(c.body)[0] = rrE(rrM3, "rr_n3", "blocked") }},
		{"converge 202 but the row stayed unfenced", none, "want fenced retiring tombstone", func(c *conv) { c.after = rrMarkedSnap("rr_n3") }},
		{"converge 202 but the scope was purged", marked, "want fenced retiring tombstone", func(c *conv) { c.after.scope = false }},
		{"converge names another repo", none, "entry 0 names", func(c *conv) { rrEntriesOf(c.body)[0] = rrE(rrM2, "rr_n3", "retiring") }},
		{"converge non-202", none, "want 202", func(c *conv) { c.code = 500 }},
		{"converge status not accepted", none, "converge status", func(c *conv) { c.body["status"] = "done" }},
		{"retiring replay 400", retiring, "want 202", func(c *conv) { c.code = 400 }},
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
			codes: []int{202, 500, 409, 202, 500},
			bodies: []map[string]any{
				rrAcceptedBody("c-key", false, rrE(s, "rr_c", "retiring")),
				rrFailureBody(500, "c-key", true, rrDetailFailed, rrE(s, "rr_own", "refused")),
				rrFailureBody(409, "c-key", true, rrDetailFenceRefused+"lock_timeout", rrE(s, "rr_own2", "refused")),
				rrAcceptedBody("c-key", true, rrE(s, "rr_c", "retiring")),
				// A same-key mark that lost the insert race (measured).
				rrFailureBody(500, "c-key", false, rrDetailFailed, rrE(s, "rr_lost", "failed")),
			},
			final: rrRetiringSnap("rr_c"),
		}
	}
	run := func(b burst) error {
		answers := make([]skipAnswer, len(b.codes))
		for i := range answers {
			answers[i] = rrAnswer(b.codes[i], b.bodies[i])
		}
		_, err := rrCheckBurst(s, answers, b.final)
		return err
	}
	if err := run(designed()); err != nil {
		t.Fatalf("designed burst: %v", err)
	}
	mutants := []struct {
		name, want string
		mutate     func(*burst)
	}{
		{"two answers opened the row", "exactly the one", func(b *burst) { b.bodies[3]["duplicate"] = false }},
		{"fresh refusal that is not the opener", "neither the opener nor a lost mark", func(b *burst) { b.bodies[1]["duplicate"] = false }},
		{"fresh 409 that is not the opener", "neither the opener nor a lost mark", func(b *burst) { b.bodies[2]["duplicate"] = false }},
		{"no answer opened the row", "exactly the one", func(b *burst) { b.bodies[0]["duplicate"] = true }},
		{"202 names another tombstone", "the one tombstone", func(b *burst) { rrEntriesOf(b.bodies[3])[0]["retirement_id"] = "rr_other" }},
		{"202 outcome completed", "want retiring", func(b *burst) { rrEntriesOf(b.bodies[3])[0]["outcome"] = "completed" }},
		{"202 outcome blocked", "want retiring", func(b *burst) { rrEntriesOf(b.bodies[3])[0]["outcome"] = "blocked" }},
		{"202 status not accepted", "burst 202 status", func(b *burst) { b.bodies[0]["status"] = "done" }},
		{"no retiring 202", "at least 1", func(b *burst) {
			b.codes[0], b.bodies[0] = 500, rrFailureBody(500, "c-key", false, rrDetailFailed, rrE(s, "rr_c", "refused"))
			b.codes[3], b.bodies[3] = 500, rrFailureBody(500, "c-key", true, rrDetailFailed, rrE(s, "rr_c", "refused"))
		}},
		{"500 with backend text", "fixed failure", func(b *burst) { b.bodies[1]["detail"] = "pq: deadlock detected" }},
		{"500 outcome retiring", "want one of", func(b *burst) { rrEntriesOf(b.bodies[1])[0]["outcome"] = "retiring" }},
		{"409 unbounded reason", "bounded fence refusal", func(b *burst) { b.bodies[2]["detail"] = rrDetailFenceRefused + "pq: canceling" }},
		{"409 outcome failed", "want one of", func(b *burst) { rrEntriesOf(b.bodies[2])[0]["outcome"] = "failed" }},
		{"final row unfenced", "want fenced retiring tombstone", func(b *burst) { b.final = rrMarkedSnap("rr_c") }},
		{"final row scope purged", "want fenced retiring tombstone", func(b *burst) { b.final.scope = false }},
		{"undesigned status 400", "want 202/409/500", func(b *burst) { b.codes[1] = 400 }},
		{"undesigned status 503", "want 202/409/500", func(b *burst) { b.codes[1] = 503 }},
		{"202 with two entries", "one entry per requested", func(b *burst) {
			b.bodies[0]["retirements"] = append(rrEntriesOf(b.bodies[0]), rrE(s, "rr_c", "retiring"))
		}},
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
