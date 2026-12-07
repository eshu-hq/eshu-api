// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

func serveWorkloadsParityReq(h http.Handler, target, accept string) *httptest.ResponseRecorder {
	req := authedRequest(http.MethodGet, target)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func assertWorkloadsParityMatch(t *testing.T, label string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code || got.Body.String() != want.Body.String() {
		t.Fatalf("%s mismatch:\ngot  (%d): %s\nwant (%d): %s", label, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	for _, hdr := range []string{"Content-Type", "Retry-After"} {
		if got.Header().Get(hdr) != want.Header().Get(hdr) {
			t.Errorf("%s header %s = %q, want %q", label, hdr, got.Header().Get(hdr), want.Header().Get(hdr))
		}
	}
}

// TestWorkloadsErrorParity proves ON == OFF == direct coreserve byte and
// header parity (plain + Accept: application/eshu.envelope+json) on #314
// and #315 for graph deadline (504), graph unavailable (503 Retry-After: 2),
// permanent substring-index not ready (503, no Retry-After), and >50 same-name
// handle candidate overflow (500).
func TestWorkloadsErrorParity(t *testing.T) {
	t.Parallel()
	const (
		contextIDPath     = "/api/v0/workloads/" + workloadsTestID + "/context"
		storyIDPath       = "/api/v0/workloads/" + workloadsTestID + "/story"
		contextHandlePath = "/api/v0/workloads/" + workloadsTestHandle + "/context"
		storyHandlePath   = "/api/v0/workloads/" + workloadsTestHandle + "/story"
	)

	type errorTarget struct {
		path       string
		wantSubstr string
	}
	cases := []struct {
		name           string
		newWorld       func() *workloadsFakeWorld
		targets        []errorTarget
		wantStatus     int
		wantRetryAfter string
		forbidSubstr   string
	}{
		{
			name: "504 graph deadline",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{
					failGraphSubstr: "MATCH (w:Workload)",
					failGraphErr: &graphread.ReadError{
						Sentinel: apilibadmin.ErrGraphReadDeadline,
						Reason:   "deadline",
						Code:     "Neo.ClientError.Transaction.TransactionTimedOut",
					},
				}
			},
			targets: []errorTarget{
				{contextIDPath, "graph query exceeded its deadline"},
				{storyIDPath, "graph query exceeded its deadline"},
			},
			wantStatus: http.StatusGatewayTimeout,
		},
		{
			name: "504 graph deadline during enrichment",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{
					failGraphSubstr: "PROVISIONS_DEPENDENCY_FOR",
					failGraphErr: &graphread.ReadError{
						Sentinel: apilibadmin.ErrGraphReadDeadline,
						Reason:   "deadline",
						Code:     "Neo.ClientError.Transaction.TransactionTimedOut",
					},
				}
			},
			targets: []errorTarget{
				{contextIDPath, "graph query exceeded its deadline"},
				{storyIDPath, "graph query exceeded its deadline"},
			},
			wantStatus: http.StatusGatewayTimeout,
		},
		{
			name: "503 graph unavailable with Retry-After 2",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{
					failGraphSubstr: "MATCH (w:Workload)",
					failGraphErr: &graphread.ReadError{
						Sentinel: apilibadmin.ErrGraphUnavailable,
						Reason:   "connectivity",
					},
				}
			},
			targets: []errorTarget{
				{contextIDPath, "graph temporarily unavailable"},
				{storyIDPath, "graph temporarily unavailable"},
			},
			wantStatus:     http.StatusServiceUnavailable,
			wantRetryAfter: "2",
		},
		{
			name: "503 graph unavailable with Retry-After 2 during enrichment",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{
					failGraphSubstr: "PROVISIONS_DEPENDENCY_FOR",
					failGraphErr: &graphread.ReadError{
						Sentinel: apilibadmin.ErrGraphUnavailable,
						Reason:   "connectivity",
					},
				}
			},
			targets: []errorTarget{
				{contextIDPath, "graph temporarily unavailable"},
				{storyIDPath, "graph temporarily unavailable"},
			},
			wantStatus:     http.StatusServiceUnavailable,
			wantRetryAfter: "2",
		},
		{
			name: "503 substring indexes not ready permanent",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{
					failPGSubstr: "eshu_require_content_substring_indexes_ready()",
					failPGErr: &pgconn.PgError{
						Code:    "55000",
						Message: "content substring indexes are not ready",
					},
				}
			},
			targets: []errorTarget{
				{contextIDPath, "content substring indexes are not ready"},
				{storyIDPath, "content substring indexes are not ready"},
			},
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name: "500 candidate overflow on workload handle",
			newWorld: func() *workloadsFakeWorld {
				return &workloadsFakeWorld{overflowCandidates: true}
			},
			targets: []errorTarget{
				{contextHandlePath, "workload context query failed"},
				{storyHandlePath, "workload story query failed"},
			},
			wantStatus:   http.StatusInternalServerError,
			forbidSubstr: "exceed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			library := newWorkloadsMux(t, tc.newWorld())
			direct := newWorkloadsMux(t, tc.newWorld())
			upstream := newLingerServer(t, newWorkloadsMux(t, tc.newWorld()))

			onSrv := newWorkloadsOnServer(t, upstream.URL, library)
			onHandler := onSrv.Handler(DefaultV0Sunset)
			offHandler := NewServer(skeletonTestKey).Handler(DefaultV0Sunset)

			for _, target := range tc.targets {
				for _, accept := range []string{"", EnvelopeMIME} {
					gotOn := serveWorkloadsParityReq(onHandler, target.path, accept)
					gotOff := serveWorkloadsParityReq(offHandler, target.path, accept)
					gotDirect := serveWorkloadsParityReq(direct, target.path, accept)
					if gotOn.Code != tc.wantStatus {
						t.Fatalf("%s accept=%q ON status = %d, want %d; body=%s", target.path, accept, gotOn.Code, tc.wantStatus, gotOn.Body.String())
					}
					if ra := gotOn.Header().Get("Retry-After"); ra != tc.wantRetryAfter {
						t.Errorf("%s accept=%q Retry-After = %q, want %q", target.path, accept, ra, tc.wantRetryAfter)
					}
					if gotOff.Code != http.StatusServiceUnavailable || !strings.Contains(gotOff.Body.String(), `"reason":"unconfigured"`) {
						t.Fatalf("%s accept=%q OFF status = %d %s, want local 503 unconfigured", target.path, accept, gotOff.Code, gotOff.Body.String())
					}
					assertWorkloadsParityMatch(t, target.path+" accept="+accept+" ON vs direct", gotOn, gotDirect)
					if !strings.Contains(gotOn.Body.String(), target.wantSubstr) {
						t.Errorf("%s accept=%q body missing %q: %s", target.path, accept, target.wantSubstr, gotOn.Body.String())
					}
					if tc.forbidSubstr != "" && strings.Contains(gotOn.Body.String(), tc.forbidSubstr) {
						t.Errorf("%s accept=%q body leaked %q: %s", target.path, accept, tc.forbidSubstr, gotOn.Body.String())
					}
				}
			}
		})
	}
}

// TestWorkloadsZeroCoreTripwireAndAuthMatrix swaps http.DefaultTransport, so it is non-parallel.
func TestWorkloadsZeroCoreTripwireAndAuthMatrix(t *testing.T) {
	library := newWorkloadsMux(t, &workloadsFakeWorld{})
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	srv := newWorkloadsOnServer(t, core.URL, library)
	h := srv.Handler(DefaultV0Sunset)

	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	paths := []string{
		"/api/v0/workloads/" + workloadsTestID + "/context",
		"/api/v0/workloads/" + workloadsTestID + "/story",
	}
	for _, p := range paths {
		for _, target := range []string{p, p + "/", strings.Replace(p, "/api/v0/", "/api/v1/", 1)} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, authedRequest(http.MethodGet, target))
			want := http.StatusOK
			if strings.HasSuffix(target, "/") {
				want = http.StatusNotFound
			}
			if rec.Code != want {
				t.Errorf("%s = %d, want %d", target, rec.Code, want)
			}
		}
		for _, bad := range []*http.Request{
			httptest.NewRequest(http.MethodGet, p, nil),
			func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, p, nil)
				r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bad)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("unauth %s = %d, want 401", p, rec.Code)
			}
		}
	}
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("DefaultTransport calls = %d, want 0", got)
	}
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	// Unready 503, 403 deny, and budget timeout 503 keep zero core hits.
	for _, lane := range []WaveComputeLane{WaveLaneWorkloadsContext, WaveLaneWorkloadsStory} {
		idx := mustWaveComputeLaneIndex(lane)
		denyRec := httptest.NewRecorder()
		srv.serveWaveComputeLocalAs(denyRec, authedRequest(http.MethodGet, paths[0]), false, idx, authorizeEntitySharedKey, entityFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden {
			t.Errorf("%s deny = %d, want 403", lane, denyRec.Code)
		}
		srv.WithWaveComputeReady(lane, false)
	}
	for _, p := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, p))
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
			t.Errorf("unready %s = %d Retry-After=%q, want 503 empty Retry-After", p, rec.Code, rec.Header().Get("Retry-After"))
		}
	}

	// Budget expiry 503 with Retry-After: 1.
	timeoutSrv := NewServer(skeletonTestKey).
		WithWaveCompute(WaveLaneWorkloadsContext, true).
		WithWaveComputeRequestBudget(WaveLaneWorkloadsContext, 10*time.Millisecond).
		WithWaveComputeHandler(WaveLaneWorkloadsContext, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
	tRec := httptest.NewRecorder()
	timeoutSrv.Handler(DefaultV0Sunset).ServeHTTP(tRec, authedRequest(http.MethodGet, paths[0]))
	if tRec.Code != http.StatusServiceUnavailable || tRec.Header().Get("Retry-After") != waveComputeBudgetRetryAfter {
		t.Errorf("budget timeout = %d Retry-After=%q, want 503 Retry-After=1", tRec.Code, tRec.Header().Get("Retry-After"))
	}

	// Foreign bearer, session cookie, and untouched sibling fail closed locally (401/503) without core.
	http.DefaultTransport = original
	for _, p := range paths {
		for _, r := range []*http.Request{
			waveReq(http.MethodGet, p, "", "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				req := httptest.NewRequest(http.MethodGet, p, nil)
				req.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess-1"})
				return req
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			if rec.Code != http.StatusUnauthorized {
				t.Errorf("foreign %s = %d %s, want 401", p, rec.Code, rec.Body.String())
			}
		}
	}
	sibRec := httptest.NewRecorder()
	h.ServeHTTP(sibRec, authedRequest(http.MethodGet, "/api/v0/entities/ent-1/context"))
	if sibRec.Code != http.StatusServiceUnavailable || !strings.Contains(sibRec.Body.String(), `"reason":"unconfigured"`) {
		t.Errorf("sibling = %d %s, want 503 unconfigured", sibRec.Code, sibRec.Body.String())
	}

	// Positive control: flag OFF fails closed locally 503.
	srv.WithWaveCompute(WaveLaneWorkloadsContext, false).WithWaveCompute(WaveLaneWorkloadsStory, false)
	for _, p := range paths {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authedRequest(http.MethodGet, p))
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"reason":"unconfigured"`) {
			t.Errorf("OFF %s = %d %s, want 503 unconfigured", p, rec.Code, rec.Body.String())
		}
	}
	_ = json.Valid
}
