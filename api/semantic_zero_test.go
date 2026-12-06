// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestSemanticZeroCoreAndTelemetry verifies runtime telemetry and dispatch
// outcomes for both semantic evidence routes (#274 code-hints and #275
// documentation-observations): local execution emits via="native",
// outcome="local_ok", core_latency_ms=0 with zero core contact; denials
// and unready 503s emit zero core calls; foreign bearers and session
// cookies relay explicitly with via="relay".
func TestSemanticZeroCoreAndTelemetry(t *testing.T) {
	t.Parallel()

	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)
	w := &semanticScriptedWorld{}
	lib := newSemanticTestCoreMux(t, w)

	var logBuf bytes.Buffer
	tel := NewTelemetry(slog.New(slog.NewJSONHandler(&logBuf, nil)))
	srv := wireSemanticLocalServer(core.URL, lib, true, true).WithTelemetry(tel)
	counter := InstallCoreCallCounter(srv)
	h := srv.Handler(DefaultV0Sunset)

	localSrv := newLingerServer(t, h)
	defer localSrv.Close()

	targets := []struct {
		v0 string
		v1 string
	}{
		{semanticCodeHintsPath + "?scope_id=scope-1", semanticCodeHintsV1Path + "?scope_id=scope-1"},
		{semanticDocsObsPath + "?scope_id=scope-1", semanticDocsObsV1Path + "?scope_id=scope-1"},
	}

	// 1. Flag ON local serve -> 200 (v0, v1, and HEAD), zero core hits.
	for _, rt := range targets {
		for _, path := range []string{rt.v0, rt.v1} {
			rec := serveSemanticReq(h, path, "Bearer "+skeletonTestKey, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s = %d %q, want 200 local", path, rec.Code, rec.Body.String())
			}
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, localSrv.URL+rt.v0, nil)
		if err != nil {
			t.Fatalf("new HEAD %s: %v", rt.v0, err)
		}
		req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
		resp, err := localSrv.Client().Do(req)
		if err != nil {
			t.Fatalf("HEAD %s: %v", rt.v0, err)
		}
		var headBody bytes.Buffer
		_, _ = headBody.ReadFrom(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || headBody.Len() != 0 {
			t.Fatalf("HEAD %s = %d len=%d, want 200 empty body", rt.v0, resp.StatusCode, headBody.Len())
		}
	}
	counter.AssertZero(t, "semantic native local serve")
	if coreHits.Load() != 0 {
		t.Fatalf("local serve coreHits = %d, want 0", coreHits.Load())
	}

	nativeLines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(nativeLines) != 6 {
		t.Fatalf("native telemetry log lines = %d, want 6", len(nativeLines))
	}
	for _, line := range nativeLines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode log line %q: %v", line, err)
		}
		if entry["family"] != "semantic" || entry["via"] != viaNative || entry["outcome"] != outcomeLocalOK {
			t.Errorf("log entry = %v, want family=semantic via=native outcome=local_ok", entry)
		}
		if ms, ok := entry["core_latency_ms"].(float64); !ok || ms != 0 {
			t.Errorf("log entry core_latency_ms = %v, want 0", entry["core_latency_ms"])
		}
	}

	snap := tel.snapshot()
	if got := snap.dispatches["semantic"][viaNative][outcomeLocalOK]; got != 6 {
		t.Errorf("semantic native local_ok = %d, want 6", got)
	}
	if got := snap.authorizer["semantic"][decisionAllow]; got != 6 {
		t.Errorf("semantic authorizer allow = %d, want 6", got)
	}
	if hist := snap.coreLatencies["semantic"][viaNative]; hist.count != 6 || hist.sum != 0 {
		t.Errorf("semantic native coreLatencies = %+v, want count=6 sum=0", hist)
	}

	// 2. Keyless and junk cookie return 401 with zero core hits and zero DB reads.
	readsBefore := w.factReads.Load()
	for _, rt := range targets {
		for _, bad := range []*http.Request{
			waveReq(http.MethodGet, rt.v0, "", "", ""),
			func() *http.Request {
				r := waveReq(http.MethodGet, rt.v0, "", "", "")
				r.AddCookie(&http.Cookie{Name: "junk", Value: "1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, bad)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthed %s = %d, want 401", rt.v0, rec.Code)
			}
		}
	}
	counter.AssertZero(t, "semantic 401 gates")
	if coreHits.Load() != 0 || w.factReads.Load() != readsBefore {
		t.Fatalf("after 401s coreHits=%d reads=%d->%d, want 0 and unchanged", coreHits.Load(), readsBefore, w.factReads.Load())
	}

	// 3. Foreign bearer and session cookie explicitly relay to core with via="relay".
	logBuf.Reset()
	for _, rt := range targets {
		for _, rel := range []*http.Request{
			waveReq(http.MethodGet, rt.v0, "", "Bearer foreign-scoped-token", ""),
			func() *http.Request {
				r := waveReq(http.MethodGet, rt.v0, "", "", "")
				r.AddCookie(&http.Cookie{Name: "eshu_session", Value: "sess_1"})
				return r
			}(),
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, rel)
			if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` {
				t.Fatalf("relay %s = %d %q, want 200 core relay", rt.v0, rec.Code, rec.Body.String())
			}
		}
	}
	if coreHits.Load() != 4 || counter.Calls() != 4 {
		t.Fatalf("relay coreHits=%d counter=%d, want 4/4", coreHits.Load(), counter.Calls())
	}
	relayLines := strings.Split(strings.TrimSpace(logBuf.String()), "\n")
	if len(relayLines) != 4 {
		t.Fatalf("relay telemetry log lines = %d, want 4", len(relayLines))
	}
	for _, line := range relayLines {
		var entry map[string]any
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			t.Fatalf("decode relay log line %q: %v", line, err)
		}
		if entry["family"] != "semantic" || entry["via"] != viaRelay || entry["outcome"] != outcomeCoreOK {
			t.Errorf("relay log entry = %v, want family=semantic via=relay outcome=core_ok", entry)
		}
	}
	afterRelay := tel.snapshot()
	if got := afterRelay.dispatches["semantic"][viaRelay][outcomeCoreOK]; got != 4 {
		t.Errorf("semantic relay core_ok = %d, want 4", got)
	}
	if got := afterRelay.authorizer["semantic"][decisionAllow]; got != 6 {
		t.Errorf("semantic authorizer allow after relay = %d, want 6", got)
	}

	// 4. Local family authorizer deny (403) and unready seam (503) record telemetry cleanly.
	denyTel := NewTelemetry(nil)
	denySrv := wireSemanticLocalServer(core.URL, lib, true, true).WithTelemetry(denyTel)
	denyRec := httptest.NewRecorder()
	denySrv.serveWaveComputeLocalAs(denyRec, waveReq(http.MethodGet, targets[0].v0, "", "Bearer "+skeletonTestKey, ""), false,
		mustWaveComputeLaneIndex(WaveLaneSemanticCodeHints), authorizeW8bNarrowSharedKey, w8bNarrowFamilyDenyMessage)
	if denyRec.Code != http.StatusForbidden {
		t.Fatalf("deny = %d, want 403", denyRec.Code)
	}
	denySnap := denyTel.snapshot()
	if denySnap.authorizer["semantic"][decisionDeny] != 1 || denySnap.dispatches["semantic"][viaNative][outcomeDenied] != 1 {
		t.Errorf("deny telemetry = %+v, want deny=1 outcomeDenied=1", denySnap)
	}

	unreadyTel := NewTelemetry(nil)
	unreadyH := wireSemanticLocalServer(core.URL, lib, true, false).WithTelemetry(unreadyTel).Handler(DefaultV0Sunset)
	if uRec := serveSemanticReq(unreadyH, targets[1].v0, "Bearer "+skeletonTestKey, ""); uRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("unready = %d, want 503", uRec.Code)
	}
	unreadySnap := unreadyTel.snapshot()
	if unreadySnap.dispatches["semantic"][viaNative][outcomeLocal503] != 1 || unreadySnap.authorizer["semantic"][decisionAllow] != 1 {
		t.Errorf("unready telemetry = %+v, want local_503=1 allow=1", unreadySnap)
	}
}

// TestSemanticProofRead is the runtime P-READ proof for both semantic
// routes (#274 and #275) through RunProof over the production "findings
// read" span connector, plus DefaultTransport zero-egress, 400/404 span
// silence, and a flag-OFF positive control on the same CoreCallCounter.
// Not parallel: swaps http.DefaultTransport.
func TestSemanticProofRead(t *testing.T) {
	tripwire := &defaultTransportTripwire{}
	original := http.DefaultTransport
	http.DefaultTransport = tripwire
	t.Cleanup(func() { http.DefaultTransport = original })

	w := &semanticScriptedWorld{}
	lib := newSemanticTestCoreMux(t, w)
	core, coreHits := newTripwireCore(t, http.StatusOK, `{"relayed":true}`)

	srv := wireSemanticLocalServer(core.URL, lib, true, true)
	counter := InstallCoreCallCounter(srv)
	rec := &RecordingStoreSpans{}
	handler := withStoreSpanRecorder(rec, srv.Handler(DefaultV0Sunset))

	var cases []ProofCase
	for _, target := range []string{
		semanticCodeHintsPath + "?scope_id=scope-1",
		semanticCodeHintsV1Path + "?scope_id=scope-1",
		semanticDocsObsPath + "?scope_id=scope-1",
		semanticDocsObsV1Path + "?scope_id=scope-1",
	} {
		cases = append(cases,
			ProofCase{
				Name:         target + " local success",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: target, Credential: "valid"}},
				WantStatuses: []int{http.StatusOK},
				WantSpans:    []StoreSpanExpectation{{System: StoreSystemPostgreSQL, Operation: StoreOpRead, Min: 1, Max: 2}},
			},
			ProofCase{
				Name:         target + " credential-less silence",
				Kind:         ProofRead,
				Requests:     []ProofRequest{{Method: http.MethodGet, Path: target, Credential: "missing"}},
				WantStatuses: []int{http.StatusUnauthorized},
			},
		)
	}
	RunProof(t, handler, counter, rec, cases)

	for _, span := range rec.Snapshot() {
		if span.System != StoreSystemPostgreSQL || span.Operation != StoreOpRead || span.Name != "findings read" {
			t.Errorf("span %+v, want only postgresql/read findings read", span)
		}
	}
	if w.factReads.Load() == 0 {
		t.Fatal("expected local scripted DB reads, got 0")
	}

	// Validation 400 and trailing-slash 404 emit zero store spans.
	silentRec := &storespans.RecordingStoreSpans{}
	silentHandler := withStoreSpanRecorder(silentRec, srv.Handler(DefaultV0Sunset))
	for _, tc := range []struct {
		target string
		status int
	}{
		{semanticCodeHintsPath + "?limit=5", http.StatusBadRequest},
		{semanticCodeHintsPath + "/", http.StatusNotFound},
		{semanticDocsObsPath + "?limit=5", http.StatusBadRequest},
		{semanticDocsObsPath + "/", http.StatusNotFound},
	} {
		resp := serveSemanticReq(silentHandler, tc.target, "Bearer "+skeletonTestKey, "")
		if resp.Code != tc.status {
			t.Fatalf("%s = %d, want %d", tc.target, resp.Code, tc.status)
		}
	}
	if len(silentRec.Snapshot()) != 0 {
		t.Fatalf("400/404 emitted %d spans (%+v), want 0", len(silentRec.Snapshot()), silentRec.Snapshot())
	}
	if tripwire.calls.Load() != 0 || coreHits.Load() != 0 {
		t.Fatalf("DefaultTransport=%d coreHits=%d, want 0/0", tripwire.calls.Load(), coreHits.Load())
	}

	// Positive control: restore DefaultTransport and verify flag OFF relays to core.
	http.DefaultTransport = original
	offSrv := wireSemanticLocalServer(core.URL, lib, false, true)
	offCounter := InstallCoreCallCounter(offSrv)
	offHandler := offSrv.Handler(DefaultV0Sunset)
	readsBefore := w.factReads.Load()
	for _, target := range []string{
		semanticCodeHintsPath + "?scope_id=scope-1",
		semanticDocsObsPath + "?scope_id=scope-1",
	} {
		resp := serveSemanticReq(offHandler, target, "Bearer "+skeletonTestKey, "")
		if resp.Code != http.StatusOK || resp.Body.String() != `{"relayed":true}` {
			t.Fatalf("positive control flag OFF %s = %d %q, want 200 core relay", target, resp.Code, resp.Body.String())
		}
	}
	if offCounter.Calls() != 2 || coreHits.Load() != 2 || w.factReads.Load() != readsBefore {
		t.Fatalf("positive control offCounter=%d coreHits=%d reads=%d->%d, want 2/2/unchanged",
			offCounter.Calls(), coreHits.Load(), readsBefore, w.factReads.Load())
	}
}
