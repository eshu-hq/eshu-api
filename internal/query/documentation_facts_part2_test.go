// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"strings"
	"testing"

	semantic "github.com/eshu-hq/eshu-api/internal/factmeta"
	"github.com/eshu-hq/eshu-api/internal/factmeta/docs"
)

func TestBuildDocumentationFactsSQLIsScopedAndBounded(t *testing.T) {
	t.Parallel()

	query, args := buildDocumentationFactsSQL(documentationFactFilter{
		FactKind:     "documentation_section",
		ScopeID:      "docs-scope",
		GenerationID: "gen-1",
		DocumentID:   "doc:confluence:123",
		SectionID:    "body",
		Query:        "deployment",
		Limit:        10,
	})

	for _, fragment := range []string{
		"fact_records.fact_kind = $1",
		"fact_records.is_tombstone = FALSE",
		"fact_records.scope_id = $2",
		"fact_records.generation_id = $3",
		"fact_records.payload->>'document_id' = $4",
		"fact_records.payload->>'section_id' = $5",
		"LOWER(",
		"fact_records.payload->>'target_uri'",
		"ORDER BY fact_records.observed_at DESC, fact_records.fact_id DESC",
		"LIMIT $7 OFFSET $8",
	} {
		if !strings.Contains(query, fragment) {
			t.Fatalf("documentation facts SQL missing fragment %q: %s", fragment, query)
		}
	}
	if got, want := args[:6], []any{
		"documentation_section",
		"docs-scope",
		"gen-1",
		"doc:confluence:123",
		"body",
		"%deployment%",
	}; !equalDocumentationAnySlice(got, want) {
		t.Fatalf("filter args = %#v, want %#v", got, want)
	}
}

func TestBuildDocumentationFactsSQLDefaultAllowlistIncludesSemanticDocumentationObservation(t *testing.T) {
	t.Parallel()

	query, _ := buildDocumentationFactsSQL(documentationFactFilter{
		ScopeID: "docs-scope",
		Limit:   10,
	})

	for _, want := range []string{
		docs.SourceFactKind,
		docs.DocumentFactKind,
		docs.SectionFactKind,
		docs.LinkFactKind,
		docs.EntityMentionFactKind,
		docs.ClaimCandidateFactKind,
		semantic.SemanticDocumentationObservationFactKind,
	} {
		if !strings.Contains(query, "'"+want+"'") {
			t.Fatalf("documentation facts default SQL allowlist missing %q: %s", want, query)
		}
	}
	for _, unexpected := range []string{
		docs.FindingFactKind,
		docs.EvidencePacketFactKind,
		semantic.SemanticCodeHintFactKind,
	} {
		if strings.Contains(query, "'"+unexpected+"'") {
			t.Fatalf("documentation facts default SQL allowlist includes %q, want provenance-only documentation facts: %s", unexpected, query)
		}
	}
}

func TestOpenAPISpecIncludesDocumentationFacts(t *testing.T) {
	t.Parallel()

	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("json.Unmarshal(OpenAPISpec()) error = %v, want nil", err)
	}
	paths := spec["paths"].(map[string]any)
	path, ok := paths["/api/v0/documentation/facts"].(map[string]any)
	if !ok {
		t.Fatal("OpenAPISpec() missing /api/v0/documentation/facts")
	}
	get := path["get"].(map[string]any)
	if got, want := get["operationId"], "listDocumentationFacts"; got != want {
		t.Fatalf("operationId = %#v, want %#v", got, want)
	}
	schema := get["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	properties := schema["properties"].(map[string]any)
	for _, name := range []string{"facts", "count", "limit", "truncated", "missing_evidence", "states", "next_cursor"} {
		if _, ok := properties[name]; !ok {
			t.Fatalf("documentation facts OpenAPI response missing %q", name)
		}
	}
	required := schema["required"].([]any)
	for _, name := range []string{"facts", "count", "limit", "truncated", "missing_evidence", "states"} {
		if !openAPIStringListIncludes(required, name) {
			t.Fatalf("documentation facts OpenAPI required fields missing %q", name)
		}
	}
	if openAPIStringListIncludes(required, "next_cursor") {
		t.Fatal("documentation facts OpenAPI requires next_cursor, want present only on truncated pages")
	}
	factKindEnum := openAPIParameterStringEnum(t, get["parameters"].([]any), "fact_kind")
	for _, name := range []string{
		documentationFactKindAliasSemanticObservation,
		documentationFactKindAliasDocumentationObservation,
		documentationFactKindAliasSemanticDocumentationObservation,
		semantic.SemanticDocumentationObservationFactKind,
	} {
		if !openAPIStringListIncludes(factKindEnum, name) {
			t.Fatalf("documentation facts OpenAPI fact_kind enum missing %q", name)
		}
	}
}

func openAPIStringListIncludes(values []any, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func openAPIParameterStringEnum(t *testing.T, parameters []any, name string) []any {
	t.Helper()

	for _, parameter := range parameters {
		row := parameter.(map[string]any)
		if row["name"] != name {
			continue
		}
		schema := row["schema"].(map[string]any)
		enum, ok := schema["enum"].([]any)
		if !ok {
			t.Fatalf("OpenAPI parameter %q enum = %#v, want string enum", name, schema["enum"])
		}
		return enum
	}
	t.Fatalf("OpenAPI parameters missing %q", name)
	return nil
}
