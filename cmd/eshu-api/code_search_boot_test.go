// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/codecontentread"
)

// searchCountingSource is a counting codeStoresSource.
type searchCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *searchCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeSearch runs one shared-key search POST through srv.
func bootServeSearch(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/search", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeSearchComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the stores
// source is never called (and the ranker never evaluated), and
// the call forwards to core.
func TestApplyCodeSearchComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeSearchComputeEnvVar: ""}}
	src := &searchCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSearchCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeSearchComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeSearch(srv, `{"query":"wire"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeSearchComputeWithMissingStoresServesLocal503 pins
// the half-configured lane: ON with a missing piece boots, logs
// one error naming the pieces, and answers the dest local 503
// without forwarding. A nil content pool never mounts (core's
// reader answers nil for it), so the handler slot stays empty.
func TestApplyCodeSearchComputeWithMissingStoresServesLocal503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeSearchComputeEnvVar: "1"}}
	src := &searchCountingSource{stores: &codeStores{}, missing: []string{"content pool (" + codecontentread.DSNEnv + ")"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeSearchCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON missing called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "content pool") {
		t.Errorf("ON missing logged %q, want the missing piece named", logs.String())
	}
	rec := bootServeSearch(srv, `{"query":"wire"}`)
	if rec.Code != http.StatusServiceUnavailable || hits != 0 {
		t.Errorf("ON missing = %d %q (core hits %d), want the local 503 with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeSearchComputeRefusesInvalidStores pins the boot
// refusal: a source error fails the boot with the lane named.
func TestApplyCodeSearchComputeRefusesInvalidStores(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeSearchComputeEnvVar: "true"}}
	src := &searchCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeSearchCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code search compute") {
		t.Fatalf("ON error = %v, want the lane-named refusal", err)
	}
}

// TestCodeSearchLaneHandlerNilContentNeverMounts pins the
// search-critical posture: nil stores and nil content pools
// return nil (the dest local 503), never a mount.
func TestCodeSearchLaneHandlerNilContentNeverMounts(t *testing.T) {
	t.Parallel()

	if h := codeSearchLaneHandler(nil, nil); h != nil {
		t.Error("nil stores: handler must be nil")
	}
	if h := codeSearchLaneHandler(&codeStores{}, nil); h != nil {
		t.Error("nil content pool: handler must be nil")
	}
}
