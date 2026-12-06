// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

const (
	semanticCodeHintsPath   = "/api/v0/semantic/code-hints"
	semanticCodeHintsV1Path = "/api/v1/semantic/code-hints"
	semanticDocsObsPath     = "/api/v0/semantic/documentation-observations"
	semanticDocsObsV1Path   = "/api/v1/semantic/documentation-observations"
)

type semanticScriptedWorld struct {
	err       error
	stall     bool
	factReads atomic.Int64
}

func (w *semanticScriptedWorld) connector() driver.Connector {
	return semanticScriptedConnector{w: w}
}

type semanticScriptedConnector struct{ w *semanticScriptedWorld }

func (c semanticScriptedConnector) Connect(context.Context) (driver.Conn, error) {
	return semanticScriptedConn(c), nil
}
func (c semanticScriptedConnector) Driver() driver.Driver { return semanticScriptedDriver(c) }

type semanticScriptedDriver struct{ w *semanticScriptedWorld }

func (d semanticScriptedDriver) Open(string) (driver.Conn, error) {
	return semanticScriptedConn(d), nil
}

type semanticScriptedConn struct{ w *semanticScriptedWorld }

func (semanticScriptedConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (semanticScriptedConn) Close() error                             { return nil }
func (semanticScriptedConn) Begin() (driver.Tx, error)                { return nil, errors.New("no tx") }
func (semanticScriptedConn) CheckNamedValue(*driver.NamedValue) error { return nil }

func (c semanticScriptedConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.w.factReads.Add(1)
	if c.w.stall {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if c.w.err != nil {
		return nil, c.w.err
	}
	hasArg := func(want string) bool {
		for _, a := range args {
			if s, ok := a.Value.(string); ok && s == want {
				return true
			}
		}
		return false
	}
	switch {
	case strings.Contains(query, "FROM fact_records"):
		if hasArg("empty-scope") || hasArg("no-active-scope") {
			return &semanticScriptedRows{cols: []string{"payload"}}, nil
		}
		if strings.Contains(query, "semantic.code_hint") {
			row := []byte(`{"fact_id":"sh-1","fact_kind":"semantic.code_hint","scope_id":"scope-1","generation_id":"gen-1","source_system":"semantic_llm","observed_at":"2026-12-01T10:00:00Z","payload":{"hint_id":"hint-1","hint_type":"service_dependency","relationship_kind":"calls","hint_text":"payments calls ledger","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"corroborated","provider":{"provider_profile_id":"prof-1","provider_kind":"openai"}}}`)
			return &semanticScriptedRows{cols: []string{"payload"}, rows: [][]driver.Value{{row}}}, nil
		}
		row := []byte(`{"fact_id":"so-1","fact_kind":"semantic.documentation_observation","scope_id":"scope-1","generation_id":"gen-1","source_system":"semantic_llm","observed_at":"2026-12-01T10:00:00Z","payload":{"observation_id":"obs-1","observation_type":"endpoint_behavior","observation_text":"POST /charge retries idempotently","freshness_state":"fresh","policy_state":"allowed","admission_state":"admitted","corroboration_state":"uncorroborated","provider":{"provider_profile_id":"prof-1","provider_kind":"openai"}}}`)
		return &semanticScriptedRows{cols: []string{"payload"}, rows: [][]driver.Value{{row}}}, nil
	case strings.Contains(query, "FROM ingestion_scopes"):
		if hasArg("no-active-scope") {
			return &semanticScriptedRows{cols: []string{"status", "active_generation_id"}, rows: [][]driver.Value{{"active", ""}}}, nil
		}
		if hasArg("empty-scope") {
			return &semanticScriptedRows{cols: []string{"status", "active_generation_id"}, rows: [][]driver.Value{{"active", "gen-empty"}}}, nil
		}
		return &semanticScriptedRows{cols: []string{"status", "active_generation_id"}}, nil
	case strings.Contains(query, "FROM scope_generations"):
		if hasArg("gen-1") {
			return &semanticScriptedRows{cols: []string{"scope_id", "status"}, rows: [][]driver.Value{{"scope-1", "active"}}}, nil
		}
		return &semanticScriptedRows{cols: []string{"scope_id", "status"}}, nil
	default:
		return &semanticScriptedRows{cols: []string{"ok"}}, nil
	}
}

type semanticScriptedRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *semanticScriptedRows) Columns() []string { return r.cols }
func (r *semanticScriptedRows) Close() error      { return nil }
func (r *semanticScriptedRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

func newSemanticTestCoreMux(t testing.TB, w *semanticScriptedWorld) http.Handler {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(w.connector(), "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		Graph:                     nil,
		GraphDriven:               false,
		GraphBackend:              "",
		Getenv:                    func(string) string { return "" },
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
	})
	if err != nil {
		t.Fatalf("coreserve.NewCoreServeMux: %v", err)
	}
	return withSemanticV1Rewrite(mux)
}

func withSemanticV1Rewrite(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL != nil && strings.HasPrefix(r.URL.Path, "/api/v1/") {
			req := r.Clone(r.Context())
			req.URL.Path = "/api/v0/" + strings.TrimPrefix(req.URL.Path, "/api/v1/")
			if req.URL.RawPath != "" && strings.HasPrefix(req.URL.RawPath, "/api/v1/") {
				req.URL.RawPath = "/api/v0/" + strings.TrimPrefix(req.URL.RawPath, "/api/v1/")
			}
			r = req
		}
		next.ServeHTTP(w, r)
	})
}

func wireSemanticLocalServer(coreURL string, lib http.Handler, on, ready bool) *Server {
	return NewServer(coreURL, skeletonTestKey).
		WithWaveCompute(WaveLaneSemanticCodeHints, on).
		WithWaveComputeHandler(WaveLaneSemanticCodeHints, lib).
		WithWaveComputeReady(WaveLaneSemanticCodeHints, ready).
		WithWaveCompute(WaveLaneSemanticDocumentationObservations, on).
		WithWaveComputeHandler(WaveLaneSemanticDocumentationObservations, lib).
		WithWaveComputeReady(WaveLaneSemanticDocumentationObservations, ready)
}

func serveSemanticReq(h http.Handler, target, auth, accept string) *httptest.ResponseRecorder {
	req := waveReq(http.MethodGet, target, "", auth, accept)
	req.Header.Set("X-Correlation-ID", "semantic-parity-corr")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestSemanticZeroCore_ASTClaims(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET " + semanticCodeHintsPath, Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET " + semanticDocsObsPath, Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

func TestSemanticCompute_DifferentialParityAndZeroCoreTripwire(t *testing.T) {
	// Not parallel: swaps http.DefaultTransport as a zero-egress tripwire.
	w := &semanticScriptedWorld{}
	lib := newSemanticTestCoreMux(t, w)

	var coreForwardHits atomic.Int64
	offCore := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		coreForwardHits.Add(1)
		lib.ServeHTTP(rw, r)
	}))
	t.Cleanup(offCore.Close)

	offH := NewServer(offCore.URL, skeletonTestKey).Handler(DefaultV0Sunset)
	onSrv := wireSemanticLocalServer(offCore.URL, lib, true, true)
	counter := InstallCoreCallCounter(onSrv)
	onH := onSrv.Handler(DefaultV0Sunset)

	cases := []struct {
		name          string
		target        string
		wantStatus    int
		wantSubstr    string
		wantJSONKey   string
		absentJSONKey string
	}{
		{"hints_200_data", semanticCodeHintsPath + "?scope_id=scope-1", http.StatusOK, `"code_hints"`, "", ""},
		{"hints_200_empty", semanticCodeHintsPath + "?scope_id=empty-scope", http.StatusOK, `"no_semantic_evidence"`, "", ""},
		{"hints_200_no_active", semanticCodeHintsPath + "?scope_id=no-active-scope", http.StatusOK, `"no_active_generation"`, "", ""},
		{"hints_400_missing_filter", semanticCodeHintsPath + "?limit=5", http.StatusBadRequest, `"semantic_evidence.code_hints.list"`, "capability", "correlation_id"},
		{"hints_400_bad_limit_zero", semanticCodeHintsPath + "?scope_id=scope-1&limit=0", http.StatusBadRequest, `limit must be an integer between 1 and 200`, "correlation_id", "capability"},
		{"hints_400_bad_limit_over", semanticCodeHintsPath + "?scope_id=scope-1&limit=201", http.StatusBadRequest, `limit must be an integer between 1 and 200`, "correlation_id", "capability"},
		{"hints_400_bad_cursor", semanticCodeHintsPath + "?scope_id=scope-1&cursor=-1", http.StatusBadRequest, `cursor must be a non-negative integer offset`, "correlation_id", "capability"},
		{"hints_400_bad_updated_since", semanticCodeHintsPath + "?scope_id=scope-1&updated_since=bad-ts", http.StatusBadRequest, `updated_since must be an RFC3339 timestamp`, "correlation_id", "capability"},
		{"hints_v1_alias", semanticCodeHintsV1Path + "?scope_id=scope-1", http.StatusOK, `"code_hints"`, "", ""},
		{"hints_trailing_slash_404", semanticCodeHintsPath + "/", http.StatusNotFound, "404 page not found", "", ""},

		{"obs_200_data", semanticDocsObsPath + "?scope_id=scope-1", http.StatusOK, `"observations"`, "", ""},
		{"obs_200_empty", semanticDocsObsPath + "?scope_id=empty-scope", http.StatusOK, `"no_semantic_evidence"`, "", ""},
		{"obs_200_gen", semanticDocsObsPath + "?generation_id=gen-1", http.StatusOK, `"obs-1"`, "", ""},
		{"obs_400_missing_filter", semanticDocsObsPath + "?limit=5", http.StatusBadRequest, `"semantic_evidence.documentation_observations.list"`, "capability", "correlation_id"},
		{"obs_400_bad_limit_zero", semanticDocsObsPath + "?scope_id=scope-1&limit=0", http.StatusBadRequest, `limit must be an integer between 1 and 200`, "correlation_id", "capability"},
		{"obs_400_bad_limit_over", semanticDocsObsPath + "?scope_id=scope-1&limit=201", http.StatusBadRequest, `limit must be an integer between 1 and 200`, "correlation_id", "capability"},
		{"obs_400_bad_cursor", semanticDocsObsPath + "?scope_id=scope-1&cursor=nope", http.StatusBadRequest, `cursor must be a non-negative integer offset`, "correlation_id", "capability"},
		{"obs_400_bad_updated_since", semanticDocsObsPath + "?scope_id=scope-1&updated_since=not-iso", http.StatusBadRequest, `updated_since must be an RFC3339 timestamp`, "correlation_id", "capability"},
		{"obs_v1_alias", semanticDocsObsV1Path + "?scope_id=scope-1", http.StatusOK, `"observations"`, "", ""},
		{"obs_trailing_slash_404", semanticDocsObsPath + "/", http.StatusNotFound, "404 page not found", "", ""},
	}

	// Capture flag-OFF baseline over live HTTP transport first as positive control.
	type baselineResp struct {
		code int
		ct   string
		body string
	}
	offBaseline := make(map[string]baselineResp, len(cases)*2)
	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			resp := serveSemanticReq(offH, tc.target, "Bearer "+skeletonTestKey, accept)
			if resp.Code != tc.wantStatus {
				t.Fatalf("flag-OFF baseline %s accept=%q = %d, want %d\nbody=%s", tc.name, accept, resp.Code, tc.wantStatus, resp.Body.String())
			}
			offBaseline[tc.name+"|"+accept] = baselineResp{
				code: resp.Code,
				ct:   resp.Header().Get("Content-Type"),
				body: resp.Body.String(),
			}
		}
	}
	if wantHits := int64(len(cases) * 2); coreForwardHits.Load() != wantHits {
		t.Fatalf("flag-OFF baseline coreHits = %d, want %d", coreForwardHits.Load(), wantHits)
	}
	coreForwardHits.Store(0)

	// Install http.DefaultTransport tripwire before exercising flag-ON local execution.
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			got := serveSemanticReq(onH, tc.target, "Bearer "+skeletonTestKey, accept)
			wantDirect := serveSemanticReq(lib, tc.target, "Bearer "+skeletonTestKey, accept)
			wantOff := offBaseline[tc.name+"|"+accept]

			if got.Code != tc.wantStatus || wantDirect.Code != tc.wantStatus || wantOff.code != tc.wantStatus {
				t.Fatalf("%s accept=%q status: on=%d direct=%d off=%d want=%d\nbody=%s",
					tc.name, accept, got.Code, wantDirect.Code, wantOff.code, tc.wantStatus, got.Body.String())
			}
			if got.Body.String() != wantDirect.Body.String() || got.Body.String() != wantOff.body {
				t.Fatalf("%s accept=%q body mismatch:\non:     %s\ndirect: %s\noff:    %s",
					tc.name, accept, got.Body.String(), wantDirect.Body.String(), wantOff.body)
			}
			if got.Header().Get("Content-Type") != wantDirect.Header().Get("Content-Type") || got.Header().Get("Content-Type") != wantOff.ct {
				t.Fatalf("%s accept=%q Content-Type = %q, direct = %q, off = %q", tc.name, accept, got.Header().Get("Content-Type"), wantDirect.Header().Get("Content-Type"), wantOff.ct)
			}
			if !strings.Contains(got.Body.String(), tc.wantSubstr) {
				t.Errorf("%s accept=%q missing %q in %s", tc.name, accept, tc.wantSubstr, got.Body.String())
			}
			if tc.wantJSONKey != "" {
				assertSemanticErrorKeys(t, tc.name+" accept="+accept, got.Body.Bytes(), accept == EnvelopeMIME, tc.wantJSONKey, tc.absentJSONKey)
			}
		}
	}

	counter.AssertZero(t, "semantic differential parity")
	if coreForwardHits.Load() != 0 {
		t.Fatalf("flag-ON parity hit core %d times, want 0", coreForwardHits.Load())
	}
	if tripwire.calls.Load() != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", tripwire.calls.Load())
	}
	if w.factReads.Load() == 0 {
		t.Fatal("expected local scripted DB reads, got 0")
	}
}

func assertSemanticErrorKeys(t *testing.T, label string, raw []byte, envelope bool, wantKey, absentKey string) {
	t.Helper()
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("%s invalid JSON: %v body=%s", label, err, string(raw))
	}
	obj := decoded
	if envelope {
		inner, ok := decoded["error"].(map[string]any)
		if !ok {
			t.Fatalf("%s missing error envelope in %s", label, string(raw))
		}
		obj = inner
	}
	if v, _ := obj[wantKey].(string); strings.TrimSpace(v) == "" {
		t.Errorf("%s expected non-empty %q in %v", label, wantKey, obj)
	}
	if _, present := obj[absentKey]; present {
		t.Errorf("%s unexpected %q in %v", label, absentKey, obj)
	}
}

func TestSemanticCompute_AuthMatrixUnreadyErrorsAndFlagOff(t *testing.T) {
	t.Parallel()

	w := &semanticScriptedWorld{}
	lib := newSemanticTestCoreMux(t, w)
	core, coreHits := newTripwireCore(t, http.StatusAccepted, `{"relayed":true}`)

	srv := wireSemanticLocalServer(core.URL, lib, true, true)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		lane WaveComputeLane
		path string
	}{
		{WaveLaneSemanticCodeHints, semanticCodeHintsPath + "?scope_id=scope-1"},
		{WaveLaneSemanticDocumentationObservations, semanticDocsObsPath + "?scope_id=scope-1"},
	} {
		// Auth denials fail closed locally with zero core calls.
		if rec := serveSemanticReq(h, tc.path, "", ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s keyless = %d, want 401", tc.lane, rec.Code)
		}
		junkReq := httptest.NewRequest(http.MethodGet, tc.path, nil)
		junkReq.Header.Set("Cookie", "junk=1")
		junkRec := httptest.NewRecorder()
		h.ServeHTTP(junkRec, junkReq)
		if junkRec.Code != http.StatusUnauthorized {
			t.Fatalf("%s junk cookie = %d, want 401", tc.lane, junkRec.Code)
		}
		emptyKeySrv := NewServer(core.URL, "").WithWaveCompute(tc.lane, true).WithWaveComputeHandler(tc.lane, lib).WithWaveComputeReady(tc.lane, true)
		if rec := serveSemanticReq(emptyKeySrv.Handler(DefaultV0Sunset), tc.path, "Bearer "+skeletonTestKey, ""); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s empty apiKey = %d, want 401", tc.lane, rec.Code)
		}

		// Local 403 family authorizer deny.
		denyRec := httptest.NewRecorder()
		srv.serveWaveComputeLocalAs(denyRec, httptest.NewRequest(http.MethodGet, tc.path, nil), false, mustWaveComputeLaneIndex(tc.lane), authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
		if denyRec.Code != http.StatusForbidden || !strings.Contains(denyRec.Body.String(), w8bNarrowFamilyDenyMessage) {
			t.Fatalf("%s 403 = %d %s", tc.lane, denyRec.Code, denyRec.Body.String())
		}

		// Unready / nil handler fails closed 503 locally (never 501 / empty 200).
		unreadyH := NewServer(core.URL, skeletonTestKey).WithWaveCompute(tc.lane, true).WithWaveComputeReady(tc.lane, false).Handler(DefaultV0Sunset)
		u503 := serveSemanticReq(unreadyH, tc.path, "Bearer "+skeletonTestKey, "")
		if u503.Code != http.StatusServiceUnavailable || !strings.Contains(u503.Body.String(), `"reason":"unconfigured"`) {
			t.Fatalf("%s unready 503 = %d %s", tc.lane, u503.Code, u503.Body.String())
		}

		// Silent slow handler triggers 503 Retry-After: 1 timeout.
		slowSrv := NewServer(core.URL, skeletonTestKey).
			WithWaveCompute(tc.lane, true).
			WithWaveComputeRequestBudget(tc.lane, 15*time.Millisecond).
			WithWaveComputeReady(tc.lane, true).
			WithWaveComputeHandler(tc.lane, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
		tRec := serveSemanticReq(slowSrv.Handler(DefaultV0Sunset), tc.path, "Bearer "+skeletonTestKey, "")
		if tRec.Code != http.StatusServiceUnavailable || tRec.Header().Get("Retry-After") != "1" || !strings.Contains(tRec.Body.String(), `"reason":"timeout"`) {
			t.Fatalf("%s timeout 503 = %d Retry-After=%q %s", tc.lane, tRec.Code, tRec.Header().Get("Retry-After"), tRec.Body.String())
		}
	}
	counter.AssertZero(t, "local denials and unready checks")
	if coreHits.Load() != 0 {
		t.Fatalf("coreHits = %d, want 0", coreHits.Load())
	}

	// Store failure returns redacted 500 carrying capability, matching coreserve.
	errW := &semanticScriptedWorld{err: errors.New("pg-secret-dsn-marker")}
	errMux := newSemanticTestCoreMux(t, errW)
	errH := wireSemanticLocalServer(core.URL, errMux, true, true).Handler(DefaultV0Sunset)
	for _, target := range []string{semanticCodeHintsPath + "?scope_id=scope-1", semanticDocsObsPath + "?scope_id=scope-1"} {
		for _, accept := range []string{"", EnvelopeMIME} {
			got := serveSemanticReq(errH, target, "Bearer "+skeletonTestKey, accept)
			want := serveSemanticReq(errMux, target, "Bearer "+skeletonTestKey, accept)
			if got.Code != http.StatusInternalServerError || got.Body.String() != want.Body.String() {
				t.Fatalf("store error %s accept=%q: got=%d %s want=%d %s", target, accept, got.Code, got.Body.String(), want.Code, want.Body.String())
			}
			if strings.Contains(got.Body.String(), "pg-secret-dsn-marker") {
				t.Fatalf("store error leaked backend text: %s", got.Body.String())
			}
			assertSemanticErrorKeys(t, "store 500 "+target, got.Body.Bytes(), accept == EnvelopeMIME, "capability", "correlation_id")
		}
	}

	// Stalled DB query expires request budget inside coreserve cleanly, matching standalone coreserve 500 with zero core calls.
	stallMux := newSemanticTestCoreMux(t, &semanticScriptedWorld{stall: true})
	stallSrv := NewServer(core.URL, skeletonTestKey).
		WithWaveCompute(WaveLaneSemanticCodeHints, true).
		WithWaveComputeRequestBudget(WaveLaneSemanticCodeHints, 20*time.Millisecond).
		WithWaveComputeReady(WaveLaneSemanticCodeHints, true).
		WithWaveComputeHandler(WaveLaneSemanticCodeHints, stallMux)
	dbStallRec := serveSemanticReq(stallSrv.Handler(DefaultV0Sunset), semanticCodeHintsPath+"?scope_id=scope-1", "Bearer "+skeletonTestKey, "")
	directReq := waveReq(http.MethodGet, semanticCodeHintsPath+"?scope_id=scope-1", "", "Bearer "+skeletonTestKey, "")
	dctx, dcancel := context.WithTimeout(directReq.Context(), 20*time.Millisecond)
	defer dcancel()
	directRec := httptest.NewRecorder()
	stallMux.ServeHTTP(directRec, directReq.WithContext(dctx))
	if dbStallRec.Code != http.StatusInternalServerError || dbStallRec.Body.String() != directRec.Body.String() || !strings.Contains(dbStallRec.Body.String(), `"semantic_evidence.code_hints.list"`) || coreHits.Load() != 0 {
		t.Fatalf("db stall timeout = %d %s (direct %d %s) coreHits=%d, want 500 matching coreserve with capability/0",
			dbStallRec.Code, dbStallRec.Body.String(), directRec.Code, directRec.Body.String(), coreHits.Load())
	}

	// Foreign bearer and session cookie relay explicitly to core.
	foreignRec := serveSemanticReq(h, semanticCodeHintsPath+"?scope_id=scope-1", "Bearer foreign-scoped-token", "")
	if foreignRec.Code != http.StatusAccepted || coreHits.Load() != 1 {
		t.Fatalf("foreign bearer = %d coreHits=%d, want 202/1", foreignRec.Code, coreHits.Load())
	}
	sessReq := httptest.NewRequest(http.MethodGet, semanticDocsObsPath+"?scope_id=scope-1", nil)
	sessReq.Header.Set("Cookie", "eshu_session=opaque-session")
	sessRec := httptest.NewRecorder()
	h.ServeHTTP(sessRec, sessReq)
	if sessRec.Code != http.StatusAccepted || coreHits.Load() != 2 {
		t.Fatalf("session cookie = %d coreHits=%d, want 202/2", sessRec.Code, coreHits.Load())
	}

	// Flag OFF with handler attached still relays to core byte-identically.
	offH := wireSemanticLocalServer(core.URL, lib, false, true).Handler(DefaultV0Sunset)
	offRec := serveSemanticReq(offH, semanticCodeHintsPath+"?scope_id=scope-1", "Bearer "+skeletonTestKey, "")
	if offRec.Code != http.StatusAccepted || offRec.Body.String() != `{"relayed":true}` || coreHits.Load() != 3 {
		t.Fatalf("flag OFF relay = %d %q coreHits=%d, want 202/3", offRec.Code, offRec.Body.String(), coreHits.Load())
	}
}
