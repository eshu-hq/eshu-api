// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Graph entities differential parity and error shapes
// (eshu-hq/eshu-api#229; census docs/decisions/graph-entities-census.md).
// Drives GET /api/v0/graph/entities through the real pinned coreserve
// library mux (DB: nil, Graph: production graphread.QueryRunner derived
// by ForGraphEntitiesLane) over graphEntitiesFake, proving
// byte-identical parity against both standalone coreserve and flag-OFF
// core forward across counts-only, all 8 curated kinds, substring
// search, silent limit/offset clamping, invalid kind 400, trailing
// slash 404, /api/v1 alias, plain + envelope Accept, Neo4j error
// classes (503/504/500/499), and request budget expiry.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

type graphEntitiesParityCase struct {
	name   string
	target string
}

func graphEntitiesParityCases() []graphEntitiesParityCase {
	cases := []graphEntitiesParityCase{
		{"counts only", graphEntitiesPath},
		{"search api", graphEntitiesPath + "?kind=services&q=API"},
		{"search no match", graphEntitiesPath + "?kind=repositories&q=nomatch"},
		{"limit 1 truncates", graphEntitiesPath + "?kind=services&limit=1&offset=0"},
		{"offset 1 page", graphEntitiesPath + "?kind=services&limit=2&offset=1"},
		{"limit 0 fallback", graphEntitiesPath + "?kind=services&limit=0"},
		{"limit negative fallback", graphEntitiesPath + "?kind=services&limit=-5"},
		{"limit 999 clamp", graphEntitiesPath + "?kind=services&limit=999"},
		{"limit non-int fallback", graphEntitiesPath + "?kind=services&limit=abc"},
		{"offset negative clamp", graphEntitiesPath + "?kind=services&offset=-5"},
		{"offset non-int clamp", graphEntitiesPath + "?kind=services&offset=abc"},
		{"invalid kind 400", graphEntitiesPath + "?kind=bogus"},
		{"trailing slash 404", graphEntitiesPath + "/"},
		{"v1 counts", "/api/v1/graph/entities"},
		{"v1 kind services", "/api/v1/graph/entities?kind=services&limit=1"},
	}
	for _, kind := range []string{
		"services", "repositories", "libraries", "container_images",
		"environments", "cloud_resources", "identity_iam", "networking",
	} {
		cases = append(cases, graphEntitiesParityCase{
			name:   "kind " + kind,
			target: graphEntitiesPath + "?kind=" + kind + "&limit=10&offset=0",
		})
	}
	return cases
}

// TestGraphEntitiesParityShaped proves byte-identical parity between
// flag-ON local compute, standalone coreserve, and flag-OFF core
// forward across the full census differential request set (plain JSON
// and envelope Accept).
func TestGraphEntitiesParityShaped(t *testing.T) {
	t.Parallel()

	fake := &graphEntitiesFake{}
	library := graphEntitiesSeededMux(t, fake)
	srv, handler, core, onCounter := graphEntitiesServer(t, library, true)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	var coreOriginHits atomic.Int64
	coreOrigin := newLingerServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreOriginHits.Add(1)
		library.ServeHTTP(w, r)
	}))
	t.Cleanup(coreOrigin.Close)
	fwd := NewServer(coreOrigin.URL, skeletonTestKey).
		WithGraphEntitiesLibrary(library).
		WithGraphEntitiesGraphReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, tc := range graphEntitiesParityCases() {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := tc.name + "/accept=" + accept
			want := serveGraphEntities(standalone, tc.target, accept, nil)
			got := serveGraphEntities(handler, tc.target, accept, nil)
			assertRepositoriesParity(t, name+"/standalone", got, want)

			fwd.WithGraphEntitiesCompute(false)
			before := coreOriginHits.Load()
			off := serveGraphEntities(fwdHandler, tc.target, accept, nil)
			if hits := coreOriginHits.Load(); hits != before+1 {
				t.Errorf("%s: OFF core hits %d -> %d, want +1", name, before, hits)
			}
			fwd.WithGraphEntitiesCompute(true)
			on := serveGraphEntities(fwdHandler, tc.target, accept, nil)
			if hits := coreOriginHits.Load(); hits != before+1 {
				t.Errorf("%s: ON core hits = %d, want unchanged %d", name, hits, before+1)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	if core.hits != 0 {
		t.Errorf("stub core hits = %d, want 0", core.hits)
	}
	onCounter.AssertZero(t, "graph entities differential parity")
	if fake.calls.Load() == 0 {
		t.Fatal("graph fake saw 0 calls: differential test is vacuous")
	}
}

// TestGraphEntitiesParityStatusClasses verifies the shaped responses
// actually cover counts-only, all 8 kinds, CloudResource appsync
// exclusion, truncation, silent limit/offset clamping, 400, and 404.
func TestGraphEntitiesParityStatusClasses(t *testing.T) {
	t.Parallel()

	library := graphEntitiesSeededMux(t, &graphEntitiesFake{})
	_, handler, _, counter := graphEntitiesServer(t, library, true)

	rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("counts only = %d %q, want 200", rec.Code, rec.Body.String())
	}
	var countsResp struct {
		Kinds    []map[string]any `json:"kinds"`
		Total    int              `json:"total"`
		Entities []map[string]any `json:"entities"`
		Limit    int              `json:"limit"`
		Offset   int              `json:"offset"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &countsResp); err != nil {
		t.Fatalf("unmarshal counts: %v", err)
	}
	if len(countsResp.Kinds) != 8 || countsResp.Total != 15 || len(countsResp.Entities) != 0 || countsResp.Limit != 50 {
		t.Fatalf("counts response = %+v, want 8 kinds, total 15, 0 entities, limit 50", countsResp)
	}

	cr := serveGraphEntities(handler, graphEntitiesPath+"?kind=cloud_resources", "", nil)
	if cr.Code != http.StatusOK || strings.Contains(cr.Body.String(), "appsync-secret-key") || !strings.Contains(cr.Body.String(), "bucket-alpha") {
		t.Fatalf("cloud_resources = %d %q, want bucket-alpha without appsync-secret-key", cr.Code, cr.Body.String())
	}

	for _, probe := range []struct {
		target string
		code   int
		want   string
	}{
		{graphEntitiesPath + "?kind=services&limit=1", http.StatusOK, `"truncated":true`},
		{graphEntitiesPath + "?kind=services&limit=999&offset=-5", http.StatusOK, `"limit":200`},
		{graphEntitiesPath + "?kind=services&limit=abc", http.StatusOK, `"limit":50`},
		{graphEntitiesPath + "?kind=bogus", http.StatusBadRequest, `unsupported kind`},
		{graphEntitiesPath + "/", http.StatusNotFound, `404 page not found`},
	} {
		r := serveGraphEntities(handler, probe.target, "", nil)
		if r.Code != probe.code || !strings.Contains(r.Body.String(), probe.want) {
			t.Errorf("%s = %d %q, want %d containing %q", probe.target, r.Code, r.Body.String(), probe.code, probe.want)
		}
	}
	counter.AssertZero(t, "status classes")
}

// TestGraphEntitiesGraphErrorShapes pins Neo4j failure classification
// through the real QueryRunner and GraphEntityInventoryHandler:
// 503 with Retry-After, 504 without Neo.* leak, fixed 500 without
// driver text, decode 500, and 499 on caller cancel.
func TestGraphEntitiesGraphErrorShapes(t *testing.T) {
	t.Parallel()

	t.Run("unavailable 503 with Retry-After", func(t *testing.T) {
		t.Parallel()
		for name, fake := range map[string]*graphEntitiesFake{
			"count read": {countErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}},
			"list read":  {listErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}},
		} {
			_, handler, core, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, fake), true)
			rec := serveGraphEntities(handler, graphEntitiesPath+"?kind=services", "", nil)
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") == "" {
				t.Errorf("%s = %d Retry-After=%q body=%q, want 503 with Retry-After", name, rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
			}
			if core.hits != 0 {
				t.Errorf("%s core hits = %d, want 0", name, core.hits)
			}
			counter.AssertZero(t, name)
		}
	})

	t.Run("deadline 504 without Neo code", func(t *testing.T) {
		t.Parallel()
		fake := &graphEntitiesFake{countErr: &graphread.ReadError{
			Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline",
			Code: "Neo.ClientError.Transaction.TransactionTimedOut",
		}}
		_, handler, _, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, fake), true)
		rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
		if rec.Code != http.StatusGatewayTimeout || strings.Contains(rec.Body.String(), "Neo.") {
			t.Fatalf("deadline = %d %q, want 504 without Neo.* leak", rec.Code, rec.Body.String())
		}
		counter.AssertZero(t, "deadline 504")
	})

	t.Run("unclassified and decode errors are fixed 500", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name   string
			fake   *graphEntitiesFake
			target string
			want   string
		}{
			{"count raw error", &graphEntitiesFake{countErr: errors.New("bolt://internal-neo:7687 reset")}, graphEntitiesPath, "graph entity kind count read failed"},
			{"list failed verdict", &graphEntitiesFake{listErr: &graphread.ReadError{Sentinel: graphread.ErrGraphReadFailed, Reason: "server", Code: "Neo.DatabaseError.General.UnknownError"}}, graphEntitiesPath + "?kind=services", "graph entity list read failed"},
			{"malformed count decode", &graphEntitiesFake{badCountRows: []map[string]any{{"bogus": int64(1)}}}, graphEntitiesPath, "graph entity kind count decode failed"},
		} {
			_, handler, _, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, tc.fake), true)
			rec := serveGraphEntities(handler, tc.target, "", nil)
			if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("%s = %d %q, want 500 containing %q", tc.name, rec.Code, rec.Body.String(), tc.want)
			}
			if strings.Contains(rec.Body.String(), "internal-neo") || strings.Contains(rec.Body.String(), "Neo.") {
				t.Errorf("%s leaked driver text: %q", tc.name, rec.Body.String())
			}
			counter.AssertZero(t, tc.name)
		}
	})

	t.Run("caller canceled answers 499", func(t *testing.T) {
		t.Parallel()
		fake := &graphEntitiesFake{blockCount: true}
		_, handler, _, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, fake), true)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		req := httptest.NewRequest(http.MethodGet, graphEntitiesPath, nil).WithContext(ctx)
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != 499 {
			t.Fatalf("canceled = %d %q, want 499", rec.Code, rec.Body.String())
		}
		counter.AssertZero(t, "canceled 499")
	})
}

// TestGraphEntitiesBudgetExpiry pins both budget-expiry paths:
// (1) a stalled library returning without writing after budget expiry
// gets the seam's retryable 503 with Retry-After: 1;
// (2) a blocked Neo4j statement inside the real handler stops promptly
// when the shortened seam budget expires.
func TestGraphEntitiesBudgetExpiry(t *testing.T) {
	t.Parallel()

	t.Run("silent library expiry answers 503 Retry-After 1", func(t *testing.T) {
		t.Parallel()
		stalled := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		})
		srv, handler, core, counter := graphEntitiesServer(t, stalled, true)
		srv.WithGraphEntitiesBudget(30 * time.Millisecond)

		start := time.Now()
		rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "1" {
			t.Fatalf("budget expiry = %d Retry-After=%q body=%q, want 503 Retry-After: 1", rec.Code, rec.Header().Get("Retry-After"), rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("returned after %v, want prompt budget expiry", elapsed)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "silent budget expiry")
	})

	t.Run("blocked graph statement stops at seam budget", func(t *testing.T) {
		t.Parallel()
		fake := &graphEntitiesFake{blockCount: true}
		srv, handler, core, counter := graphEntitiesServer(t, graphEntitiesSeededMux(t, fake), true)
		srv.WithGraphEntitiesBudget(40 * time.Millisecond)

		start := time.Now()
		rec := serveGraphEntities(handler, graphEntitiesPath, "", nil)
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "graph entity kind count read failed") {
			t.Fatalf("blocked graph budget expiry = %d %q, want fixed 500 under core caller-deadline policy", rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("returned after %v, want shortened budget to cancel graph read", elapsed)
		}
		if core.hits != 0 {
			t.Errorf("core hits = %d, want 0", core.hits)
		}
		counter.AssertZero(t, "blocked graph budget expiry")
	})
}
