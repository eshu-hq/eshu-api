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
)

// relationshipsCountingSource is a counting codeStoresSource.
type relationshipsCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *relationshipsCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeRelationships runs one shared-key relationships POST
// through srv.
func bootServeRelationships(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeRelationshipsComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core.
func TestApplyCodeRelationshipsComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipsComputeEnvVar: ""}}
	src := &relationshipsCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeRelationshipsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeRelationshipsComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeRelationships(srv, `{"entity_id":"e1"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeRelationshipsComputeWithMissingStoresServesLocally
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers locally without
// forwarding. The lane still mounts over the degraded stores —
// the mount is nil-safe — so the answer is core's own
// store-unavailable shape (exact code owned by the api tests),
// never a forward.
func TestApplyCodeRelationshipsComputeWithMissingStoresServesLocally(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipsComputeEnvVar: "1"}}
	src := &relationshipsCountingSource{stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeRelationshipsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON missing called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code stores graph (verify)") {
		t.Errorf("ON missing logged %q, want the missing piece named", logs.String())
	}
	rec := bootServeRelationships(srv, `{"entity_id":"e1"}`)
	if hits != 0 || rec.Code == http.StatusOK {
		t.Errorf("ON missing = %d %q (core hits %d), want a local non-2xx with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeRelationshipsComputeRefusesInvalidStores pins the
// boot refusal: a source error fails the boot with the lane
// named.
func TestApplyCodeRelationshipsComputeRefusesInvalidStores(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipsComputeEnvVar: "true"}}
	src := &relationshipsCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeRelationshipsCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code relationships compute") {
		t.Fatalf("ON error = %v, want the lane-named refusal", err)
	}
}

// TestCodeRelationshipsLaneHandlerNilStoresMounts pins the
// always-non-nil builder contract: even over nil stores the lane
// builds a handler (GraphBackend empty, ContentRelationships the
// production builder), so flag-ON answers core's own
// store-unavailable 503, never the dest local 503 and never a
// forward.
func TestCodeRelationshipsLaneHandlerNilStoresMounts(t *testing.T) {
	t.Parallel()

	if handler := codeRelationshipsLaneHandler(nil); handler == nil {
		t.Fatalf("nil stores built no handler, want the store-unavailable mount")
	}
	if handler := codeRelationshipsLaneHandler(&codeStores{}); handler == nil {
		t.Fatalf("empty stores built no handler, want the store-unavailable mount")
	}
}
