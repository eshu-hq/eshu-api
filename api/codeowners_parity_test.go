// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

type codeownersParityInput struct {
	name   string
	target string
	accept string
}

func codeownersQuery(q string) string { return codeownersTarget + "?" + q }

func compareCodeownersResponses(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Fatalf("%s: status = %d, want %d\ngot:  %s\nwant: %s", label, got.Code, want.Code, got.Body.String(), want.Body.String())
	}
	if got.Body.String() != want.Body.String() {
		t.Fatalf("%s: body differs\ngot:  %s\nwant: %s", label, got.Body.String(), want.Body.String())
	}
	for _, hdr := range []string{"Content-Type", "Retry-After"} {
		if got.Header().Get(hdr) != want.Header().Get(hdr) {
			t.Errorf("%s: header %s = %q, want %q", label, hdr, got.Header().Get(hdr), want.Header().Get(hdr))
		}
	}
}

// runCodeownersDualDifferential proves each input against TWO baselines
// over the exact same pinned library mux:
//  1. flag ON through full Server.Handler vs standalone coreserve mux
//  2. flag ON through full Server.Handler vs flag OFF forwarding to the
//     same pinned coreserve mux as core origin
func runCodeownersDualDifferential(t *testing.T, inputs []codeownersParityInput, library http.Handler) {
	t.Helper()
	upstream := newLingerServer(t, library)
	t.Cleanup(upstream.Close)

	onHandler := NewServer(skeletonTestKey).
		WithCodeownersCompute(true).
		WithCodeownersLibrary(library).
		WithCodeownersGraphReady(true).
		WithCodeownersDBReady(true).
		Handler(DefaultV0Sunset)
	offHandler := NewServer(skeletonTestKey).
		Handler(DefaultV0Sunset)

	for _, in := range inputs {
		t.Run(in.name, func(t *testing.T) {
			gotOn := serveCodeownersReq(onHandler, in.target, in.accept)
			gotOff := serveCodeownersReq(offHandler, in.target, in.accept)
			if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
				t.Errorf("OFF (%s) = %d %q, want local 503 unconfigured", in.name, gotOff.Code, gotOff.Body.String())
			}

			// Standalone coreserve mux mounts /api/v0/...; v1 aliases rewrite
			// to v0 in dest's Handler middleware, so normalize v1 -> v0 for the
			// direct library leg.
			directTarget := strings.Replace(in.target, "/api/v1/", "/api/v0/", 1)
			gotDirect := serveCodeownersReq(library, directTarget, in.accept)
			compareCodeownersResponses(t, "ON vs direct library ("+in.name+")", gotOn, gotDirect)
		})
	}
}

// TestCodeownersOwnershipParity pins byte-identical differential parity
// across initial page, 3-part keyset cursor pagination, service_catalog
// exact/derived precedence, CODEOWNERS last-match fallback, empty repo,
// 400 validation errors, trailing-slash twin, /api/v1 alias, and both
// Accept headers.
func TestCodeownersOwnershipParity(t *testing.T) {
	t.Parallel()
	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	library := codeownersLibraryOver(t, codeownersPGDB(t, pg), graph)

	inputs := []codeownersParityInput{
		{"manifest precedence plain", codeownersQuery("repository_id=repo-a"), ""},
		{"manifest precedence envelope", codeownersQuery("repository_id=repo-a"), EnvelopeMIME},
		{"derived manifest precedence", codeownersQuery("repository_id=repo-derived"), ""},
		{"codeowners fallback plain", codeownersQuery("repository_id=repo-b"), ""},
		{"codeowners fallback envelope", codeownersQuery("repository_id=repo-b"), EnvelopeMIME},
		{"empty repo plain", codeownersQuery("repository_id=repo-empty"), ""},
		{"empty repo envelope", codeownersQuery("repository_id=repo-empty"), EnvelopeMIME},
		{"page 1 limit=1", codeownersQuery("repository_id=repo-a&limit=1"), ""},
		{"page 1 limit=1 envelope", codeownersQuery("repository_id=repo-a&limit=1"), EnvelopeMIME},
		{"page 2 tie-breaker cursor", codeownersQuery("repository_id=repo-a&limit=1&after_order_index=0&after_pattern=*&after_ref=@org/default-a"), ""},
		{"page 3 pattern cursor", codeownersQuery("repository_id=repo-a&limit=1&after_order_index=0&after_pattern=*&after_ref=@org/default-b"), ""},
		{"page 4 order_index cursor", codeownersQuery("repository_id=repo-a&limit=1&after_order_index=0&after_pattern=/api/&after_ref=@org/api"), ""},
		{"cursor past end", codeownersQuery("repository_id=repo-a&limit=5&after_order_index=99&after_pattern=z&after_ref=@org/z"), ""},
		{"max limit 200", codeownersQuery("repository_id=repo-a&limit=200"), ""},
		{"v1 alias plain", "/api/v1/codeowners/ownership?repository_id=repo-a", ""},
		{"v1 alias envelope", "/api/v1/codeowners/ownership?repository_id=repo-b", EnvelopeMIME},
		{"trailing slash 404", codeownersTarget + "/?repository_id=repo-a", ""},
		{"trailing slash envelope 404", codeownersTarget + "/?repository_id=repo-a", EnvelopeMIME},
		{"v1 trailing slash 404", "/api/v1/codeowners/ownership/?repository_id=repo-a", ""},
		// bulk mode (omitted or blank repository_id, #12460)
		{"missing repository_id", codeownersTarget, ""},
		{"missing repository_id envelope", codeownersTarget, EnvelopeMIME},
		{"blank repository_id", codeownersQuery("repository_id=%20"), ""},
		// 400 validation errors
		{"limit zero", codeownersQuery("repository_id=repo-a&limit=0"), ""},
		{"limit negative", codeownersQuery("repository_id=repo-a&limit=-3"), ""},
		{"limit over 200", codeownersQuery("repository_id=repo-a&limit=201"), ""},
		{"limit non-integer", codeownersQuery("repository_id=repo-a&limit=abc"), ""},
		{"partial cursor order only", codeownersQuery("repository_id=repo-a&after_order_index=0"), ""},
		{"partial cursor missing ref", codeownersQuery("repository_id=repo-a&after_order_index=0&after_pattern=*"), ""},
		{"partial cursor missing order", codeownersQuery("repository_id=repo-a&after_pattern=*&after_ref=@org/a"), ""},
		{"negative after_order_index", codeownersQuery("repository_id=repo-a&after_order_index=-1&after_pattern=*&after_ref=@org/a"), ""},
		{"non-integer after_order_index", codeownersQuery("repository_id=repo-a&after_order_index=bad&after_pattern=*&after_ref=@org/a"), ""},
	}
	runCodeownersDualDifferential(t, inputs, library)

	// Assert semantic content of key answers so parity cannot pass on broken empties.
	recA := serveCodeownersReq(library, codeownersQuery("repository_id=repo-a"), "")
	if recA.Code != http.StatusOK || !strings.Contains(recA.Body.String(), `"owner_ref":"team-catalog-a"`) ||
		!strings.Contains(recA.Body.String(), `"source":"service_catalog"`) || !strings.Contains(recA.Body.String(), `"count":4`) {
		t.Fatalf("repo-a = %d %s, want exact service_catalog owner and 4 rows", recA.Code, recA.Body.String())
	}
	recDerived := serveCodeownersReq(library, codeownersQuery("repository_id=repo-derived"), "")
	if recDerived.Code != http.StatusOK || !strings.Contains(recDerived.Body.String(), `"owner_ref":"team-derived"`) ||
		!strings.Contains(recDerived.Body.String(), `"source":"service_catalog"`) {
		t.Fatalf("repo-derived = %d %s, want derived service_catalog owner", recDerived.Code, recDerived.Body.String())
	}
	recB := serveCodeownersReq(library, codeownersQuery("repository_id=repo-b"), "")
	if recB.Code != http.StatusOK || !strings.Contains(recB.Body.String(), `"effective_owner":{"owner_ref":"@org/base","source":"codeowners"}`) ||
		!strings.Contains(recB.Body.String(), `"count":3`) {
		t.Fatalf("repo-b = %d %s, want catch-all codeowners fallback @org/base and 3 rows", recB.Code, recB.Body.String())
	}
	recEmpty := serveCodeownersReq(library, codeownersQuery("repository_id=repo-empty"), "")
	if recEmpty.Code != http.StatusOK || !strings.Contains(recEmpty.Body.String(), `"ownership":[]`) ||
		!strings.Contains(recEmpty.Body.String(), `"effective_owner":{}`) {
		t.Fatalf("repo-empty = %d %s, want empty ownership and zero effective_owner", recEmpty.Code, recEmpty.Body.String())
	}
	recSlash := serveCodeownersReq(library, codeownersTarget+"/?repository_id=repo-a", "")
	if recSlash.Code != http.StatusNotFound || !strings.Contains(recSlash.Body.String(), "404 page not found") {
		t.Fatalf("trailing slash = %d %q, want plain 404 page not found", recSlash.Code, recSlash.Body.String())
	}
}

// TestCodeownersOwnershipKeysetWalkFollowsNextCursor walks all 4 rows
// of repo-a one row at a time via next_cursor, verifying deterministic
// ordering and that each cursor page executes the 3-query path.
func TestCodeownersOwnershipKeysetWalkFollowsNextCursor(t *testing.T) {
	t.Parallel()
	graph := newCodeownersFakeGraph()
	pg := newCodeownersFakePG()
	library := codeownersLibraryOver(t, codeownersPGDB(t, pg), graph)
	h := newCodeownersHarness(t, library, true, true)

	type pageBody struct {
		Ownership []struct {
			Pattern    string `json:"pattern"`
			OrderIndex int    `json:"order_index"`
			OwnerRef   string `json:"owner_ref"`
		} `json:"ownership"`
		Truncated  bool `json:"truncated"`
		NextCursor *struct {
			AfterOrderIndex int    `json:"after_order_index"`
			AfterPattern    string `json:"after_pattern"`
			AfterRef        string `json:"after_ref"`
		} `json:"next_cursor"`
	}

	var seen []string
	target := codeownersQuery("repository_id=repo-a&limit=1")
	for step := 0; step < 5; step++ {
		beforeStmts := len(graph.statements())
		rec := serveCodeownersReq(h.handler, target, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("step %d (%s) = %d %s", step, target, rec.Code, rec.Body.String())
		}
		var body pageBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("step %d decode: %v", step, err)
		}
		if len(body.Ownership) != 1 {
			t.Fatalf("step %d rows = %d, want 1", step, len(body.Ownership))
		}
		row := body.Ownership[0]
		seen = append(seen, fmt.Sprintf("%d:%s:%s", row.OrderIndex, row.Pattern, row.OwnerRef))
		delta := len(graph.statements()) - beforeStmts
		if step == 0 && delta != 1 {
			t.Errorf("initial page graph statements = %d, want 1", delta)
		}
		if step > 0 && delta != 3 {
			t.Errorf("cursor step %d graph statements = %d, want 3 (3-query keyset path)", step, delta)
		}
		if !body.Truncated {
			break
		}
		if body.NextCursor == nil {
			t.Fatalf("step %d truncated=true without next_cursor", step)
		}
		target = fmt.Sprintf("%s?repository_id=repo-a&limit=1&after_order_index=%d&after_pattern=%s&after_ref=%s",
			codeownersTarget, body.NextCursor.AfterOrderIndex, url.QueryEscape(body.NextCursor.AfterPattern), url.QueryEscape(body.NextCursor.AfterRef))
	}
	want := []string{"0:*:@org/default-a", "0:*:@org/default-b", "0:/api/:@org/api", "2:/docs/:@org/docs"}
	if strings.Join(seen, ",") != strings.Join(want, ",") {
		t.Fatalf("walked order = %v, want %v", seen, want)
	}
}

// TestCodeownersOwnershipParityStoreErrors pins error shapes and parity
// across PG failures (fixed 500), unclassified graph failures (fixed
// 500), and graph deadline expiry (504).
func TestCodeownersOwnershipParityStoreErrors(t *testing.T) {
	t.Parallel()
	const marker = "codeowners-secret-backend-detail"
	for _, tc := range []struct {
		name       string
		inject     func(*codeownersFakePG, *codeownersFakeGraph)
		wantStatus int
		wantSubstr string
	}{
		{
			name: "pg correlation error",
			inject: func(pg *codeownersFakePG, _ *codeownersFakeGraph) {
				pg.err = errors.New(marker)
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "resolve effective repository owner failed",
		},
		{
			name: "graph ownership read error",
			inject: func(_ *codeownersFakePG, g *codeownersFakeGraph) {
				g.fail = map[string]error{"DECLARES_CODEOWNER": errors.New(marker)}
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "codeowners ownership graph read failed",
		},
		{
			name: "graph fallback last-match error",
			inject: func(_ *codeownersFakePG, g *codeownersFakeGraph) {
				g.fail = map[string]error{"ORDER BY is_catch_all DESC": errors.New(marker)}
			},
			wantStatus: http.StatusInternalServerError,
			wantSubstr: "resolve effective repository owner failed",
		},
		{
			name: "graph deadline exceeded",
			inject: func(_ *codeownersFakePG, g *codeownersFakeGraph) {
				g.fail = map[string]error{"DECLARES_CODEOWNER": context.DeadlineExceeded}
			},
			wantStatus: http.StatusGatewayTimeout,
			wantSubstr: "graph",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pg := newCodeownersFakePG()
			graph := newCodeownersFakeGraph()
			tc.inject(pg, graph)
			library := codeownersLibraryOver(t, codeownersPGDB(t, pg), graph)
			inputs := []codeownersParityInput{
				{"plain", codeownersQuery("repository_id=repo-b"), ""},
				{"envelope", codeownersQuery("repository_id=repo-b"), EnvelopeMIME},
			}
			runCodeownersDualDifferential(t, inputs, library)
			rec := serveCodeownersReq(library, codeownersQuery("repository_id=repo-b"), "")
			if rec.Code != tc.wantStatus {
				t.Errorf("status = %d %q, want %d", rec.Code, rec.Body.String(), tc.wantStatus)
			}
			if !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.wantSubstr)) {
				t.Errorf("body = %q, want substring %q", rec.Body.String(), tc.wantSubstr)
			}
			if strings.Contains(rec.Body.String(), marker) {
				t.Errorf("body leaked backend error detail: %q", rec.Body.String())
			}
		})
	}
}

// TestCodeownersOwnershipBudgetExpiry pins the 30 s budget expiry 503
// with Retry-After: 1 and outcomeLocalRetryable telemetry, and pins
// CodeownersRequestBudget == dispatchTimeout.
func TestCodeownersOwnershipBudgetExpiry(t *testing.T) {
	t.Parallel()
	if CodeownersRequestBudget != dispatchTimeout {
		t.Fatalf("CodeownersRequestBudget = %v, want dispatchTimeout %v", CodeownersRequestBudget, dispatchTimeout)
	}
	h := newCodeownersHarness(t, silentRepositoriesLibrary{}, true, true)
	h.srv.WithCodeownersRequestBudget(20 * time.Millisecond)

	rec := serveCodeownersReq(h.handler, codeownersQuery("repository_id=repo-a"), "")
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %q, want 503", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Retry-After") != codeownersBudgetRetryAfter {
		t.Errorf("Retry-After = %q, want %q", rec.Header().Get("Retry-After"), codeownersBudgetRetryAfter)
	}
	if !strings.Contains(rec.Body.String(), "did not answer within the request budget") {
		t.Errorf("body = %q, want fixed budget expiry message", rec.Body.String())
	}
	if got := h.tel.snapshot().dispatches["codeowners"][viaNative][outcomeLocalRetryable]; got != 1 {
		t.Errorf("local_retryable_503 = %d, want 1", got)
	}
	if h.core.hits != 0 {
		t.Errorf("core hits = %d, want 0", h.core.hits)
	}
}
