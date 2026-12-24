// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/testutil"
)

func TestOpenAPISpec_ContentEntitySchemasExposeMetadata(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(OpenAPISpec()), &spec); err != nil {
		t.Fatalf("json.Unmarshal(OpenAPISpec()) error = %v, want nil", err)
	}

	paths := testutil.MustMapField(t, spec, "paths")
	readPath := testutil.MustMapField(t, paths, "/api/v0/content/entities/read")
	readPost := testutil.MustMapField(t, readPath, "post")
	readResponses := testutil.MustMapField(t, readPost, "responses")
	readOK := testutil.MustMapField(t, readResponses, "200")
	readContent := testutil.MustMapField(t, testutil.MustMapField(t, readOK, "content"), "application/json")
	readSchema := testutil.MustMapField(t, readContent, "schema")
	if got, want := readSchema["$ref"], "#/components/schemas/EntityContent"; got != want {
		t.Fatalf("content/entities/read schema ref = %#v, want %#v", got, want)
	}

	searchPath := testutil.MustMapField(t, paths, "/api/v0/content/entities/search")
	searchPost := testutil.MustMapField(t, searchPath, "post")
	searchRequestBody := testutil.MustMapField(t, searchPost, "requestBody")
	searchRequestContent := testutil.MustMapField(t, testutil.MustMapField(t, searchRequestBody, "content"), "application/json")
	searchRequestSchema := testutil.MustMapField(t, searchRequestContent, "schema")
	searchRequestProperties := testutil.MustMapField(t, searchRequestSchema, "properties")
	if _, ok := searchRequestProperties["repo_ids"]; !ok {
		t.Fatal("content/entities/search schema missing repo_ids property")
	}
	if _, ok := searchRequestProperties["pattern"]; !ok {
		t.Fatal("content/entities/search schema missing pattern property")
	}
	offsetSchema := testutil.MustMapField(t, searchRequestProperties, "offset")
	if got, want := int(offsetSchema["maximum"].(float64)), ContentSearchMaxOffset; got != want {
		t.Fatalf("content/entities/search offset maximum = %d, want %d", got, want)
	}
	searchRequestRequirements, ok := searchRequestSchema["anyOf"].([]any)
	if !ok || len(searchRequestRequirements) != 2 {
		t.Fatalf("content/entities/search schema anyOf = %#v, want 2 pattern requirement variants", searchRequestSchema["anyOf"])
	}

	searchResponses := testutil.MustMapField(t, searchPost, "responses")
	searchOK := testutil.MustMapField(t, searchResponses, "200")
	searchContent := testutil.MustMapField(t, testutil.MustMapField(t, searchOK, "content"), "application/json")
	searchSchema := testutil.MustMapField(t, searchContent, "schema")
	if got, want := searchSchema["$ref"], "#/components/schemas/EntityContentSearchResponse"; got != want {
		t.Fatalf("content/entities/search schema ref = %#v, want %#v", got, want)
	}

	components := testutil.MustMapField(t, spec, "components")
	schemas := testutil.MustMapField(t, components, "schemas")
	entitySearchSchema := testutil.MustMapField(t, schemas, "EntityContentSearchResponse")
	entitySearchProperties := testutil.MustMapField(t, entitySearchSchema, "properties")
	for _, property := range []string{"results", "count", "limit", "offset", "truncated", "source_backend"} {
		if _, ok := entitySearchProperties[property]; !ok {
			t.Fatalf("EntityContentSearchResponse missing property %q", property)
		}
	}
	entitySchema := testutil.MustMapField(t, schemas, "EntityContent")
	entityProperties := testutil.MustMapField(t, entitySchema, "properties")
	metadata := testutil.MustMapField(t, entityProperties, "metadata")
	if got, want := metadata["type"], "object"; got != want {
		t.Fatalf("EntityContent.metadata.type = %#v, want %#v", got, want)
	}

	entityRefSchema := testutil.MustMapField(t, schemas, "EntityRef")
	entityRefProperties := testutil.MustMapField(t, entityRefSchema, "properties")
	entityRefSemanticSummary := testutil.MustMapField(t, entityRefProperties, "semantic_summary")
	if got, want := entityRefSemanticSummary["type"], "string"; got != want {
		t.Fatalf("EntityRef.semantic_summary.type = %#v, want %#v", got, want)
	}
	entityRefSemanticProfile := testutil.MustMapField(t, entityRefProperties, "semantic_profile")
	if got, want := entityRefSemanticProfile["type"], "object"; got != want {
		t.Fatalf("EntityRef.semantic_profile.type = %#v, want %#v", got, want)
	}
	entityRefMetadata := testutil.MustMapField(t, entityRefProperties, "metadata")
	if got, want := entityRefMetadata["type"], "object"; got != want {
		t.Fatalf("EntityRef.metadata.type = %#v, want %#v", got, want)
	}
	for _, field := range []string{"kind", "resource_id", "arn", "resource_type", "provider", "account_id", "region", "environment"} {
		prop := testutil.MustMapField(t, entityRefProperties, field)
		if got, want := prop["type"], "string"; got != want {
			t.Fatalf("EntityRef.%s.type = %#v, want %#v", field, got, want)
		}
	}
	entityRefNextSelector := testutil.MustMapField(t, entityRefProperties, "next_selector")
	if got, want := entityRefNextSelector["type"], "object"; got != want {
		t.Fatalf("EntityRef.next_selector.type = %#v, want %#v", got, want)
	}

	entityContextPath := testutil.MustMapField(t, paths, "/api/v0/entities/{entity_id}/context")
	entityContextGet := testutil.MustMapField(t, entityContextPath, "get")
	entityContextResponses := testutil.MustMapField(t, entityContextGet, "responses")
	entityContextOK := testutil.MustMapField(t, entityContextResponses, "200")
	entityContextContent := testutil.MustMapField(t, testutil.MustMapField(t, entityContextOK, "content"), "application/json")
	entityContextSchema := testutil.MustMapField(t, entityContextContent, "schema")
	entityContextProperties := testutil.MustMapField(t, entityContextSchema, "properties")
	entityContextMetadata := testutil.MustMapField(t, entityContextProperties, "metadata")
	if got, want := entityContextMetadata["type"], "object"; got != want {
		t.Fatalf("entity context metadata.type = %#v, want %#v", got, want)
	}
	entityContextSemanticProfile := testutil.MustMapField(t, entityContextProperties, "semantic_profile")
	if got, want := entityContextSemanticProfile["type"], "object"; got != want {
		t.Fatalf("entity context semantic_profile.type = %#v, want %#v", got, want)
	}
	entityContextStory := testutil.MustMapField(t, entityContextProperties, "story")
	if got, want := entityContextStory["type"], "string"; got != want {
		t.Fatalf("entity context story.type = %#v, want %#v", got, want)
	}

	codeSearchPath := testutil.MustMapField(t, paths, "/api/v0/code/search")
	codeSearchPost := testutil.MustMapField(t, codeSearchPath, "post")
	codeSearchResponses := testutil.MustMapField(t, codeSearchPost, "responses")
	codeSearchOK := testutil.MustMapField(t, codeSearchResponses, "200")
	codeSearchContent := testutil.MustMapField(t, testutil.MustMapField(t, codeSearchOK, "content"), "application/json")
	codeSearchSchema := testutil.MustMapField(t, codeSearchContent, "schema")
	if got, want := codeSearchSchema["$ref"], "#/components/schemas/CodeSearchResponse"; got != want {
		t.Fatalf("code/search schema ref = %#v, want %#v", got, want)
	}
	codeSearchResultSchema := testutil.MustMapField(t, schemas, "CodeSearchResult")
	codeSearchResultProperties := testutil.MustMapField(t, codeSearchResultSchema, "properties")
	codeSearchSemanticProfile := testutil.MustMapField(t, codeSearchResultProperties, "semantic_profile")
	if got, want := codeSearchSemanticProfile["type"], "object"; got != want {
		t.Fatalf("CodeSearchResult.semantic_profile.type = %#v, want %#v", got, want)
	}
	// find_code, search_entity_content, and search_file_content all emit
	// search_backend=hybrid on content rows reordered by the bounded hybrid
	// re-rank, so every returned row type must document the marker.
	for _, schemaName := range []string{"CodeSearchResult", "EntityContent", "FileContent"} {
		properties := testutil.MustMapField(t, testutil.MustMapField(t, schemas, schemaName), "properties")
		searchBackend := testutil.MustMapField(t, properties, "search_backend")
		if got, want := searchBackend["type"], "string"; got != want {
			t.Fatalf("%s.search_backend.type = %#v, want %#v", schemaName, got, want)
		}
		searchBackendEnum, ok := searchBackend["enum"].([]any)
		if !ok || len(searchBackendEnum) != 1 || searchBackendEnum[0] != "hybrid" {
			t.Fatalf("%s.search_backend.enum = %#v, want [hybrid]", schemaName, searchBackend["enum"])
		}
	}

	symbolSearchPath := testutil.MustMapField(t, paths, "/api/v0/code/symbols/search")
	symbolSearchPost := testutil.MustMapField(t, symbolSearchPath, "post")
	symbolSearchBody := testutil.MustMapField(t, testutil.MustMapField(t, symbolSearchPost, "requestBody"), "content")
	symbolSearchJSON := testutil.MustMapField(t, symbolSearchBody, "application/json")
	symbolSearchRequestSchema := testutil.MustMapField(t, symbolSearchJSON, "schema")
	if _, ok := symbolSearchRequestSchema["required"]; ok {
		t.Fatal("symbol search request should not require only symbol when query alias is documented")
	}
	anyOf, ok := symbolSearchRequestSchema["anyOf"].([]any)
	if !ok || len(anyOf) != 2 {
		t.Fatalf("symbol search request anyOf = %#v, want symbol/query alternatives", symbolSearchRequestSchema["anyOf"])
	}
	symbolSearchResponses := testutil.MustMapField(t, symbolSearchPost, "responses")
	symbolSearchOK := testutil.MustMapField(t, symbolSearchResponses, "200")
	symbolSearchContent := testutil.MustMapField(t, testutil.MustMapField(t, symbolSearchOK, "content"), "application/json")
	symbolSearchSchema := testutil.MustMapField(t, symbolSearchContent, "schema")
	if got, want := symbolSearchSchema["$ref"], "#/components/schemas/SymbolSearchResponse"; got != want {
		t.Fatalf("code/symbols/search schema ref = %#v, want %#v", got, want)
	}
	symbolSearchResultSchema := testutil.MustMapField(t, schemas, "SymbolSearchResult")
	symbolSearchResultProperties := testutil.MustMapField(t, symbolSearchResultSchema, "properties")
	if _, ok := symbolSearchResultProperties["source_handle"]; !ok {
		t.Fatal("SymbolSearchResult missing source_handle")
	}

	structuralInventoryPath := testutil.MustMapField(t, paths, "/api/v0/code/structure/inventory")
	structuralInventoryPost := testutil.MustMapField(t, structuralInventoryPath, "post")
	structuralInventoryBody := testutil.MustMapField(t, testutil.MustMapField(t, structuralInventoryPost, "requestBody"), "content")
	structuralInventoryJSON := testutil.MustMapField(t, structuralInventoryBody, "application/json")
	structuralInventoryRequestSchema := testutil.MustMapField(t, testutil.MustMapField(t, structuralInventoryJSON, "schema"), "properties")
	for _, field := range []string{"repo_id", "language", "inventory_kind", "entity_kind", "file_path", "symbol", "decorator", "method_name", "class_name", "limit", "offset"} {
		if _, ok := structuralInventoryRequestSchema[field]; !ok {
			t.Fatalf("code/structure/inventory request schema missing %s", field)
		}
	}
	structuralInventoryResponses := testutil.MustMapField(t, structuralInventoryPost, "responses")
	structuralInventoryOK := testutil.MustMapField(t, structuralInventoryResponses, "200")
	structuralInventoryContent := testutil.MustMapField(t, testutil.MustMapField(t, structuralInventoryOK, "content"), "application/json")
	structuralInventoryResponse := testutil.MustMapField(t, testutil.MustMapField(t, structuralInventoryContent, "schema"), "properties")
	for _, field := range []string{"results", "truncated", "next_offset", "source_backend"} {
		if _, ok := structuralInventoryResponse[field]; !ok {
			t.Fatalf("code/structure/inventory response schema missing %s", field)
		}
	}
	if _, ok := structuralInventoryResponse["matches"]; ok {
		t.Fatalf("code/structure/inventory response schema includes the removed matches alias (#7170)")
	}

	topicInvestigationPath := testutil.MustMapField(t, paths, "/api/v0/code/topics/investigate")
	topicInvestigationPost := testutil.MustMapField(t, topicInvestigationPath, "post")
	topicInvestigationBody := testutil.MustMapField(t, testutil.MustMapField(t, topicInvestigationPost, "requestBody"), "content")
	topicInvestigationJSON := testutil.MustMapField(t, topicInvestigationBody, "application/json")
	topicInvestigationRequest := testutil.MustMapField(t, testutil.MustMapField(t, topicInvestigationJSON, "schema"), "properties")
	for _, field := range []string{"topic", "intent", "repo_id", "language", "limit", "offset"} {
		if _, ok := topicInvestigationRequest[field]; !ok {
			t.Fatalf("code/topics/investigate request schema missing %s", field)
		}
	}
	topicInvestigationResponses := testutil.MustMapField(t, topicInvestigationPost, "responses")
	topicInvestigationOK := testutil.MustMapField(t, topicInvestigationResponses, "200")
	topicInvestigationContent := testutil.MustMapField(t, testutil.MustMapField(t, topicInvestigationOK, "content"), "application/json")
	topicInvestigationResponse := testutil.MustMapField(t, testutil.MustMapField(t, topicInvestigationContent, "schema"), "properties")
	for _, field := range []string{"evidence_groups", "matched_symbols", "call_graph_handles", "recommended_next_calls", "coverage", "truncated", "candidate_pool_truncated", "deadline_truncated"} {
		if _, ok := topicInvestigationResponse[field]; !ok {
			t.Fatalf("code/topics/investigate response schema missing %s", field)
		}
	}

	relationshipStoryPath := testutil.MustMapField(t, paths, "/api/v0/code/relationships/story")
	relationshipStoryPost := testutil.MustMapField(t, relationshipStoryPath, "post")
	relationshipStoryBody := testutil.MustMapField(t, testutil.MustMapField(t, relationshipStoryPost, "requestBody"), "content")
	relationshipStoryJSON := testutil.MustMapField(t, relationshipStoryBody, "application/json")
	relationshipStorySchema := testutil.MustMapField(t, testutil.MustMapField(t, relationshipStoryJSON, "schema"), "properties")
	for _, field := range []string{"query_type", "target", "entity_id", "direction", "relationship_type", "relationship_types", "include_transitive", "max_depth", "limit", "offset", "token_budget"} {
		if _, ok := relationshipStorySchema[field]; !ok {
			t.Fatalf("code/relationships/story request schema missing %s", field)
		}
	}
	relationshipStoryResponses := testutil.MustMapField(t, relationshipStoryPost, "responses")
	relationshipStoryOK := testutil.MustMapField(t, relationshipStoryResponses, "200")
	relationshipStoryContent := testutil.MustMapField(t, testutil.MustMapField(t, relationshipStoryOK, "content"), "application/json")
	relationshipStoryResponse := testutil.MustMapField(t, testutil.MustMapField(t, relationshipStoryContent, "schema"), "properties")
	for _, field := range []string{"target_resolution", "relationships", "class_hierarchy", "override_story", "coverage"} {
		if _, ok := relationshipStoryResponse[field]; !ok {
			t.Fatalf("code/relationships/story response schema missing %s", field)
		}
	}

	callChainPath := testutil.MustMapField(t, paths, "/api/v0/code/call-chain")
	callChainPost := testutil.MustMapField(t, callChainPath, "post")
	callChainBody := testutil.MustMapField(t, testutil.MustMapField(t, callChainPost, "requestBody"), "content")
	callChainJSON := testutil.MustMapField(t, callChainBody, "application/json")
	callChainSchema := testutil.MustMapField(t, testutil.MustMapField(t, callChainJSON, "schema"), "properties")
	if _, ok := callChainSchema["start"]; !ok {
		t.Fatal("code/call-chain request schema missing start")
	}
	if _, ok := callChainSchema["end"]; !ok {
		t.Fatal("code/call-chain request schema missing end")
	}
	if _, ok := callChainSchema["start_entity_id"]; !ok {
		t.Fatal("code/call-chain request schema missing start_entity_id")
	}
	if _, ok := callChainSchema["end_entity_id"]; !ok {
		t.Fatal("code/call-chain request schema missing end_entity_id")
	}
	if _, ok := callChainSchema["repo_id"]; !ok {
		t.Fatal("code/call-chain request schema missing repo_id")
	}
	if _, ok := callChainSchema["max_depth"]; !ok {
		t.Fatal("code/call-chain request schema missing max_depth")
	}

}
