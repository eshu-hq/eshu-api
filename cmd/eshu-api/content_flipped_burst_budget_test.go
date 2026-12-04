// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"testing"
)

// The burst's one allowance. An unscoped search runs under a clock the
// serial forward never meets: its walk has a work budget (budget_ms,
// 2000 ms by default, and the entities route refuses an override) that
// answers a 200 partial when spent, and the files route re-reads
// snippets under its own statement timeout and omits them when it ends.
// The pool wait is outside both, but a loaded -race runner can still
// stretch a statement. Only those rows, only these two answers, and
// only if the same row also answered the forward's bytes at least once.

// contentBurstBudgetBounded reports whether tc is an unscoped search
// expecting a 200.
func contentBurstBudgetBounded(tc contentDifferentialCase) bool {
	route := contentCaseRoute(tc)
	if tc.want != http.StatusOK || (route != contentFilesSearchPrefix && route != contentEntitiesSearchPrefix) {
		return false
	}
	var req struct {
		RepoID  string   `json:"repo_id"`
		RepoIDs []string `json:"repo_ids"`
	}
	return json.Unmarshal([]byte(tc.body), &req) == nil && req.RepoID == "" && len(req.RepoIDs) == 0
}

// contentBurstCutByClock reports whether got is want cut short by one of
// those clocks: same status and headers, and either a declared budget
// partial of that page or the same page minus match_snippet and
// match_line.
func contentBurstCutByClock(got, want contentAnswer) bool {
	if got.status != http.StatusOK || want.status != http.StatusOK || got.body == want.body {
		return false
	}
	sameBody := got
	sameBody.body = want.body
	if diffContentAnswers(sameBody, want) != "" {
		return false
	}
	gotData, wantData := contentPayload(got.body), contentPayload(want.body)
	if _, partial := gotData["partial"].(map[string]any); partial {
		return contentBurstPartialOfExact(got.body, want.body)
	}
	return gotData != nil && !reflect.DeepEqual(gotData, wantData) &&
		slices.Equal(slices.Sorted(maps.Keys(gotData)), slices.Sorted(maps.Keys(wantData))) &&
		snippetsOmitted(contentJSON(gotData), contentJSON(wantData))
}

// contentBurstPartialOfExact reports whether the budget partial got can
// be a cut of want. A partial says truncated. Both search routes promise
// that its results are an ordered prefix of the exact answer, so row i of
// got must be row i of want, whole or without its snippet. The results key
// is always present; the files route encodes zero rows as null. got is
// enveloped exactly when want is, and then declares truth level partial.
func contentBurstPartialOfExact(got, want string) bool {
	var gotBody, wantBody struct {
		Data  map[string]any `json:"data"`
		Truth struct {
			Level string `json:"level"`
		} `json:"truth"`
	}
	if json.Unmarshal([]byte(got), &gotBody) != nil || json.Unmarshal([]byte(want), &wantBody) != nil {
		return false
	}
	enveloped := wantBody.Data != nil
	if (gotBody.Data != nil) != enveloped || enveloped && gotBody.Truth.Level != "partial" {
		return false
	}
	payload := contentPayload(got)
	results, present := payload["results"]
	gotRows, list := results.([]any)
	wantRows, _ := contentPayload(want)["results"].([]any)
	if payload["truncated"] != true || !present || results != nil && !list || len(gotRows) > len(wantRows) {
		return false
	}
	for i, row := range gotRows {
		exact, _ := wantRows[i].(map[string]any)
		bare := maps.Clone(exact)
		delete(bare, "match_snippet")
		delete(bare, "match_line")
		if !reflect.DeepEqual(row, any(exact)) && !reflect.DeepEqual(row, any(bare)) {
			return false
		}
	}
	return true
}

// contentPayload is the search payload of body: data when enveloped,
// else the body itself; nil when body is not a JSON object.
func contentPayload(body string) map[string]any {
	var out map[string]any
	if json.Unmarshal([]byte(body), &out) != nil {
		return nil
	}
	if data, ok := out["data"].(map[string]any); ok {
		return data
	}
	return out
}

// contentJSON re-encodes a decoded payload.
func contentJSON(v map[string]any) string {
	out, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(out)
}

// TestContentBurstBudgetBoundedRows pins which burst rows may answer a
// cut page: the unscoped 200 searches, which run under a clock, and
// nothing else.
func TestContentBurstBudgetBoundedRows(t *testing.T) {
	t.Parallel()

	files, entities := contentFilesSearchPrefix, contentEntitiesSearchPrefix
	for _, c := range []struct {
		tc   contentDifferentialCase
		want bool
	}{
		{contentDifferentialCase{files, `{"query":"q"}`, http.StatusOK}, true},
		{contentDifferentialCase{files, `{"query":"q","budget_ms":10000}`, http.StatusOK}, true},
		{contentDifferentialCase{entities, `{"pattern":"q"}`, http.StatusOK}, true},
		{contentDifferentialCase{files, `{"repo_id":"r","query":"q"}`, http.StatusOK}, false},
		{contentDifferentialCase{entities, `{"repo_ids":["r"],"query":"q"}`, http.StatusOK}, false},
		{contentDifferentialCase{files, `{"query":"q","budget_ms":99}`, http.StatusBadRequest}, false},
		{contentDifferentialCase{"/api/v0/content/files/read", `{"relative_path":"p"}`, http.StatusOK}, false},
	} {
		if got := contentBurstBudgetBounded(c.tc); got != c.want {
			t.Errorf("%s %s (want %d): budget bounded = %v, want %v", c.tc.path, c.tc.body, c.tc.want, got, c.want)
		}
	}
	for _, corpus := range []contentOpCorpus{contentFilesSearchCorpus, contentEntitiesSearchCorpus} {
		n := 0
		for _, tc := range corpus.cases {
			if contentBurstBudgetBounded(tc) {
				n++
			}
		}
		if n == 0 {
			t.Errorf("%s has no budget-bounded row: the burst rule matches nothing there", corpus.route)
		}
	}
}

// TestContentBurstCutByClock pins the only deviations the burst accepts
// from a budget-bounded row: a declared, truncated budget partial whose
// rows are a prefix of the exact page, or a page that differs by dropped
// snippets alone, plain or enveloped.
func TestContentBurstCutByClock(t *testing.T) {
	t.Parallel()

	answer := func(status int, body string) contentAnswer {
		return contentAnswer{status: status, headers: http.Header{"Content-Type": {contentJSONType}}, body: body}
	}
	const page = `{"results":[{"relative_path":"a","match_snippet":"s","match_line":1}],"truncated":false}`
	envelope := func(data, level string) contentAnswer {
		return answer(http.StatusOK, `{"data":`+data+`,"error":null,"truth":{"level":"`+level+`"}}`)
	}
	partial := func(rows string) contentAnswer {
		return answer(http.StatusOK, `{"results":[`+rows+`],"truncated":true,"partial":{"budget_ms":2000}}`)
	}
	const (
		rowA = `{"relative_path":"a","match_snippet":"s","match_line":1}`
		rowB = `{"relative_path":"b","match_snippet":"t","match_line":2}`
	)
	full := answer(http.StatusOK, page)
	enveloped := envelope(page, "exact")
	two := answer(http.StatusOK, `{"results":[`+rowA+`,`+rowB+`],"truncated":false}`)
	for _, c := range []struct {
		name      string
		got, want contentAnswer
		cut       bool
	}{
		{"same page", full, full, false},
		{"partial", answer(http.StatusOK, `{"results":[],"truncated":true,"partial":{"budget_ms":2000}}`), full, true},
		{"enveloped partial", answer(http.StatusOK, `{"data":{"results":[],"truncated":true,"partial":{"budget_ms":2000}},"error":null,"truth":{"level":"partial"}}`), enveloped, true},
		{"snippets omitted", answer(http.StatusOK, `{"results":[{"relative_path":"a"}],"truncated":false}`), full, true},
		{"enveloped snippets omitted", answer(http.StatusOK, `{"data":{"results":[{"relative_path":"a"}],"truncated":false},"error":null,"truth":{"level":"exact"}}`), enveloped, true},
		{"missing row", answer(http.StatusOK, `{"results":[],"truncated":false}`), full, false},
		{"other row", answer(http.StatusOK, `{"results":[{"relative_path":"b"}],"truncated":false}`), full, false},
		{"error status", answer(http.StatusInternalServerError, `{"partial":{}}`), full, false},
		{"headers differ", contentAnswer{status: http.StatusOK, headers: http.Header{}, body: `{"partial":{}}`}, full, false},
		{"partial prefix", partial(rowA), two, true},
		{"partial prefix without snippets", partial(`{"relative_path":"a"}`), two, true},
		{"partial foreign row", partial(`{"relative_path":"z"}`), two, false},
		{"partial changed row", partial(`{"relative_path":"a","match_snippet":"x","match_line":1}`), two, false},
		{"partial skips a row", partial(rowB), two, false},
		{"partial reordered", partial(rowB + "," + rowA), two, false},
		{"partial extra row", partial(rowA + "," + rowB + "," + rowB), two, false},
		{"partial without results", answer(http.StatusOK, `{"truncated":true,"partial":{"budget_ms":2000}}`), two, false},
		{"empty partial, null results", answer(http.StatusOK, `{"results":null,"truncated":true,"partial":{}}`), two, true},
		{"partial results not a list", answer(http.StatusOK, `{"results":{},"truncated":true,"partial":{}}`), two, false},
		{"partial not truncated", answer(http.StatusOK, `{"results":[`+rowA+`],"truncated":false,"partial":{}}`), two, false},
		{"partial without truncated", answer(http.StatusOK, `{"results":[],"partial":{}}`), two, false},
		{"enveloped partial not truncated", envelope(`{"results":[],"truncated":false,"partial":{}}`, "partial"), enveloped, false},
		{"enveloped partial foreign row", envelope(`{"results":[{"relative_path":"z"}],"truncated":true,"partial":{}}`, "partial"), enveloped, false},
		{"enveloped partial at level exact", envelope(`{"results":[],"truncated":true,"partial":{}}`, "exact"), enveloped, false},
		{"enveloped answer, plain forward", envelope(`{"results":[],"truncated":true,"partial":{}}`, "partial"), full, false},
	} {
		if got := contentBurstCutByClock(c.got, c.want); got != c.cut {
			t.Errorf("%s: cut by clock = %v, want %v", c.name, got, c.cut)
		}
	}
}
