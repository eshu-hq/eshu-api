// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package querycontract

import (
	"context"
	"reflect"
	"testing"
	"time"
)

// TestRepositoryAccessFilterEdges proves the empty, unscoped, and
// pass-through edges of the access filter.
func TestRepositoryAccessFilterEdges(t *testing.T) {
	t.Parallel()

	if !(RepositoryAccessFilter{}).Empty() {
		t.Fatal("zero filter reports non-empty, want true")
	}
	if (RepositoryAccessFilter{AllScopes: true}).Empty() {
		t.Fatal("unscoped filter reports empty, want false")
	}
	if scopedTestFilter().Empty() {
		t.Fatal("scoped filter reports empty, want false")
	}
	open := RepositoryAccessFilter{AllScopes: true}
	if got := open.GraphWhereClause("n"); got != "" {
		t.Fatalf("unscoped GraphWhereClause = %q, want empty", got)
	}
	if got := open.GraphWhereClauseOnProperty("w", "repo_id"); got != "" {
		t.Fatalf("unscoped GraphWhereClauseOnProperty = %q, want empty", got)
	}
	rows := []map[string]any{{"id": "repo-a"}, {"other": 1}}
	if got := open.FilterRepositoryMaps(rows); !reflect.DeepEqual(got, rows) {
		t.Fatalf("unscoped FilterRepositoryMaps = %#v, want passthrough", got)
	}
	if got := scopedTestFilter().FilterRepositoryMaps(rows); len(got) != 1 {
		t.Fatalf("scoped FilterRepositoryMaps = %#v, want only the id row", got)
	}
	if got := (RepositoryAccessFilter{AllowedScopeIDs: []string{"s"}}).GrantedScopeIDs(); !reflect.DeepEqual(got, []string{"s"}) {
		t.Fatalf("scope-only GrantedScopeIDs = %#v, want [s]", got)
	}
	if got := (RepositoryAccessFilter{}).GrantedScopeIDs(); got != nil {
		t.Fatalf("empty GrantedScopeIDs = %#v, want nil", got)
	}
	if scalars, capped := ScopeGrantInlineScalars(nil, nil); len(scalars) != 0 || capped {
		t.Fatalf("empty scalars = (%#v, %v), want (empty, false)", scalars, capped)
	}
}

// TestDocumentationTargetRefsBranches proves direct-target and
// repository-fallback selection plus explicit-filter matching.
func TestDocumentationTargetRefsBranches(t *testing.T) {
	t.Parallel()

	direct := DocumentationTargetRefs(DocumentationTargetScope{TargetKind: "repository", TargetID: "shop"})
	if len(direct) != 1 || direct[0] != (DocumentationTargetRef{Kind: "repository", ID: "shop"}) {
		t.Fatalf("direct refs = %#v, want the repository ref", direct)
	}
	fallback := DocumentationTargetRefs(DocumentationTargetScope{TargetID: "shop"})
	if len(fallback) != 1 || fallback[0] != (DocumentationTargetRef{Kind: "", ID: "shop"}) {
		t.Fatalf("fallback refs = %#v, want the blank-kind wildcard ref", fallback)
	}
	mixed := []map[string]any{
		{"candidate_refs": []map[string]string{{"kind": "service", "id": "svc"}}},
		{"candidate_refs": []map[string]string{{"kind": "service"}}},
		{"candidate_refs": []map[string]string{{"id": "svc"}}},
	}
	filter := DocumentationFindingFilter{TargetKind: "service", TargetID: "svc"}
	got := storyTargetDocumentationFindings(filter, mixed)
	if len(got) != 1 {
		t.Fatalf("explicit findings = %#v, want only the exact match", got)
	}
	factsOnly := DocumentationFindingListReadModel{
		Coverage: DocumentationTargetCoverage{TargetFactCount: 2},
	}
	doc, err := LoadStoryTargetDocumentation(context.Background(),
		documentationStoryStubStore{readModel: factsOnly},
		DocumentationFindingFilter{Repository: "shop"})
	if err != nil {
		t.Fatalf("facts-only load err = %v, want nil", err)
	}
	if doc["finding_count"] != 0 || doc["findings"] == nil {
		t.Fatalf("facts-only doc = %#v, want normalized empty findings", doc)
	}
}

// TestContextPartialReasons proves limitation promotion with dedup,
// sorting, and blank skipping.
func TestContextPartialReasons(t *testing.T) {
	t.Parallel()

	ctx := map[string]any{"limitations": []string{"b", "", "a", "a"}}
	if got := ContextPartialReasons(ctx, "c", ""); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("partial reasons = %#v, want [a b c]", got)
	}
	if got := ContextPartialReasons(map[string]any{}); got == nil || len(got) != 0 {
		t.Fatalf("empty partial reasons = %#v, want empty non-nil", got)
	}
}

// TestWorkloadContextResultLimits proves fan-out capping with the
// surface-selected drilldown handle.
func TestWorkloadContextResultLimits(t *testing.T) {
	t.Parallel()

	many := make([]any, 0, ContextStoryItemLimit+1)
	for i := 0; i <= ContextStoryItemLimit; i++ {
		many = append(many, map[string]any{"id": i})
	}
	ctx := map[string]any{
		"instances":             many,
		"dependents":            []any{map[string]any{"id": "d"}},
		"consumer_repositories": []any{map[string]any{"id": "c"}},
	}
	limits := WorkloadContextResultLimits(ctx, "workload-1", "story")
	if limits["instance_count"] != ContextStoryItemLimit+1 || limits["dependent_count"] != 1 || limits["consumer_count"] != 1 {
		t.Fatalf("limits = %#v, want fan-out totals", limits)
	}
	if limits["truncated"] != true {
		t.Fatalf("limits = %#v, want truncated after the instance cut", limits)
	}
	if limits["drilldown_tool"] != "get_workload_context" {
		t.Fatalf("limits = %#v, want the story-surface drilldown", limits)
	}
	if limits["context_path"] != "/api/v0/workloads/workload-1/context" {
		t.Fatalf("limits = %#v, want the workload context path", limits)
	}
	bare := WorkloadContextResultLimits(map[string]any{}, "workload-1", "context")
	if bare["instance_count"] != 0 || bare["truncated"] != false {
		t.Fatalf("bare limits = %#v, want zero totals untruncated", bare)
	}
	if bare["drilldown_tool"] != "get_workload_story" {
		t.Fatalf("bare limits = %#v, want the context-surface drilldown", bare)
	}
}

// TestContextEvidenceRowCountProves shapes over lists, maps, and the
// relationship overview shortcut.
func TestContextEvidenceRowCountProves(t *testing.T) {
	t.Parallel()

	rows := []map[string]any{{"a": 1}, {"b": 2}}
	if got := contextEvidenceRowCount("items", rows); got != 2 {
		t.Fatalf("list rows = %d, want 2", got)
	}
	if got := contextEvidenceRowCount("names", []string{"a"}); got != 1 {
		t.Fatalf("string rows = %d, want 1", got)
	}
	overview := map[string]any{"relationship_count": 7, "relationships": []any{1, 2}}
	if got := contextEvidenceRowCount("relationship_overview", overview); got != 7 {
		t.Fatalf("overview rows = %d, want the declared count", got)
	}
	fallback := map[string]any{"relationships": []any{1, 2, 3}}
	if got := contextEvidenceRowCount("relationship_overview", fallback); got != 3 {
		t.Fatalf("overview fallback rows = %d, want the list length", got)
	}
	if got := contextEvidenceRowCount("other", 42); got != 0 {
		t.Fatalf("scalar rows = %d, want 0", got)
	}
}

// TestTruncateUTF8ByBytes proves byte-bounded prefixes never split a
// code point.
func TestTruncateUTF8ByBytes(t *testing.T) {
	t.Parallel()

	if got := truncateUTF8ByBytes("anything", 0); got != "" {
		t.Fatalf("zero limit = %q, want empty", got)
	}
	if got := truncateUTF8ByBytes("abc", 10); got != "abc" {
		t.Fatalf("short value = %q, want untouched", got)
	}
	if got := truncateUTF8ByBytes("abcdef", 4); got != "abcd" {
		t.Fatalf("ascii cut = %q, want abcd", got)
	}
	if got := truncateUTF8ByBytes("héllo", 3); got != "hé" {
		t.Fatalf("multibyte cut = %q, want hé without splitting é", got)
	}
	if got := truncateUTF8ByBytes("héllo", 2); got != "h" {
		t.Fatalf("tight multibyte cut = %q, want h", got)
	}
	if got := truncateUTF8ByBytes("héllo", 4); got != "hél" {
		t.Fatalf("multibyte fit = %q, want hél", got)
	}
}

// TestRequestStagesClock proves the clock round-trips through context
// and recording without one stays silent.
func TestRequestStagesClock(t *testing.T) {
	t.Parallel()

	if got := requestStagesOf(context.Background()); got != nil {
		t.Fatalf("clock-less stages = %#v, want nil", got)
	}
	ctx, stages := WithRequestStages(context.Background())
	if stages == nil || requestStagesOf(ctx) != stages {
		t.Fatal("request stages did not round-trip through context")
	}
	ObservePG(context.Background(), time.Second)
	ObservePG(ctx, time.Second)
}

// TestRelationshipConfidenceBasis proves the precedence ladder from
// assertion override down to empty.
func TestRelationshipConfidenceBasis(t *testing.T) {
	t.Parallel()

	if got := RelationshipConfidenceBasis(map[string]any{"confidence": 0}); got != "" {
		t.Fatalf("zero confidence basis = %q, want empty", got)
	}
	assertion := map[string]any{"confidence": 0.9, "resolution_source": " Assertion ", "evidence_count": 5}
	if got := RelationshipConfidenceBasis(assertion); got != "assertion_override" {
		t.Fatalf("assertion basis = %q, want assertion_override", got)
	}
	aggregate := map[string]any{"confidence": 0.9, "evidence_count": 3}
	if got := RelationshipConfidenceBasis(aggregate); got != "evidence_aggregate" {
		t.Fatalf("aggregate basis = %q, want evidence_aggregate", got)
	}
	single := map[string]any{"confidence": 0.9, "evidence_count": 1}
	if got := RelationshipConfidenceBasis(single); got != "evidence_constant" {
		t.Fatalf("single basis = %q, want evidence_constant", got)
	}
	typed := map[string]any{"confidence": 0.9, "evidence_type": "import"}
	if got := RelationshipConfidenceBasis(typed); got != "evidence_constant" {
		t.Fatalf("typed basis = %q, want evidence_constant", got)
	}
	if got := RelationshipConfidenceBasis(map[string]any{"confidence": 0.9}); got != "" {
		t.Fatalf("evidenceless basis = %q, want empty", got)
	}
}

// TestEntityContentSearchRowFull proves every optional field lands on the
// wire row when present.
func TestEntityContentSearchRowFull(t *testing.T) {
	t.Parallel()

	position := 3
	row := EntityContentSearchRow(EntityContent{
		EntityID: "e", RepoID: "r", RepoName: "shop", RelativePath: "a.go",
		EntityType: "Function", EntityName: "serve", StartLine: 1, EndLine: 5,
		Language: "go", SourceCache: "src", Metadata: map[string]any{"k": "v"},
		SearchBackend: "hybrid", PagePosition: &position,
	})
	for _, key := range []string{"repo_name", "language", "source_cache", "metadata", "search_backend", PagePositionKey} {
		if _, ok := row[key]; !ok {
			t.Fatalf("full row misses %q: %#v", key, row)
		}
	}
	if row[PagePositionKey] != 3 {
		t.Fatalf("page position = %#v, want 3", row[PagePositionKey])
	}
}
