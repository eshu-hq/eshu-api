// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// Envelope-negotiation proofs for the content live suite. The pinned
// handlers choose the response shape per request from the Accept
// header: a 200 (querycontract.WriteSuccess), an ambiguous-selector
// 409 (selector.WriteAmbiguousError) and a rank_cursor refusal
// (rank.WriteError: 400 rank_cursor_unsupported or rank_cursor_invalid)
// answer the envelope, while every other 400, the 404s and the 500s,
// the point reads' and entity-page searches' included, go through
// querycontract.WriteError (the 500 by way of
// tracing.WriteServerFailure), which never negotiates. Both shapes carry
// the same Content-Type, so the body shape is what tells them apart.

// contentJSONType is the Content-Type of every JSON content answer,
// enveloped or not.
const contentJSONType = "application/json; charset=utf-8"

// contentEnvelopeStatuses are the statuses each flipped route must
// exercise with the envelope Accept. The entities read takes no
// repository selector, so it has no 409. A route not listed here owes
// at least a 200.
var contentEnvelopeStatuses = map[string][]int{
	"/api/v0/content/files/read": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
	"/api/v0/content/files/lines": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
	"/api/v0/content/entities/read": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusInternalServerError,
	},
	"/api/v0/content/files/search": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
	"/api/v0/content/entities/search": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
	"/api/v0/content/dockerfile-installs/search": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
	"/api/v0/content/php-config/search": {
		http.StatusOK, http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusInternalServerError,
	},
}

// contentRankRefusal reports whether tc is refused for its rank_cursor:
// the one 400 that negotiates the envelope.
func contentRankRefusal(tc contentDifferentialCase) bool {
	return tc.want == http.StatusBadRequest && strings.Contains(tc.body, `"rank_cursor":`)
}

// contentEnvelopePost is contentLivePost asking for the envelope.
func contentEnvelopePost(path, body string) *http.Request {
	req := contentLivePost(path, body)
	req.Header.Set("Accept", api.EnvelopeMIME)
	return req
}

// contentEnvelopeRows is the first canonical-path row of c for each
// status, and fails t when a status the route owes has no row.
func contentEnvelopeRows(t *testing.T, c contentOpCorpus) []contentDifferentialCase {
	t.Helper()
	byStatus := map[int]contentDifferentialCase{}
	for _, tc := range c.cases {
		if _, seen := byStatus[tc.want]; !seen && tc.path == c.route {
			byStatus[tc.want] = tc
		}
	}
	required, listed := contentEnvelopeStatuses[c.route]
	if !listed {
		required = []int{http.StatusOK}
	}
	for _, status := range required {
		if _, ok := byStatus[status]; !ok {
			t.Errorf("%s has no %d row for the envelope proof", c.route, status)
		}
	}
	rows := make([]contentDifferentialCase, 0, len(byStatus))
	for _, status := range slices.Sorted(maps.Keys(byStatus)) {
		rows = append(rows, byStatus[status])
	}
	return rows
}

// assertContentEnvelopeShape checks the answer to an envelope request
// against the plain answer to the same row. A 200, a 409 and a
// rank_cursor refusal must be the envelope (exactly data, error and
// truth); every other answer must be the plain one, byte for byte.
func assertContentEnvelopeShape(t *testing.T, tc contentDifferentialCase, enveloped, plain contentAnswer) {
	t.Helper()
	label := "POST " + tc.path + " " + tc.body
	if enveloped.status != tc.want || plain.status != tc.want {
		t.Errorf("%s: enveloped %d, plain %d, want %d", label, enveloped.status, plain.status, tc.want)
		return
	}
	refused := contentRankRefusal(tc)
	if tc.want != http.StatusOK && tc.want != http.StatusConflict && !refused {
		if d := diffContentAnswers(enveloped, plain); d != "" {
			t.Errorf("%s: a %d never negotiates the envelope, yet it differs from the plain answer: %s", label, tc.want, d)
		}
		return
	}
	if got := enveloped.headers.Get("Content-Type"); got != contentJSONType {
		t.Errorf("%s: enveloped Content-Type = %q, want %q", label, got, contentJSONType)
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(enveloped.body), &body); err != nil {
		t.Errorf("%s: enveloped body is not a JSON object: %v: %s", label, err, enveloped.body)
		return
	}
	if keys := slices.Sorted(maps.Keys(body)); !slices.Equal(keys, []string{"data", "error", "truth"}) {
		t.Errorf("%s: enveloped body keys = %v, want data, error, truth: %s", label, keys, enveloped.body)
		return
	}
	if refused {
		errBody, _ := body["error"].(map[string]any)
		code, _ := errBody["code"].(string)
		if body["data"] != nil || body["truth"] != nil ||
			(code != "rank_cursor_unsupported" && code != "rank_cursor_invalid") {
			t.Errorf("%s: enveloped 400 = %s, want a null data and truth and the rank_cursor refusal", label, enveloped.body)
		}
		return
	}
	if tc.want == http.StatusConflict {
		errBody, _ := body["error"].(map[string]any)
		if body["data"] != nil || errBody["code"] != "ambiguous" || errBody["capability"] != "code_search.content_search" {
			t.Errorf("%s: enveloped 409 = %s, want a null data and the ambiguous error", label, enveloped.body)
		}
		return
	}
	var data any
	if err := json.Unmarshal([]byte(plain.body), &data); err != nil {
		t.Errorf("%s: plain body is not JSON: %v: %s", label, err, plain.body)
		return
	}
	truth, _ := body["truth"].(map[string]any)
	if body["error"] != nil || truth["profile"] != "production" || !reflect.DeepEqual(body["data"], data) {
		t.Errorf("%s: enveloped 200 = %s, want a null error, the production truth, and the plain payload as data", label, enveloped.body)
	}
}

// envelopedDifferential is libraryDifferential with the envelope
// Accept on both sides; it returns the reference answer.
func (h *contentLive) envelopedDifferential(t *testing.T, tc contentDifferentialCase) contentAnswer {
	t.Helper()
	want := contentAnswerOf(serveContentLive(h.reference, contentEnvelopePost(tc.path, tc.body)))
	got := contentAnswerOf(serveContentLive(h.library, contentEnvelopePost(tc.path, tc.body)))
	if d := diffContentAnswers(got, want); d != "" {
		t.Errorf("POST %s %s with the envelope Accept: dest library differs from the reference: %s", tc.path, tc.body, d)
	}
	return want
}

// assertContentFlippedRow sends tc, built by post, to a server with no
// content wiring, to the flag-off server, and to the flag-on server,
// asserts fail-closed 503 unconfigured when bare or OFF (zero core and
// library hits), matches the reference mux byte for byte on flag-ON,
// and returns the flag-on answer.
func assertContentFlippedRow(t *testing.T, bare, off, on *contentDest, reference http.Handler, tc contentDifferentialCase, post func(path, body string) *http.Request) contentAnswer {
	t.Helper()
	accept := post(tc.path, tc.body).Header.Get("Accept")
	reqWant := post(tc.path, tc.body)
	reqWant.Header.Set("X-Correlation-ID", contentDestCorrelationID)
	want := contentAnswerOf(serveContentLive(coreAPIChain(reference, api.DefaultV0Sunset), reqWant))
	if want.status != tc.want {
		t.Errorf("reference POST %s %s (Accept %q) = %d, want %d", tc.path, tc.body, accept, want.status, tc.want)
	}
	gotBare, bareCore, bareLibrary := bare.serve(post(tc.path, tc.body))
	if gotBare.status != http.StatusServiceUnavailable || !strings.Contains(gotBare.body, "unconfigured") || bareCore != 0 || bareLibrary != 0 {
		t.Errorf("bare POST %s %s = %d %q (core %d library %d), want 503 unconfigured / 0 / 0", tc.path, tc.body, gotBare.status, gotBare.body, bareCore, bareLibrary)
	}
	gotOff, offCore, offLibrary := off.serve(post(tc.path, tc.body))
	if gotOff.status != http.StatusServiceUnavailable || !strings.Contains(gotOff.body, "unconfigured") || offCore != 0 || offLibrary != 0 {
		t.Errorf("OFF POST %s %s (Accept %q) = %d %q (core %d library %d), want 503 unconfigured / 0 / 0", tc.path, tc.body, accept, gotOff.status, gotOff.body, offCore, offLibrary)
	}
	gotOn, onCore, onLibrary := on.serve(post(tc.path, tc.body))
	if onCore != 0 || onLibrary != 1 {
		t.Errorf("ON POST %s %s (Accept %q): core %d library %d, want the library only", tc.path, tc.body, accept, onCore, onLibrary)
	}
	if d := diffContentAnswers(gotOn, want); d != "" {
		t.Errorf("ON POST %s %s (Accept %q) = %d, differs from reference: %s", tc.path, tc.body, accept, gotOn.status, d)
	}
	assertContentV0Deprecation(t, "ON", tc.path, gotOn)
	return gotOn
}
