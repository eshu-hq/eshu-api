// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// divFindingsStubSource is a scripted codeStoresSource: calls counts
// resolutions so the OFF leg proves the source is never touched.
type divFindingsStubSource struct {
	calls   atomic.Int32
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
}

func (s *divFindingsStubSource) source() (http.Handler, *codeStores, []string, error) {
	s.calls.Add(1)
	return s.handler, s.stores, s.missing, s.err
}

// bootServeDivergenceFindings runs one shared-key findings POST through srv.
func bootServeDivergenceFindings(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/findings", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeDivergenceFindingsComputeOffReadsOnlyTheFlag pins the
// dark default for #380: with the flag off only the flag is read,
// the stores source is never called, and the call forwards to
// core. The investigate flag being on must not enable this lane.
func TestApplyCodeDivergenceFindingsComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{
		api.CodeDivergenceFindingsComputeEnvVar:    "",
		api.CodeDivergenceInvestigateComputeEnvVar: "true",
	}}
	src := &divFindingsStubSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeDivergenceFindingsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeDivergenceFindingsComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeDivergenceFindings(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeDivergenceFindingsComputeOnDegradedServesCore503
// pins the store-free lane: ON over empty stores boots and answers
// core's own staying content-unavailable 503 locally, without
// forwarding.
func TestApplyCodeDivergenceFindingsComputeOnDegradedServesCore503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	src := &divFindingsStubSource{handler: http.NewServeMux(), stores: &codeStores{}}
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceFindingsComputeEnvVar: "true"}}
	srv := api.NewServer(core.URL, "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceFindingsCompute(srv, env.get, src.source, log); err != nil {
		t.Fatalf("ON = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON: source calls = %d, want 1", src.calls.Load())
	}
	rec := bootServeDivergenceFindings(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "divergence findings content index is unavailable") || hits != 0 {
		t.Errorf("degraded = %d %q core hits %d, want core's staying 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
	if !strings.Contains(buf.String(), "code-divergence findings compute lane wired") {
		t.Errorf("ON logs lack the wired line:\n%s", buf.String())
	}
}

// TestApplyCodeDivergenceFindingsComputeWithMissingPieceLogs pins
// the half-configured lane: ON with a missing piece still boots
// and serves locally, and the boot names the missing piece.
func TestApplyCodeDivergenceFindingsComputeWithMissingPieceLogs(t *testing.T) {
	t.Parallel()

	src := &divFindingsStubSource{handler: http.NewServeMux(), stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceFindingsComputeEnvVar: "1"}}
	srv := api.NewServer("http://core.invalid", "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceFindingsCompute(srv, env.get, src.source, log); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if !strings.Contains(buf.String(), "code stores graph (verify)") {
		t.Errorf("ON missing logs lack the missing piece:\n%s", buf.String())
	}
	rec := bootServeDivergenceFindings(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("missing = %d %q, want the permanent local 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeDivergenceFindingsComputeSourceErrorRefusesBoot pins
// the refusal: a stores build error names the flag and refuses the
// boot.
func TestApplyCodeDivergenceFindingsComputeSourceErrorRefusesBoot(t *testing.T) {
	t.Parallel()

	src := &divFindingsStubSource{err: errors.New("stores seam refused")}
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceFindingsComputeEnvVar: "true"}}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeDivergenceFindingsCompute(srv, env.get, src.source, nil)
	if err == nil || !strings.Contains(err.Error(), api.CodeDivergenceFindingsComputeEnvVar) {
		t.Fatalf("ON error = %v, want a refusal naming the flag", err)
	}
}

// TestApplyCodeDivergenceFindingsComputeNoStoresServesLocal503 pins
// the source-returned-none lane: ON with stores the source did not
// return still boots, logs one error naming the missing piece, and
// answers the permanent local 503 without forwarding.
func TestApplyCodeDivergenceFindingsComputeNoStoresServesLocal503(t *testing.T) {
	t.Parallel()

	src := &divFindingsStubSource{handler: http.NewServeMux()}
	env := &recordingEnv{vars: map[string]string{api.CodeDivergenceFindingsComputeEnvVar: "true"}}
	srv := api.NewServer("http://core.invalid", "key")
	log, buf := bootLog()
	if err := applyCodeDivergenceFindingsCompute(srv, env.get, src.source, log); err != nil {
		t.Fatalf("ON none = %v, want a boot", err)
	}
	if !strings.Contains(buf.String(), "source returned none") {
		t.Errorf("ON none logs lack the missing piece:\n%s", buf.String())
	}
	rec := bootServeDivergenceFindings(srv, `{"repo_id":"repository:r1","kind":"exact"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "" {
		t.Errorf("none = %d %q, want the permanent local 503", rec.Code, rec.Body.String())
	}
}

// TestBuildCodeDivergenceFindingsHandlerMountsTheRoute pins the
// mount shape: the lane handler answers the findings route (nil
// graph degrades the graph tracks; nil content stays the 503) and
// a nil stores builds nothing.
func TestBuildCodeDivergenceFindingsHandlerMountsTheRoute(t *testing.T) {
	t.Parallel()

	handler, err := buildCodeDivergenceFindingsHandler(&codeStores{})
	if err != nil || handler == nil {
		t.Fatalf("build = (%v, %v), want the mounted lane", handler, err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/divergence/findings", strings.NewReader(`{"repo_id":"repository:r1","kind":"exact"}`))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "divergence findings content index is unavailable") {
		t.Errorf("nil content = %d %q, want core's staying 503", rec.Code, rec.Body.String())
	}
	if none, err := buildCodeDivergenceFindingsHandler(nil); err != nil || none != nil {
		t.Errorf("nil stores = (%v, %v), want nothing built", none, err)
	}
}
