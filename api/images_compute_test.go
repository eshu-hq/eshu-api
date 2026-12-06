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
	"sync"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"
	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/graphread"
)

const (
	imagesListPath       = "/api/v0/images"
	imagesTagHistoryPath = "/api/v0/images/tag-history"
	imagesSpanName       = "images graph read"
	imagesTestRepoID     = "oci-registry://ghcr.io/acme/payments"
	imagesTestImageRef   = "ghcr.io/acme/payments:v1.2.3"
)

// imagesGraphFake backs real graphread.QueryRunner instances for hermetic
// parity, scanner-corpus, and failure-class proofs across #231 and #232.
type imagesGraphFake struct {
	mu     sync.Mutex
	images []map[string]any
	tagObs []map[string]any
	runErr error
	stmts  []string
	runs   int
}

func (f *imagesGraphFake) NewReadSession(context.Context) graphread.Session {
	return &imagesFakeSession{f: f}
}
func (f *imagesGraphFake) Close(context.Context) error { return nil }
func (f *imagesGraphFake) snapshot() ([]string, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.stmts...), f.runs
}

type imagesFakeSession struct{ f *imagesGraphFake }

func (s *imagesFakeSession) Close(context.Context) error { return nil }
func (s *imagesFakeSession) Run(_ context.Context, cypher string, params map[string]any, _ time.Duration) ([]map[string]any, error) {
	s.f.mu.Lock()
	s.f.runs++
	s.f.stmts = append(s.f.stmts, cypher)
	runErr, images, tagObs := s.f.runErr, s.f.images, s.f.tagObs
	s.f.mu.Unlock()
	if runErr != nil {
		return nil, runErr
	}
	switch {
	case strings.Contains(cypher, "MATCH (img:ContainerImage)"):
		return filterFakeImages(images, params), nil
	case strings.Contains(cypher, "MATCH (t:ContainerImageTagObservation"):
		return filterFakeTagObs(tagObs, cypher, params), nil
	default:
		return nil, fmt.Errorf("images fake: unexpected cypher %.100q", cypher)
	}
}

func filterFakeImages(rows []map[string]any, params map[string]any) []map[string]any {
	digest, _ := params["digest"].(string)
	repoID, _ := params["repository_id"].(string)
	tag, _ := params["tag"].(string)
	var matched []map[string]any
	for _, r := range rows {
		if (digest == "" || r["digest"] == digest) &&
			(repoID == "" || r["repository_id"] == repoID) &&
			(tag == "" || r["source_tag"] == tag) {
			matched = append(matched, r)
		}
	}
	return sliceWindow(matched, paramInt(params["offset"], 0), paramInt(params["limit"], len(rows)))
}

func filterFakeTagObs(rows []map[string]any, cypher string, params map[string]any) []map[string]any {
	imageRef, _ := params["image_ref"].(string)
	afterAt, _ := params["after_at"].(string)
	afterUID, _ := params["after_uid"].(string)
	var matched []map[string]any
	for _, r := range rows {
		if r["image_ref"] != imageRef {
			continue
		}
		obsAt, hasAt := r["first_observed_at"].(string)
		isNull := !hasAt || r["first_observed_at"] == nil
		uid, _ := r["uid"].(string)
		if strings.Contains(cypher, "WHERE t.first_observed_at IS NULL AND t.uid > $after_uid") && (!isNull || uid <= afterUID) {
			continue
		}
		if strings.Contains(cypher, "WHERE t.first_observed_at > $after_at") && !isNull && (obsAt < afterAt || (obsAt == afterAt && uid <= afterUID)) {
			continue
		}
		matched = append(matched, r)
	}
	offset := 0
	if strings.Contains(cypher, "SKIP $offset") {
		offset = paramInt(params["offset"], 0)
	}
	return sliceWindow(matched, offset, paramInt(params["limit"], len(rows)))
}

func imagesSeededFake() *imagesGraphFake {
	imgRow := func(id, uid, digest, repoID, name, tag, mt, cfg string, sz int64) map[string]any {
		return map[string]any{
			"id": id, "uid": uid, "digest": digest, "repository_id": repoID, "name": name,
			"source_tag": tag, "media_type": mt, "artifact_type": "", "config_digest": cfg,
			"size_bytes": sz, "source_system": "oci",
		}
	}
	obsRow := func(uid, resolved, prev string, mutated bool, at any) map[string]any {
		return map[string]any{
			"image_ref": imagesTestImageRef, "tag": "v1.2.3", "resolved_digest": resolved,
			"previous_digest": prev, "mutated": mutated, "first_observed_at": at,
			"repository_id": imagesTestRepoID, "identity_strength": "digest", "uid": uid,
		}
	}
	return &imagesGraphFake{
		images: []map[string]any{
			imgRow("img-1", "uid-img-1", "sha256:1111aaaa", imagesTestRepoID, "payments", "v1.2.3", "application/vnd.oci.image.manifest.v1+json", "sha256:cfg1", 4096),
			imgRow("img-2", "uid-img-2", "sha256:2222bbbb", "oci-registry://ghcr.io/acme/ledger", "ledger", "latest", "application/vnd.oci.image.index.v1+json", "sha256:cfg2", 8192),
		},
		// 2 timestamped + 2 null-tail rows exercise OffsetCypher, AfterKeyCypher, and NullTailCypher.
		tagObs: []map[string]any{
			obsRow("obs-1", "sha256:1111aaaa", "", false, "2026-01-01T00:00:00Z"),
			obsRow("obs-2", "sha256:2222bbbb", "sha256:1111aaaa", true, "2026-01-02T00:00:00Z"),
			obsRow("obs-3", "sha256:3333cccc", "sha256:2222bbbb", true, nil),
			obsRow("obs-4", "sha256:4444dddd", "sha256:3333cccc", true, nil),
		},
	}
}

func newImagesTestMux(tb testing.TB, fake graphread.SessionFactory) http.Handler {
	tb.Helper()
	env := map[string]string{
		graphread.EnvURI: "bolt://127.0.0.1:7687", graphread.EnvUsername: "neo4j",
		graphread.EnvPassword: "testpass", graphread.EnvDatabase: "neo4j",
	}
	cfg, ok, err := graphread.LoadConfig(func(k string) string { return env[k] }, "neo4j")
	if err != nil || !ok {
		tb.Fatalf("graphread.LoadConfig = (%v, %v)", ok, err)
	}
	runner, err := graphread.NewQueryRunner(fake, cfg)
	if err != nil {
		tb.Fatalf("graphread.NewQueryRunner: %v", err)
	}
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB: nil, Graph: runner.WithCoreCallerDeadline().WithSpanName(imagesSpanName),
		GraphBackend: coreserve.GraphBackendNeo4j, GraphDriven: false,
		Getenv: func(string) string { return "" }, APIKey: skeletonTestKey,
		ScopedTokenResolver: nil, AuthEnforcementConfigured: true,
		Governance:      coreserve.GovernanceStatusConfigFromEnv(func(string) string { return "" }, true),
		GovernanceAudit: nil, Profile: coreserve.QueryProfile("production"),
	})
	if err != nil {
		tb.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

func newImagesTestServer(coreURL string, on, ready bool, mux http.Handler, tel *Telemetry) *Server {
	srv := NewServer(coreURL, skeletonTestKey)
	if tel != nil {
		srv.WithTelemetry(tel)
	}
	for _, lane := range []WaveComputeLane{WaveLaneImages, WaveLaneImagesTagHistory} {
		srv.WithWaveCompute(lane, on).
			WithWaveComputeHandler(lane, mux).
			WithWaveComputeReady(lane, ready)
	}
	return srv
}

// TestZeroCore_ImagesClaim is the Layer-1 static AST zero-core claim for both
// #231 and #232 through Server.serveWaveComputeLocalAs.
func TestZeroCore_ImagesClaim(t *testing.T) {
	t.Parallel()
	AssertNoCorePath(t, []RouteClaim{
		{Pattern: "GET /api/v0/images", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
		{Pattern: "GET /api/v0/images/tag-history", Handler: "Server.serveWaveComputeLocalAs", Credential: "shared-key"},
	})
}

// TestImagesDifferentialParityAndScannerCorpus proves byte-identical parity
// against both standalone coreserve.NewCoreServeMux and flag-OFF core forward
// across #231 and #232 (plain + envelope, pagination + nil-Cursors keyset
// continuation into the null tail, 400 validation, /api/v1 aliases, and
// trailing-slash 404s) while verifying every captured Cypher query scans clean.
func TestImagesDifferentialParityAndScannerCorpus(t *testing.T) {
	t.Parallel()

	localFake := imagesSeededFake()
	localMux := newImagesTestMux(t, localFake)
	directMux := newImagesTestMux(t, imagesSeededFake())
	relayCore := newLingerServer(t, newImagesTestMux(t, imagesSeededFake()))
	t.Cleanup(relayCore.Close)

	localSrv := newImagesTestServer(relayCore.URL, true, true, localMux, nil)
	localCounter := InstallCoreCallCounter(localSrv)
	localHandler := localSrv.Handler(DefaultV0Sunset)
	offHandler := newImagesTestServer(relayCore.URL, false, true, localMux, nil).Handler(DefaultV0Sunset)

	baseTH := imagesTagHistoryPath + "?repository_id=" + url.QueryEscape(imagesTestRepoID) + "&tag=v1.2.3"
	nextCursorOf := func(target string) string {
		rec := httptest.NewRecorder()
		localHandler.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("cursor seed %s = %d %q", target, rec.Code, rec.Body.String())
		}
		var body struct {
			NextCursor string `json:"next_cursor"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.NextCursor == "" {
			t.Fatalf("cursor seed %s decode=(%q, %v) body=%s", target, body.NextCursor, err, rec.Body.String())
		}
		return body.NextCursor
	}
	c1 := nextCursorOf(baseTH + "&limit=1")
	c2 := nextCursorOf(baseTH + "&limit=1&cursor=" + url.QueryEscape(c1))
	c3 := nextCursorOf(baseTH + "&limit=1&cursor=" + url.QueryEscape(c2))

	cases := []struct {
		name, target string
		wantCode     int
		wantSub      string
	}{
		{"#231 list all", imagesListPath, http.StatusOK, `"count":2`},
		{"#231 filter repo+tag", imagesListPath + "?repository_id=" + url.QueryEscape(imagesTestRepoID) + "&tag=v1.2.3", http.StatusOK, `"registry":"ghcr.io"`},
		{"#231 filter digest", imagesListPath + "?digest=sha256:2222bbbb", http.StatusOK, `"repository":"acme/ledger"`},
		{"#231 paginated", imagesListPath + "?limit=1&offset=0", http.StatusOK, `"truncated":true`},
		{"#231 v1 alias", "/api/v1/images?limit=1", http.StatusOK, `"sha256:1111aaaa"`},
		{"#231 trailing slash 404", imagesListPath + "/", http.StatusNotFound, ""},
		{"#231 400 bad limit 0", imagesListPath + "?limit=0", http.StatusBadRequest, "limit must be between 1 and 200"},
		{"#231 400 bad limit 201", imagesListPath + "?limit=201", http.StatusBadRequest, "limit must be between 1 and 200"},
		{"#231 400 bad offset", imagesListPath + "?offset=-1", http.StatusBadRequest, "offset must be a non-negative integer"},

		{"#232 tag-history all", baseTH, http.StatusOK, `"count":4`},
		{"#232 offset page", baseTH + "&limit=1&offset=1", http.StatusOK, `"sha256:2222bbbb"`},
		{"#232 cursor page2 AfterKey", baseTH + "&limit=1&cursor=" + url.QueryEscape(c1), http.StatusOK, `"sha256:2222bbbb"`},
		{"#232 cursor page3 into null tail", baseTH + "&limit=1&cursor=" + url.QueryEscape(c2), http.StatusOK, `"sha256:3333cccc"`},
		{"#232 cursor page4 NullTail", baseTH + "&limit=1&cursor=" + url.QueryEscape(c3), http.StatusOK, `"sha256:4444dddd"`},
		{"#232 v1 alias", "/api/v1/images/tag-history?repository_id=" + url.QueryEscape(imagesTestRepoID) + "&tag=v1.2.3", http.StatusOK, `"tag_history"`},
		{"#232 trailing slash 404", imagesTagHistoryPath + "/", http.StatusNotFound, ""},
		{"#232 400 missing repo", imagesTagHistoryPath + "?tag=v1", http.StatusBadRequest, "repository_id and tag are required"},
		{"#232 400 missing tag", imagesTagHistoryPath + "?repository_id=" + url.QueryEscape(imagesTestRepoID), http.StatusBadRequest, "repository_id and tag are required"},
		{"#232 400 bad repo prefix", imagesTagHistoryPath + "?repository_id=ghcr.io/acme/payments&tag=v1", http.StatusBadRequest, "oci-registry://"},
		{"#232 400 bad offset", baseTH + "&offset=-1", http.StatusBadRequest, "offset must be a non-negative integer"},
		{"#232 400 bad cursor", baseTH + "&cursor=not-a-valid-cursor", http.StatusBadRequest, "cursor is not a usable continuation"},
		{"#232 400 cursor+offset", baseTH + "&offset=1&cursor=" + url.QueryEscape(c1), http.StatusBadRequest, "mutually exclusive"},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			gotLocal, wantDirect, wantRelay := httptest.NewRecorder(), httptest.NewRecorder(), httptest.NewRecorder()
			localHandler.ServeHTTP(gotLocal, waveReq(http.MethodGet, tc.target, "", "Bearer "+skeletonTestKey, accept))
			directMux.ServeHTTP(wantDirect, waveReq(http.MethodGet, strings.Replace(tc.target, "/api/v1/", "/api/v0/", 1), "", "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, waveReq(http.MethodGet, tc.target, "", "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s (%q): status=%d want=%d body=%s", tc.name, accept, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.wantSub != "" && !strings.Contains(gotLocal.Body.String(), tc.wantSub) {
				t.Errorf("%s (%q): body missing %q: %s", tc.name, accept, tc.wantSub, gotLocal.Body.String())
			}
			if gotLocal.Code != wantDirect.Code || gotLocal.Body.String() != wantDirect.Body.String() {
				t.Errorf("%s (%q): local vs direct mismatch:\n local(%d): %s\ndirect(%d): %s",
					tc.name, accept, gotLocal.Code, gotLocal.Body.String(), wantDirect.Code, wantDirect.Body.String())
			}
			if gotLocal.Code != wantRelay.Code || gotLocal.Body.String() != wantRelay.Body.String() {
				t.Errorf("%s (%q): local vs relay mismatch:\n local(%d): %s\n relay(%d): %s",
					tc.name, accept, gotLocal.Code, gotLocal.Body.String(), wantRelay.Code, wantRelay.Body.String())
			}
			if gotLocal.Header().Get("Content-Type") != wantDirect.Header().Get("Content-Type") {
				t.Errorf("%s (%q): Content-Type=%q want=%q", tc.name, accept, gotLocal.Header().Get("Content-Type"), wantDirect.Header().Get("Content-Type"))
			}
		}
	}
	localCounter.AssertZero(t, "images differential parity")

	stmts, _ := localFake.snapshot()
	var sawImg, sawOffset, sawAfterKey, sawNullTail bool
	for _, stmt := range stmts {
		if findings := graphread.WriteFindings(stmt); len(findings) != 0 {
			t.Errorf("recorded Cypher flagged by scanner %v:\n%s", findings, stmt)
		}
		sawImg = sawImg || strings.Contains(stmt, "MATCH (img:ContainerImage)")
		sawOffset = sawOffset || (strings.Contains(stmt, "ContainerImageTagObservation") && strings.Contains(stmt, "SKIP $offset"))
		sawAfterKey = sawAfterKey || strings.Contains(stmt, "WHERE t.first_observed_at > $after_at")
		sawNullTail = sawNullTail || strings.Contains(stmt, "WHERE t.first_observed_at IS NULL AND t.uid > $after_uid")
	}
	if !sawImg || !sawOffset || !sawAfterKey || !sawNullTail {
		t.Fatalf("cypher corpus incomplete: img=%v offset=%v afterKey=%v nullTail=%v", sawImg, sawOffset, sawAfterKey, sawNullTail)
	}
}

// TestImagesZeroCoreDefaultTransportAndSpans proves Layers 2-4 zero core-origin
// HTTP (CoreCallCounter == 0, http.DefaultTransport tripwire == 0, screaming
// core == 0, Neo4j "images graph read" spans with 0 PG spans) and flag-OFF
// positive control. Not parallel: swaps http.DefaultTransport.
func TestImagesZeroCoreDefaultTransportAndSpans(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	srv := newImagesTestServer(core.URL, true, true, newImagesTestMux(t, imagesSeededFake()), nil)
	counter := InstallCoreCallCounter(srv)
	spanRec := &RecordingStoreSpans{}
	h := withStoreSpanRecorder(spanRec, srv.Handler(DefaultV0Sunset))

	thQuery := "?repository_id=" + url.QueryEscape(imagesTestRepoID) + "&tag=v1.2.3"
	RunProof(t, h, counter, spanRec, []ProofCase{
		{
			Name: "#231 local read", Kind: ProofRead, WantStatuses: []int{http.StatusOK},
			Requests:  []ProofRequest{{Method: http.MethodGet, Path: imagesListPath, Credential: "valid"}},
			WantSpans: []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}, {System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0}},
		},
		{
			Name: "#232 local read", Kind: ProofRead, WantStatuses: []int{http.StatusOK},
			Requests:  []ProofRequest{{Method: http.MethodGet, Path: imagesTagHistoryPath + thQuery, Credential: "valid"}},
			WantSpans: []StoreSpanExpectation{{System: StoreSystemNeo4j, Operation: StoreOpRead, Min: 1, Max: 1}, {System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 0, Max: 0}},
		},
		{
			Name: "keyless 401 silence", Kind: ProofRead, WantStatuses: []int{http.StatusUnauthorized},
			Requests: []ProofRequest{{Method: http.MethodGet, Path: imagesListPath, Credential: "missing"}},
		},
	})
	for _, sp := range spanRec.Snapshot() {
		if sp.System != StoreSystemNeo4j || sp.Operation != StoreOpRead || sp.Name != imagesSpanName {
			t.Errorf("span = %+v, want neo4j read %q", sp, imagesSpanName)
		}
	}
	for _, target := range []string{"/api/v1/images", imagesListPath + "/", "/api/v1/images/tag-history" + thQuery, imagesTagHistoryPath + "/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
		want := http.StatusOK
		if strings.HasSuffix(target, "/") {
			want = http.StatusNotFound
		}
		if rec.Code != want {
			t.Fatalf("GET %s = %d, want %d", target, rec.Code, want)
		}
	}
	if tripwire.calls.Load() != 0 || coreHits.Load() != 0 {
		t.Fatalf("outbound HTTP detected: DefaultTransport=%d coreHits=%d", tripwire.calls.Load(), coreHits.Load())
	}
	counter.AssertZero(t, "images 4-layer zero core")

	// Positive control: restore transport, flag OFF hits core with 0 graph runs.
	http.DefaultTransport = original
	offFake := imagesSeededFake()
	offH := newImagesTestServer(core.URL, false, true, newImagesTestMux(t, offFake), nil).Handler(DefaultV0Sunset)
	for _, target := range []string{imagesListPath, imagesTagHistoryPath + thQuery} {
		rec := httptest.NewRecorder()
		offH.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
			t.Fatalf("flag OFF %s = %d %q, want core forward", target, rec.Code, rec.Body.String())
		}
	}
	if _, runs := offFake.snapshot(); runs != 0 || coreHits.Load() != 2 {
		t.Fatalf("flag OFF runs=%d coreHits=%d, want 0 and 2", runs, coreHits.Load())
	}
}

// TestImagesErrorsAuthAndFailClosed verifies transient 503 (Retry-After: 2),
// deadline 504, unclassified 500 (no secret leak), auth matrix (401, foreign
// bearer & session cookie relay, 403 deny), and unwired/!graphReady local 503.
func TestImagesErrorsAuthAndFailClosed(t *testing.T) {
	t.Parallel()

	thTarget := imagesTagHistoryPath + "?repository_id=" + url.QueryEscape(imagesTestRepoID) + "&tag=v1.2.3"
	canary := errors.New("bolt://secret-graph:7687 password=hunter2 boom")

	t.Run("graph error classes 503 504 500", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name      string
			runErr    error
			wantCode  int
			wantRetry string
			wantRuns  int
			wantSub   string
		}{
			{"unavailable 503 retried once", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}, http.StatusServiceUnavailable, "2", 2, "graph temporarily unavailable"},
			{"deadline 504", &graphread.ReadError{Sentinel: apilibadmin.ErrGraphReadDeadline, Reason: "deadline"}, http.StatusGatewayTimeout, "", 1, "graph query exceeded its deadline"},
			{"unclassified 500 redacts secrets", canary, http.StatusInternalServerError, "", 1, "read failed"},
		} {
			for _, route := range []struct{ name, target string }{{"#231", imagesListPath}, {"#232", thTarget}} {
				for _, accept := range []string{"", EnvelopeMIME} {
					fake := &imagesGraphFake{runErr: tc.runErr}
					srv := newImagesTestServer("http://core.invalid", true, true, newImagesTestMux(t, fake), nil)
					counter := InstallCoreCallCounter(srv)
					rec := httptest.NewRecorder()
					srv.Handler(DefaultV0Sunset).ServeHTTP(rec, waveReq(http.MethodGet, route.target, "", "Bearer "+skeletonTestKey, accept))
					if rec.Code != tc.wantCode || rec.Header().Get("Retry-After") != tc.wantRetry {
						t.Fatalf("%s %s (%q): status=%d retry=%q, want %d %q; body=%s",
							tc.name, route.name, accept, rec.Code, rec.Header().Get("Retry-After"), tc.wantCode, tc.wantRetry, rec.Body.String())
					}
					if !strings.Contains(rec.Body.String(), tc.wantSub) || strings.Contains(rec.Body.String(), "hunter2") {
						t.Errorf("%s %s (%q): body=%q", tc.name, route.name, accept, rec.Body.String())
					}
					if _, runs := fake.snapshot(); runs != tc.wantRuns {
						t.Errorf("%s %s (%q): runs=%d want=%d", tc.name, route.name, accept, runs, tc.wantRuns)
					}
					counter.AssertZero(t, tc.name+" "+route.name)
				}
			}
		}
	})

	t.Run("auth matrix and fail-closed unready 503", func(t *testing.T) {
		t.Parallel()
		core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
		fake := imagesSeededFake()
		tel := NewTelemetry(nil)
		srv := newImagesTestServer(core.URL, true, true, newImagesTestMux(t, fake), tel)
		h := srv.Handler(DefaultV0Sunset)

		for _, target := range []string{imagesListPath, thTarget} {
			junk := waveReq(http.MethodGet, target, "", "", "")
			junk.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
			for _, req := range []*http.Request{waveReq(http.MethodGet, target, "", "", ""), junk} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
				if rec.Code != http.StatusUnauthorized {
					t.Fatalf("unauthed %s = %d, want 401", target, rec.Code)
				}
			}
		}
		if _, runs := fake.snapshot(); runs != 0 || coreHits.Load() != 0 {
			t.Fatalf("401 touched backends: runs=%d core=%d", runs, coreHits.Load())
		}

		// Foreign bearer and session cookies relay explicitly to core (0 graph runs).
		cookieReq := func(target, name, val string) *http.Request {
			r := waveReq(http.MethodGet, target, "", "", "")
			r.AddCookie(&http.Cookie{Name: name, Value: val})
			return r
		}
		for _, target := range []string{imagesListPath, thTarget} {
			for _, rel := range []*http.Request{
				waveReq(http.MethodGet, target, "", "Bearer foreign-scoped-token", ""),
				cookieReq(target, "eshu_session", "sess_1"),
				cookieReq(target, "__Host-eshu_session", "sess_2"),
			} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, rel)
				if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
					t.Fatalf("relay %s = %d %q, want 200 relay", target, rec.Code, rec.Body.String())
				}
			}
		}
		if _, runs := fake.snapshot(); runs != 0 || coreHits.Load() != 6 {
			t.Fatalf("relay runs=%d core=%d, want 0 and 6", runs, coreHits.Load())
		}
		if got := tel.snapshot().dispatches["images"][viaRelay][outcomeCoreOK]; got != 6 {
			t.Errorf("images relay core_ok = %d, want 6", got)
		}

		// !graphReady fails closed locally with 503 (no Retry-After, 0 core, 0 graph).
		srv.WithWaveComputeReady(WaveLaneImages, false).WithWaveComputeReady(WaveLaneImagesTagHistory, false)
		for _, target := range []string{imagesListPath, thTarget} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, waveReq(http.MethodGet, target, "", "Bearer "+skeletonTestKey, ""))
			if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
				t.Fatalf("!graphReady %s = %d retry=%q, want 503 with no Retry-After", target, rec.Code, rec.Header().Get("Retry-After"))
			}
		}
		if _, runs := fake.snapshot(); runs != 0 || coreHits.Load() != 6 {
			t.Fatalf("!graphReady touched backends: runs=%d core=%d", runs, coreHits.Load())
		}

		// Empty apiKey fails closed 401 with zero core calls.
		emptyH := NewServer(core.URL, "").WithWaveCompute(WaveLaneImages, true).WithWaveCompute(WaveLaneImagesTagHistory, true).Handler(DefaultV0Sunset)
		rec := httptest.NewRecorder()
		emptyH.ServeHTTP(rec, waveReq(http.MethodGet, imagesListPath, "", "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusUnauthorized || coreHits.Load() != 6 {
			t.Fatalf("empty apiKey = %d core=%d, want 401 and no core hit", rec.Code, coreHits.Load())
		}
	})
}
