// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCodeFlowCfgSummaryWriterDefaultsImplicit200 pins the implicit-200
// leg: a library that Writes without WriteHeader answers 200 through
// the lane and files local_ok, exactly like net/http.
func TestCodeFlowCfgSummaryWriterDefaultsImplicit200(t *testing.T) {
	t.Parallel()

	bare := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := w.Write([]byte(`{"functions":[]}`)); err != nil {
			t.Errorf("write: %v", err)
		}
	})
	tel := NewTelemetry(nil)
	srv, _, core, _ := codeFlowCfgServer(t, bare, tel)
	rec := serveCodeFlowCfg(srv.Handler(DefaultV0Sunset), codeFlowCfgSummaryPath, codeFlowCfgCanonicalBody, "")
	if rec.Code != http.StatusOK || rec.Body.String() != `{"functions":[]}` {
		t.Fatalf("implicit write = %d %q, want the 200 passthrough", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "" {
		t.Errorf("Retry-After = %q, want empty on a 200", got)
	}
	// The 200 above comes from the recorder, not the writer: pin the
	// default itself, plus that an explicit status survives a Write.
	direct := httptest.NewRecorder()
	bareDefault := &codeFlowCfgSummaryStatusWriter{ResponseWriter: direct}
	if _, err := bareDefault.Write([]byte("x")); err != nil {
		t.Fatalf("direct write: %v", err)
	}
	if bareDefault.status != http.StatusOK {
		t.Errorf("default status = %d, want the implicit 200", bareDefault.status)
	}
	explicit := httptest.NewRecorder()
	explicitWriter := &codeFlowCfgSummaryStatusWriter{ResponseWriter: explicit}
	explicitWriter.WriteHeader(http.StatusCreated)
	if _, err := explicitWriter.Write([]byte("x")); err != nil {
		t.Fatalf("explicit write: %v", err)
	}
	if explicitWriter.status != http.StatusCreated || explicit.Code != http.StatusCreated {
		t.Errorf("explicit status = %d recorder = %d, want the 201 kept", explicitWriter.status, explicit.Code)
	}
	snap := tel.snapshot()
	if got := snap.dispatches["code_flow"][viaNative][outcomeLocalOK]; got != 1 {
		t.Errorf("code_flow native local_ok = %d, want 1", got)
	}
	if core.hits != 0 {
		t.Errorf("core hits = %d, want 0", core.hits)
	}
}

// TestCodeFlowCfgSummaryWriterExposesUnderlying pins Unwrap: the
// status writer exposes the client writer to
// http.ResponseController, so a Flush reaches the recorder.
func TestCodeFlowCfgSummaryWriterExposesUnderlying(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	sw := &codeFlowCfgSummaryStatusWriter{ResponseWriter: rec}
	if sw.Unwrap() != http.ResponseWriter(rec) {
		t.Fatal("Unwrap must expose the client writer")
	}
	if err := http.NewResponseController(sw).Flush(); err != nil {
		t.Fatalf("Flush through the wrapper: %v", err)
	}
	if !rec.Flushed {
		t.Error("Flush did not reach the underlying recorder")
	}
}
