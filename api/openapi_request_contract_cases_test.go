// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// Body-schema sections (5-9) of TestOpenAPIRequestContract13598. Each
// check asserts the declared schema constraints first, then drives the
// mounted handler with boundary bodies at an explicit wantStatus.

// contractAssertAnyOfBranchMinLength pins the branch-scoped minLength:
// the anyOf branch requiring field must declare minLength 1 for that
// field, while the top-level property must not, so an empty unused
// alias serialized beside a valid primary selector stays spec-valid
// and matches the handler's fallback to the non-empty selector.
func contractAssertAnyOfBranchMinLength(t *testing.T, label string, schema map[string]any, fields ...string) {
	t.Helper()
	combos := contractCombos(schema, "anyOf")
	branches, _ := schema["anyOf"].([]any)
	for _, field := range fields {
		if !contractHasCombo(combos, []string{field}) {
			t.Errorf("%s anyOf = %v, want a branch requiring %s", label, combos, field)
			continue
		}
		found := false
		for _, raw := range branches {
			branch, _ := raw.(map[string]any)
			if !contractSameStrings(contractStringList(branch["required"]), []string{field}) {
				continue
			}
			found = true
			branchProp := contractProp(t, branch, field)
			if contractNum(t, branchProp, "minLength") != 1 {
				t.Errorf("%s anyOf branch %s must declare minLength 1 inside the branch", label, field)
			}
		}
		if !found {
			t.Errorf("%s anyOf branch for %s not found", label, field)
		}
		if _, has := contractProp(t, schema, field)["minLength"]; has {
			t.Errorf("%s top-level %s must not declare minLength; it belongs in the anyOf branch", label, field)
		}
	}
}

func contractItems(t *testing.T, prop map[string]any, label string) map[string]any {
	t.Helper()
	items, _ := prop["items"].(map[string]any)
	if items == nil {
		t.Fatalf("%s lacks items schema", label)
	}
	return items
}

func contractAssertClosed(t *testing.T, label string, schema map[string]any, wantProps ...string) {
	t.Helper()
	if schema["additionalProperties"] != false {
		t.Errorf("%s additionalProperties = %v, want false", label, schema["additionalProperties"])
	}
	for _, name := range wantProps {
		contractProp(t, schema, name)
	}
}

// 5. POST /code/symbols/search
func contractCheckSymbolsSearch(t *testing.T, doc map[string]any, mux http.Handler) {
	t.Helper()
	op := contractOp(t, doc, "post", "/api/v0/code/symbols/search")
	schema := contractBodySchema(t, op)
	contractAssertClosed(t, "symbols/search", schema)
	contractAssertAnyOfBranchMinLength(t, "symbols/search", schema, "symbol", "query")
	contractRunCases(t, mux, []contractCase{
		{"symbols empty object", http.MethodPost, "/api/v0/code/symbols/search", `{}`, http.StatusBadRequest},
		{"symbols empty symbol", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":""}`, http.StatusBadRequest},
		{"symbols whitespace symbol", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":"   "}`, http.StatusBadRequest},
		{"symbols empty query", http.MethodPost, "/api/v0/code/symbols/search", `{"query":""}`, http.StatusBadRequest},
		{"symbols unknown field", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":"Foo","bogus":1}`, http.StatusBadRequest},
		{"symbols query alias", http.MethodPost, "/api/v0/code/symbols/search", `{"query":"Foo"}`, http.StatusServiceUnavailable},
		{"symbols symbol", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":"Foo"}`, http.StatusServiceUnavailable},
		{"symbols empty symbol beside valid query", http.MethodPost, "/api/v0/code/symbols/search", `{"symbol":"","query":"Foo"}`, http.StatusServiceUnavailable},
	})
}

// 6. POST /code/relationships
func contractCheckRelationships(t *testing.T, doc map[string]any, mux http.Handler) {
	t.Helper()
	op := contractOp(t, doc, "post", "/api/v0/code/relationships")
	schema := contractBodySchema(t, op)
	contractAssertClosed(t, "relationships", schema)
	contractAssertAnyOfBranchMinLength(t, "relationships", schema, "entity_id", "name")
	entityDesc, _ := contractProp(t, schema, "entity_id")["description"].(string)
	opDesc, _ := op["description"].(string)
	if !strings.Contains(entityDesc+opDesc, "takes precedence") {
		t.Errorf("relationships must document entity_id precedence over name")
	}
	contractRunCases(t, mux, []contractCase{
		{"relationships empty object", http.MethodPost, "/api/v0/code/relationships", `{}`, http.StatusBadRequest},
		{"relationships empty entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":""}`, http.StatusBadRequest},
		{"relationships whitespace entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"   "}`, http.StatusBadRequest},
		{"relationships empty name", http.MethodPost, "/api/v0/code/relationships", `{"name":""}`, http.StatusBadRequest},
		{"relationships unknown field", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"e1","bogus":1}`, http.StatusBadRequest},
		{"relationships name alone", http.MethodPost, "/api/v0/code/relationships", `{"name":"Foo"}`, http.StatusNotFound},
		{"relationships entity_id", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"e1"}`, http.StatusNotFound},
		{"relationships both entity_id and name accepted", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"e1","name":"Foo"}`, http.StatusNotFound},
		{"relationships empty entity_id beside valid name", http.MethodPost, "/api/v0/code/relationships", `{"entity_id":"","name":"Foo"}`, http.StatusNotFound},
	})
}

// 7. POST /content/php-config/search
func contractCheckPHPConfig(t *testing.T, doc map[string]any, mux http.Handler) {
	t.Helper()
	op := contractOp(t, doc, "post", "/api/v0/content/php-config/search")
	schema := contractBodySchema(t, op)
	contractAssertClosed(t, "php-config", schema)
	combos := contractCombos(schema, "oneOf")
	if !contractHasCombo(combos, []string{"directive"}) || !contractHasCombo(combos, []string{"mode"}) {
		t.Errorf("php-config oneOf = %v, want directive|mode", combos)
	}
	directive := contractProp(t, schema, "directive")
	if contractNum(t, directive, "minLength") != 1 || contractNum(t, directive, "maxLength") != 128 {
		t.Errorf("php-config directive = %v, want minLength 1 maxLength 128", directive)
	}
	if modes := contractStringList(contractProp(t, schema, "mode")["enum"]); !contractSameStrings(modes, []string{"mod_php", "php-fpm"}) {
		t.Errorf("php-config mode enum = %v", modes)
	}
	// OpenAPI keeps minimum: 1 to satisfy openapi/conformance/facets_test.go,
	// while the handler keeps explicit limit: 0 defaulting to 50 for the live
	// differential corpus (cmd/eshu-api/content_corpus_php_config_test.go:70)
	// and rejects -1 and 201 with 400.
	limitProp := contractProp(t, schema, "limit")
	if contractNum(t, limitProp, "minimum") != 1 {
		t.Errorf("php-config limit = %v, want minimum 1", limitProp)
	}
	if desc, _ := limitProp["description"].(string); !strings.Contains(desc, "defaults to 50") {
		t.Errorf("php-config limit description = %q, want legacy limit:0 default note", desc)
	}
	contractRunCases(t, mux, []contractCase{
		{"php-config empty object", http.MethodPost, "/api/v0/content/php-config/search", `{}`, http.StatusBadRequest},
		{"php-config empty directive", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":""}`, http.StatusBadRequest},
		{"php-config both selectors", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit","mode":"php-fpm"}`, http.StatusBadRequest},
		{"php-config empty directive with mode", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"","mode":"php-fpm"}`, http.StatusBadRequest},
		{"php-config directive with empty mode", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit","mode":""}`, http.StatusBadRequest},
		{"php-config null directive with mode", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":null,"mode":"php-fpm"}`, http.StatusBadRequest},
		{"php-config directive with null mode", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit","mode":null}`, http.StatusBadRequest},
		{"php-config null directive alone", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":null}`, http.StatusBadRequest},
		{"php-config null mode alone", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":null}`, http.StatusBadRequest},
		{"php-config empty mode", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":""}`, http.StatusBadRequest},
		{"php-config invalid mode", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"invalid"}`, http.StatusBadRequest},
		{"php-config negative limit", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"php-fpm","limit":-1}`, http.StatusBadRequest},
		{"php-config over max limit", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"php-fpm","limit":201}`, http.StatusBadRequest},
		// Explicit limit: 0 is accepted by the handler and defaults to 50
		// (cmd/eshu-api/content_corpus_php_config_test.go:70), while OpenAPI
		// keeps minimum: 1 for openapi/conformance/facets_test.go.
		{"php-config zero limit defaults to 50", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"php-fpm","limit":0}`, http.StatusNotImplemented},
		{"php-config directive only", http.MethodPost, "/api/v0/content/php-config/search", `{"directive":"memory_limit"}`, http.StatusNotImplemented},
		{"php-config mode only", http.MethodPost, "/api/v0/content/php-config/search", `{"mode":"php-fpm"}`, http.StatusNotImplemented},
	})
}

// 8. POST /code/divergence/report (spec already carries maximum 10)
func contractCheckDivergence(t *testing.T, doc map[string]any, mux http.Handler) {
	t.Helper()
	op := contractOp(t, doc, "post", "/api/v0/code/divergence/report")
	schema := contractBodySchema(t, op)
	contractAssertClosed(t, "divergence/report", schema)
	if required := contractStringList(schema["required"]); !contractSameStrings(required, []string{"repo_id"}) {
		t.Errorf("divergence/report required = %v, want [repo_id]", required)
	}
	limitProp := contractProp(t, schema, "limit")
	limitMax := int(contractNum(t, limitProp, "maximum"))
	if contractNum(t, limitProp, "minimum") != 1 || limitMax != 10 {
		t.Errorf("divergence/report limit = %v, want minimum 1 maximum 10", limitProp)
	}
	topProp := contractProp(t, schema, "top_per_kind")
	if contractNum(t, topProp, "minimum") != 0 || contractNum(t, topProp, "maximum") != 10 {
		t.Errorf("divergence/report top_per_kind = %v, want minimum 0 maximum 10", topProp)
	}
	contractRunCases(t, mux, []contractCase{
		{"divergence missing repo_id", http.MethodPost, "/api/v0/code/divergence/report", `{}`, http.StatusBadRequest},
		{"divergence limit one over spec maximum", http.MethodPost, "/api/v0/code/divergence/report", fmt.Sprintf(`{"repo_id":"repo-1","limit":%d}`, limitMax+1), http.StatusBadRequest},
		{"divergence top_per_kind over maximum", http.MethodPost, "/api/v0/code/divergence/report", `{"repo_id":"repo-1","top_per_kind":11}`, http.StatusBadRequest},
		{"divergence limit at spec maximum", http.MethodPost, "/api/v0/code/divergence/report", fmt.Sprintf(`{"repo_id":"repo-1","limit":%d}`, limitMax), http.StatusServiceUnavailable},
		{"divergence valid limit", http.MethodPost, "/api/v0/code/divergence/report", `{"repo_id":"repo-1","limit":5}`, http.StatusServiceUnavailable},
	})
}

// 9. POST /answer-quality/score
func contractCheckScore(t *testing.T, doc map[string]any, mux http.Handler) {
	t.Helper()
	op := contractOp(t, doc, "post", "/api/v0/answer-quality/score")
	schema := contractBodySchema(t, op)
	contractAssertClosed(t, "answer-quality/score", schema)
	// Only version is required: the handler accepts an omitted prompts
	// and answers 200, pinned by the "score prompts omitted" case below.
	if required := contractStringList(schema["required"]); !contractSameStrings(required, []string{"version"}) {
		t.Errorf("answer-quality/score required = %v, want [version]", required)
	}
	versions := contractStringList(contractProp(t, schema, "version")["enum"])
	if !contractSameStrings(versions, []string{"answer-quality-scorecard/v1"}) {
		t.Errorf("answer-quality/score version enum = %v, want [answer-quality-scorecard/v1]", versions)
	}
	contractAssertScoreNestedClosed(t, schema)
	validVersion := "answer-quality-scorecard/v1"
	if len(versions) > 0 {
		validVersion = versions[0]
	}
	wrapValidator := func(inner string) string {
		return fmt.Sprintf(`{"version":%q,"prompts":[{"id":"p1","results":[{"surface":"api","narration":{"status":"accepted","fallback":{},"validator_input":%s}}]}]}`, validVersion, inner)
	}
	contractRunCases(t, mux, []contractCase{
		{"score valid", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[]}`, validVersion), http.StatusOK},
		{"score prompts omitted", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q}`, validVersion), http.StatusOK},
		{"score full nested valid", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"truth_class":"deterministic","supported":true,"result":{"any_key":1},"truth":{"level":"exact","freshness":{"state":"stale","cause":"reducer_backlog","next_check":{"tool":"get_index_status","params":{"scope":"s1"}}},"omissions":[{"section":"edges","detail":"handles","total":2}]},"missing_evidence":[{"kind":"file","repo_id":"r1","relative_path":"a.go","start_line":1,"end_line":2,"confidence":0.9}],"evidence_handles":[{"kind":"entity","entity_id":"e1","evidence_family":"graph","reason":"direct"}],"recommended_next_calls":[{"tool":"get_index_status","extra":"ok"}]},"response":{"truth_class":"deterministic","supported":true,"sentences":[{"text":"ok","kind":"factual","provenance":[{"kind":"citation","id":"c1"}]}]}}`), http.StatusOK},
		{"score wrong version", http.MethodPost, "/api/v0/answer-quality/score", `{"version":"v9","prompts":[]}`, http.StatusBadRequest},
		{"score unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[],"bogus":1}`, validVersion), http.StatusBadRequest},
		{"score nested prompt unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[{"id":"p1","bogus":1}]}`, validVersion), http.StatusBadRequest},
		{"score nested result unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[{"id":"p1","results":[{"surface":"api","bogus":1}]}]}`, validVersion), http.StatusBadRequest},
		{"score nested narration unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[{"id":"p1","results":[{"surface":"api","narration":{"status":"accepted","fallback":{},"bogus":1}}]}]}`, validVersion), http.StatusBadRequest},
		{"score nested fallback unknown field", http.MethodPost, "/api/v0/answer-quality/score", fmt.Sprintf(`{"version":%q,"prompts":[{"id":"p1","results":[{"surface":"api","narration":{"status":"accepted","fallback":{"bogus":1}}}]}]}`, validVersion), http.StatusBadRequest},
		{"score nested validator_input unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"bogus":1}`), http.StatusBadRequest},
		{"score nested packet unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"bogus":1}}`), http.StatusBadRequest},
		{"score nested truth unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"truth":{"bogus":1}}}`), http.StatusBadRequest},
		{"score nested truth freshness unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"truth":{"freshness":{"bogus":1}}}}`), http.StatusBadRequest},
		{"score nested truth next_check unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"truth":{"freshness":{"next_check":{"bogus":1}}}}}`), http.StatusBadRequest},
		{"score nested truth omissions unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"truth":{"omissions":[{"bogus":1}]}}}`), http.StatusBadRequest},
		{"score nested missing_evidence unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"missing_evidence":[{"bogus":1}]}}`), http.StatusBadRequest},
		{"score nested evidence_handles unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"packet":{"evidence_handles":[{"bogus":1}]}}`), http.StatusBadRequest},
		{"score nested sentences unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"response":{"sentences":[{"bogus":1}]}}`), http.StatusBadRequest},
		{"score nested provenance unknown field", http.MethodPost, "/api/v0/answer-quality/score", wrapValidator(`{"response":{"sentences":[{"provenance":[{"bogus":1}]}]}}`), http.StatusBadRequest},
	})
}

// contractAssertScoreNestedClosed pins the closed nested item schemas
// matching internal/answerquality Evidence/PromptResult/SurfaceResult/
// NarrationComparison/NarrationBaseline and the answernarration Input
// (including querycontract TruthEnvelope and evidence handles).
func contractAssertScoreNestedClosed(t *testing.T, schema map[string]any) {
	t.Helper()
	prompt := contractItems(t, contractProp(t, schema, "prompts"), "score prompts")
	contractAssertClosed(t, "score prompts[]", prompt,
		"id", "family", "prompt", "expected_truth_class", "required_surfaces",
		"required_next_calls", "acceptable_limitations", "results")
	result := contractItems(t, contractProp(t, prompt, "results"), "score results")
	contractAssertClosed(t, "score prompts[].results[]", result,
		"surface", "useful", "supported", "answer_summary", "truth_class", "freshness",
		"citation_handles", "limitations", "next_calls", "narration")
	narration := contractProp(t, result, "narration")
	contractAssertClosed(t, "score narration", narration, "status", "fallback_ref", "fallback", "validator_input")
	fallback := contractProp(t, narration, "fallback")
	contractAssertClosed(t, "score narration.fallback", fallback,
		"supported", "truth_class", "freshness", "citation_handles", "limitations", "next_calls")
	validator := contractProp(t, narration, "validator_input")
	contractAssertClosed(t, "score narration.validator_input", validator,
		"packet", "response", "citation_ids", "max_sentences", "max_sentence_bytes", "max_refs_per_sentence")
	packet := contractProp(t, validator, "packet")
	contractAssertClosed(t, "score validator_input.packet", packet,
		"truth_class", "supported", "partial", "truth", "missing_evidence", "evidence_handles")
	truth := contractProp(t, packet, "truth")
	contractAssertClosed(t, "score validator_input.packet.truth", truth,
		"level", "capability", "profile", "basis", "backend", "freshness", "reason", "truncated", "omissions")
	freshness := contractProp(t, truth, "freshness")
	contractAssertClosed(t, "score truth.freshness", freshness,
		"state", "observed_at", "detail", "cause", "next_check")
	nextCheck := contractProp(t, freshness, "next_check")
	contractAssertClosed(t, "score truth.freshness.next_check", nextCheck,
		"tool", "route", "reason", "params")
	contractAssertClosed(t, "score truth.omissions[]",
		contractItems(t, contractProp(t, truth, "omissions"), "score truth.omissions"),
		"section", "detail", "total")
	handleProps := []string{
		"kind", "repo_id", "relative_path", "entity_id",
		"evidence_family", "reason", "start_line", "end_line", "confidence",
	}
	contractAssertClosed(t, "score packet.missing_evidence[]",
		contractItems(t, contractProp(t, packet, "missing_evidence"), "score packet.missing_evidence"),
		handleProps...)
	contractAssertClosed(t, "score packet.evidence_handles[]",
		contractItems(t, contractProp(t, packet, "evidence_handles"), "score packet.evidence_handles"),
		handleProps...)
	response := contractProp(t, validator, "response")
	contractAssertClosed(t, "score validator_input.response", response,
		"truth_class", "supported", "partial", "sentences")
	sentence := contractItems(t, contractProp(t, response, "sentences"), "score response.sentences")
	contractAssertClosed(t, "score response.sentences[]", sentence, "text", "kind", "provenance")
	contractAssertClosed(t, "score response.sentences[].provenance[]",
		contractItems(t, contractProp(t, sentence, "provenance"), "score sentences.provenance"),
		"kind", "id")
}
