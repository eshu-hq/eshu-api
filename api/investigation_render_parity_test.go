// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const (
	investigationRenderPath      = "/api/v0/investigation/packet/render"
	investigationRenderV1Path    = "/api/v1/investigation/packet/render"
	investigationRenderMaxBytes  = 1 << 20
	investigationRenderCorrIDKey = "investigation-render-parity-corr"
)

var investigationRenderParitySkipHeaders = map[string]bool{
	"Date":           true,
	"Content-Length": true,
}

func investigationRenderMux(t testing.TB) http.Handler {
	t.Helper()
	mux := http.NewServeMux()
	if err := coreserve.MountInvestigationPacketRender(mux); err != nil {
		t.Fatalf("MountInvestigationPacketRender: %v", err)
	}
	return mux
}

func investigationRenderSampleBody(t testing.TB, format string) string {
	t.Helper()
	payload := map[string]any{
		"packet": map[string]any{
			"schema":    "eshu.investigation_evidence_packet.v1",
			"packet_id": "pkt-parity-1",
			"identity": map[string]any{
				"family":  "supply_chain_impact",
				"subject": map[string]string{"finding_id": "F-42"},
				"basis":   "deterministic",
			},
			"truth": map[string]any{
				"level": "exact",
				"basis": "authoritative_graph",
				"freshness": map[string]any{
					"state": "fresh",
				},
			},
		},
	}
	if format != "" {
		payload["format"] = format
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal investigation render payload: %v", err)
	}
	return string(raw)
}

func investigationRenderReq(target, body, auth, accept string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set(correlationHeader, investigationRenderCorrIDKey)
	return req
}

func assertInvestigationRenderParity(t *testing.T, name string, got, want *httptest.ResponseRecorder) {
	t.Helper()
	if got.Code != want.Code {
		t.Errorf("%s: status = %d, want %d", name, got.Code, want.Code)
	}
	if got.Body.String() != want.Body.String() {
		t.Errorf("%s: body differs\ngot  (%d): %q\nwant (%d): %q", name, got.Code, got.Body.String(), want.Code, want.Body.String())
	}
	seen := map[string]bool{}
	for _, h := range []http.Header{got.Header(), want.Header()} {
		for key := range h {
			if seen[key] || investigationRenderParitySkipHeaders[key] {
				continue
			}
			seen[key] = true
			if gotV, wantV := got.Header().Values(key), want.Header().Values(key); !slices.Equal(gotV, wantV) {
				t.Errorf("%s: header %s = %q, want %q", name, key, gotV, wantV)
			}
		}
	}
}

func TestInvestigationPacketRenderDifferentialParity(t *testing.T) {
	t.Parallel()

	localMux := investigationRenderMux(t)
	directMux := investigationRenderMux(t)
	relayCore := newLingerServer(t, investigationRenderMux(t))
	t.Cleanup(relayCore.Close)

	localSrv := NewServer(relayCore.URL, skeletonTestKey).
		WithInvestigationPacketRenderCompute(true).
		WithInvestigationPacketRenderHandler(localMux).
		WithInvestigationPacketRenderReady(true)
	localCounter := InstallCoreCallCounter(localSrv)
	localHandler := localSrv.Handler(DefaultV0Sunset)

	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(localSrv.instrumented(viaNative, directMux)), DefaultV0Sunset)

	offHandler := NewServer(relayCore.URL, skeletonTestKey).
		WithInvestigationPacketRenderCompute(false).
		Handler(DefaultV0Sunset)

	oversizeBody := `{"packet":{"packet_id":"` + strings.Repeat("x", investigationRenderMaxBytes+32) + `"}}`
	cases := []struct {
		name, target, body, wantCT string
		wantCode                   int
	}{
		{"default json", investigationRenderPath, investigationRenderSampleBody(t, ""), "application/json; charset=utf-8", http.StatusOK},
		{"explicit json", investigationRenderPath, investigationRenderSampleBody(t, "json"), "application/json; charset=utf-8", http.StatusOK},
		{"canonical md", investigationRenderPath, investigationRenderSampleBody(t, "md"), "text/markdown; charset=utf-8", http.StatusOK},
		{"trimmed uppercase md", investigationRenderPath, investigationRenderSampleBody(t, " MD "), "text/markdown; charset=utf-8", http.StatusOK},
		{"markdown alias", investigationRenderPath, investigationRenderSampleBody(t, "markdown"), "text/markdown; charset=utf-8", http.StatusOK},
		{"html", investigationRenderPath, investigationRenderSampleBody(t, "html"), "text/html; charset=utf-8", http.StatusOK},
		{"v1 alias json", investigationRenderV1Path, investigationRenderSampleBody(t, "json"), "application/json; charset=utf-8", http.StatusOK},
		{"v1 alias md", investigationRenderV1Path, investigationRenderSampleBody(t, "md"), "text/markdown; charset=utf-8", http.StatusOK},
		{"v1 alias markdown", investigationRenderV1Path, investigationRenderSampleBody(t, "markdown"), "text/markdown; charset=utf-8", http.StatusOK},
		{"v1 alias html", investigationRenderV1Path, investigationRenderSampleBody(t, "html"), "text/html; charset=utf-8", http.StatusOK},
		{"trailing slash 404", investigationRenderPath + "/", investigationRenderSampleBody(t, "json"), "text/plain; charset=utf-8", http.StatusNotFound},
		{"v1 trailing slash 404", investigationRenderV1Path + "/", investigationRenderSampleBody(t, "json"), "text/plain; charset=utf-8", http.StatusNotFound},
		{"400 empty body", investigationRenderPath, ``, "", http.StatusBadRequest},
		{"400 malformed json", investigationRenderPath, `{`, "", http.StatusBadRequest},
		{"400 unknown field", investigationRenderPath, `{"packet":{"packet_id":"pkt-1"},"extra":true}`, "", http.StatusBadRequest},
		{"400 trailing json", investigationRenderPath, `{"packet":{"packet_id":"pkt-1"}}{}`, "", http.StatusBadRequest},
		{"400 missing packet_id", investigationRenderPath, `{"packet":{"schema":"eshu.investigation_evidence_packet.v1"}}`, "", http.StatusBadRequest},
		{"400 invalid format", investigationRenderPath, investigationRenderSampleBody(t, "yaml"), "", http.StatusBadRequest},
		{"413 oversize body", investigationRenderPath, oversizeBody, "", http.StatusRequestEntityTooLarge},
	}

	for _, tc := range cases {
		for _, accept := range []string{"", EnvelopeMIME} {
			label := tc.name + " accept=" + accept
			gotLocal := httptest.NewRecorder()
			wantDirect := httptest.NewRecorder()
			wantRelay := httptest.NewRecorder()

			localHandler.ServeHTTP(gotLocal, investigationRenderReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			standalone.ServeHTTP(wantDirect, investigationRenderReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))
			offHandler.ServeHTTP(wantRelay, investigationRenderReq(tc.target, tc.body, "Bearer "+skeletonTestKey, accept))

			if gotLocal.Code != tc.wantCode {
				t.Errorf("%s: status = %d, want %d; body=%q", label, gotLocal.Code, tc.wantCode, gotLocal.Body.String())
			}
			if tc.wantCT != "" && gotLocal.Header().Get("Content-Type") != tc.wantCT {
				t.Errorf("%s: Content-Type = %q, want %q", label, gotLocal.Header().Get("Content-Type"), tc.wantCT)
			}
			assertInvestigationRenderParity(t, label+" vs direct", gotLocal, wantDirect)
			assertInvestigationRenderParity(t, label+" vs relay", gotLocal, wantRelay)

			if strings.HasPrefix(tc.target, "/api/v1/") && gotLocal.Header().Get("Deprecation") != "" {
				t.Errorf("%s: v1 response unexpectedly carried Deprecation=%q", label, gotLocal.Header().Get("Deprecation"))
			}
			if strings.HasPrefix(tc.target, "/api/v0/") && gotLocal.Header().Get("Deprecation") == "" {
				t.Errorf("%s: v0 response missing Deprecation header", label)
			}
		}
	}
	localCounter.AssertZero(t, "investigation packet render differential parity")
}

// TestInvestigationPacketRenderZeroEgressTripwire proves the flag-ON local
// render path and local 401 rejections make zero outbound HTTP calls on both
// srv's core client and http.DefaultTransport.
// Not parallel: swaps http.DefaultTransport.
func TestInvestigationPacketRenderZeroEgressTripwire(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	srv := NewServer("http://core.invalid", skeletonTestKey).
		WithInvestigationPacketRenderCompute(true).
		WithInvestigationPacketRenderHandler(investigationRenderMux(t)).
		WithInvestigationPacketRenderReady(true)
	counter := InstallCoreCallCounter(srv)
	handler := srv.Handler(DefaultV0Sunset)

	for _, format := range []string{"json", "markdown", "html"} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, investigationRenderReq(investigationRenderPath, investigationRenderSampleBody(t, format), "Bearer "+skeletonTestKey, ""))
		if rec.Code != http.StatusOK {
			t.Fatalf("format=%s status = %d, want 200; body=%q", format, rec.Code, rec.Body.String())
		}
	}

	unauthRec := httptest.NewRecorder()
	handler.ServeHTTP(unauthRec, investigationRenderReq(investigationRenderPath, investigationRenderSampleBody(t, "json"), "", ""))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("keyless status = %d, want 401", unauthRec.Code)
	}

	counter.AssertZero(t, "investigation packet render zero egress")
	if got := tripwire.calls.Load(); got != 0 {
		t.Fatalf("http.DefaultTransport calls = %d, want 0", got)
	}
}

// TestInvestigationPacketRenderAuthMatrix proves keyless/junk-cookie 401,
// authorizer deny 403, unready fail-closed 503, explicit core relay on foreign
// bearer and browser session cookies, and flag-OFF core forward.
func TestInvestigationPacketRenderAuthMatrix(t *testing.T) {
	t.Parallel()

	relayCore, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	srv := NewServer(relayCore.URL, skeletonTestKey).
		WithInvestigationPacketRenderCompute(true).
		WithInvestigationPacketRenderHandler(investigationRenderMux(t)).
		WithInvestigationPacketRenderReady(true)
	handler := srv.Handler(DefaultV0Sunset)
	body := investigationRenderSampleBody(t, "markdown")

	// 1. Shared-key local render makes zero core calls.
	okRec := httptest.NewRecorder()
	handler.ServeHTTP(okRec, investigationRenderReq(investigationRenderPath, body, "Bearer "+skeletonTestKey, ""))
	if okRec.Code != http.StatusOK || !strings.Contains(okRec.Body.String(), "pkt-parity-1") || coreHits.Load() != 0 {
		t.Fatalf("shared-key ON = %d %q coreHits=%d, want 200 local and 0 core", okRec.Code, okRec.Body.String(), coreHits.Load())
	}

	// 2. Keyless and junk-cookie callers get local 401 with zero core contact.
	junkReq := investigationRenderReq(investigationRenderPath, body, "", "")
	junkReq.Header.Set("Cookie", "junk=1")
	for _, req := range []*http.Request{
		investigationRenderReq(investigationRenderPath, body, "", ""),
		junkReq,
	} {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("keyless/junk status = %d, want 401", rec.Code)
		}
	}
	if coreHits.Load() != 0 {
		t.Fatalf("401 touched core: hits=%d", coreHits.Load())
	}

	// 3. Authorizer deny branch returns 403 without touching core.
	denyRec := httptest.NewRecorder()
	idx := mustWaveComputeLaneIndex(WaveLaneInvestigationPacketRender)
	srv.serveWaveComputeLocalAs(denyRec, investigationRenderReq(investigationRenderPath, body, "Bearer "+skeletonTestKey, ""), false, idx, authorizeLeafBSharedKey, leafbFamilyDenyMessage)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("deny status = %d, want 403", denyRec.Code)
	}

	// 4. Unready lane fails closed with local 503 and zero core contact.
	srv.WithInvestigationPacketRenderReady(false)
	unreadyRec := httptest.NewRecorder()
	handler.ServeHTTP(unreadyRec, investigationRenderReq(investigationRenderPath, body, "Bearer "+skeletonTestKey, ""))
	if unreadyRec.Code != http.StatusServiceUnavailable || !strings.Contains(unreadyRec.Body.String(), `"reason":"unconfigured"`) || coreHits.Load() != 0 {
		t.Fatalf("unready = %d %q coreHits=%d, want 503 unconfigured and 0 core", unreadyRec.Code, unreadyRec.Body.String(), coreHits.Load())
	}
	srv.WithInvestigationPacketRenderReady(true)

	// 5. Foreign bearer and session cookies relay explicitly to core.
	foreignRec := httptest.NewRecorder()
	handler.ServeHTTP(foreignRec, investigationRenderReq(investigationRenderPath, body, "Bearer foreign-scoped-token", ""))
	if foreignRec.Code != http.StatusOK || foreignRec.Body.String() != `{"relayed":true}` {
		t.Fatalf("foreign bearer = %d %q, want 200 core relay", foreignRec.Code, foreignRec.Body.String())
	}
	for _, cookieName := range []string{"eshu_session", "__Host-eshu_session"} {
		cReq := investigationRenderReq(investigationRenderPath, body, "", "")
		cReq.AddCookie(&http.Cookie{Name: cookieName, Value: "sess-val"})
		cRec := httptest.NewRecorder()
		handler.ServeHTTP(cRec, cReq)
		if cRec.Code != http.StatusOK || cRec.Body.String() != `{"relayed":true}` {
			t.Fatalf("cookie %s = %d %q, want 200 core relay", cookieName, cRec.Code, cRec.Body.String())
		}
	}
	if coreHits.Load() != 3 {
		t.Fatalf("coreHits after foreign bearer + 2 session cookies = %d, want 3", coreHits.Load())
	}

	// 6. Flag OFF forwards shared-key callers to core unchanged.
	srv.WithInvestigationPacketRenderCompute(false)
	offRec := httptest.NewRecorder()
	handler.ServeHTTP(offRec, investigationRenderReq(investigationRenderPath, body, "Bearer "+skeletonTestKey, ""))
	if offRec.Code != http.StatusOK || offRec.Body.String() != `{"relayed":true}` || coreHits.Load() != 4 {
		t.Fatalf("flag OFF = %d %q coreHits=%d, want 200 core forward (4 hits)", offRec.Code, offRec.Body.String(), coreHits.Load())
	}
}

// BenchmarkInvestigationPacketRenderLocal measures local flag-ON packet
// rendering across json, markdown, and html alongside flag-OFF loopback relay.
func BenchmarkInvestigationPacketRenderLocal(b *testing.B) {
	localMux := investigationRenderMux(b)
	relayCore := httptest.NewServer(investigationRenderMux(b))
	b.Cleanup(relayCore.Close)

	localHandler := NewServer(relayCore.URL, skeletonTestKey).
		WithInvestigationPacketRenderCompute(true).
		WithInvestigationPacketRenderHandler(localMux).
		WithInvestigationPacketRenderReady(true).
		Handler(DefaultV0Sunset)
	relayHandler := NewServer(relayCore.URL, skeletonTestKey).
		WithInvestigationPacketRenderCompute(false).
		Handler(DefaultV0Sunset)

	for _, tc := range []struct {
		name    string
		format  string
		handler http.Handler
	}{
		{"local_json", "json", localHandler},
		{"local_markdown", "markdown", localHandler},
		{"local_html", "html", localHandler},
		{"relay_json", "json", relayHandler},
	} {
		body := investigationRenderSampleBody(b, tc.format)
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				rec := httptest.NewRecorder()
				tc.handler.ServeHTTP(rec, investigationRenderReq(investigationRenderPath, body, "Bearer "+skeletonTestKey, ""))
				if rec.Code != http.StatusOK {
					b.Fatalf("%s status = %d, want 200", tc.name, rec.Code)
				}
			}
		})
	}
}
