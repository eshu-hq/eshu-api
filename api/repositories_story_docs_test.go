// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Repositories L6 story documentation ordering (epic #69,
// repositories wave, census docs/decisions/repositories-
// census.md L6): the pin orders the findings and
// target-facts reads in SQL (observed_at DESC, fact_id
// DESC) with no Go sort, so the fakes serve pin order and
// the repo-keyed lookup resolves exact and JSON-carried
// repo ids without substring false-positives.

// storyDocFindingRow builds one canned finding payload with
// the pin's read shape: the ACL fields the pin's disclosure
// pass reads, the target ref the readback anchors on, and
// the ordered observed_at.
func storyDocFindingRow(findingID, title, observedAt string) []any {
	return []any{fmt.Sprintf(`{"finding_id":%q,"title":%q,"repository_id":"repo-current","candidate_refs":[{"kind":"repository","id":"repo-current"}],"permissions":{"viewer_can_read_source":true,"source_acl_evaluated":true},"observed_at":%q,"generation_id":"gen-1","scope_id":"scope-1"}`,
		findingID, title, observedAt)}
}

// TestRepositoriesStoryDocFindingsPinOrder pins the
// findings fake to the pin's SQL order: three findings
// seeded old/new/mid render new/mid/old, still 200 on all
// three legs.
func TestRepositoriesStoryDocFindingsPinOrder(t *testing.T) {
	t.Parallel()
	seed := repositoriesStorySeed()
	base := seed.built.Add(-3 * time.Hour).UTC()
	// Deliberately scrambled seed order: the served order
	// must come from the fake's pin-order sort, never from
	// the seed arrangement.
	seed.story.docFindings["repo-current"] = [][]any{
		storyDocFindingRow("doc-old", "Old Title", base.Format(time.RFC3339Nano)),
		storyDocFindingRow("doc-new", "New Title", base.Add(2*time.Hour).Format(time.RFC3339Nano)),
		storyDocFindingRow("doc-mid", "Mid Title", base.Add(time.Hour).Format(time.RFC3339Nano)),
	}
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), repositoriesStoryGraph(t, seed))
	runRepositoriesStoryDifferential(t, "repositories-storydocorder",
		[]repositoriesParityInput{
			{"findings pin order", "/api/v0/repositories/repo-current/story", ""},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-current/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story docorder = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"finding_count":3`, `"doc-new"`, `"doc-mid"`, `"doc-old"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("story docorder lacks %s: %.600q", want, body)
		}
	}
	newIdx, midIdx, oldIdx := strings.Index(body, `"doc-new"`), strings.Index(body, `"doc-mid"`), strings.Index(body, `"doc-old"`)
	if newIdx > midIdx || midIdx > oldIdx {
		t.Errorf("story findings order = %d,%d,%d, want new < mid < old (pin observed_at DESC)",
			newIdx, midIdx, oldIdx)
	}
}

// TestRepositoriesStoryDocTargetFactsDropSet pins the
// target-facts drop-set to live SQL: over 12 related facts
// the pin keeps the 10 newest and drops the 2 oldest, still
// 200 on all three legs.
func TestRepositoriesStoryDocTargetFactsDropSet(t *testing.T) {
	t.Parallel()
	seed := repositoriesStorySeed()
	base := seed.built.Add(-3 * time.Hour).UTC()
	facts := make([][]any, 0, 12)
	for i := 0; i < 12; i++ {
		at := base.Add(time.Duration(i) * time.Minute).Format(time.RFC3339Nano)
		facts = append(facts, []any{
			storyPayload(fmt.Sprintf("fact-tf-%02d", i), "documentation_finding", "scope-1", "gen-1", at,
				`{"repository_id":"repo-current","target_repository_id":"repo-current"}`),
		})
	}
	seed.story.docFacts["repo-current"] = facts
	library := repositoriesMuxOverFake(t, repositoriesFakeDB(t, seed), repositoriesStoryGraph(t, seed))
	runRepositoriesStoryDifferential(t, "repositories-storydocfacts",
		[]repositoriesParityInput{
			{"target facts drop-set", "/api/v0/repositories/repo-current/story", ""},
		}, library)

	rec := serveRepositoriesIdentical(library, "/api/v0/repositories/repo-current/story", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("story docfacts = %d %q, want the handler 200", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, want := range []string{`"fact-tf-11"`, `"fact-tf-02"`} {
		if !strings.Contains(body, want) {
			t.Errorf("story docfacts lacks %s (newest 10 must survive): %.600q", want, body)
		}
	}
	for _, dropped := range []string{`"fact-tf-01"`, `"fact-tf-00"`} {
		if strings.Contains(body, dropped) {
			t.Errorf("story docfacts carries %s past the 10-fact page: %.600q", dropped, body)
		}
	}
}

// TestStoryDocRepoKeying pins the repo-keyed documentation
// lookup: the Repository filter's verbatim repo id resolves
// by exact match, the target-facts JSON containment
// predicates resolve by quoted match, a superstring arg
// resolves to nothing, and a facts-only repo resolves.
func TestStoryDocRepoKeying(t *testing.T) {
	t.Parallel()
	seed := repositoriesStorySeed()
	seed.story.docFacts["repo-factsonly"] = [][]any{{
		storyPayload("fact-x-1", "documentation_finding", "scope-9", "gen-9",
			seed.built.Format(time.RFC3339Nano),
			`{"repository_id":"repo-factsonly","target_repository_id":"repo-factsonly"}`),
	}}
	strArg := func(v string) []driver.NamedValue {
		return []driver.NamedValue{{Ordinal: 1, Value: v}}
	}
	if got := storyDocRepo(seed, strArg("repo-current")); got != "repo-current" {
		t.Errorf("storyDocRepo exact = %q, want repo-current", got)
	}
	contains := strArg(`{"candidate_refs":[{"id":"repo-current","kind":"repository"}]}`)
	if got := storyDocRepo(seed, contains); got != "repo-current" {
		t.Errorf("storyDocRepo containment = %q, want repo-current", got)
	}
	if got := storyDocRepo(seed, strArg("prefix-repo-current-suffix")); got != "" {
		t.Errorf("storyDocRepo superstring = %q, want no match", got)
	}
	factsOnly := strArg(`{"candidate_refs":[{"id":"repo-factsonly","kind":"repository"}]}`)
	if got := storyDocRepo(seed, factsOnly); got != "repo-factsonly" {
		t.Errorf("storyDocRepo facts-only containment = %q, want repo-factsonly", got)
	}
	if got := storyDocRepo(seed, strArg("repo-factsonly")); got != "repo-factsonly" {
		t.Errorf("storyDocRepo facts-only exact = %q, want repo-factsonly", got)
	}
	if got := storyDocRepo(seed, strArg("repo-unknown")); got != "" {
		t.Errorf("storyDocRepo unknown = %q, want no match", got)
	}
	seed.story = nil
	if got := storyDocRepo(seed, strArg("repo-current")); got != "" {
		t.Errorf("storyDocRepo nil world = %q, want no match", got)
	}
}
