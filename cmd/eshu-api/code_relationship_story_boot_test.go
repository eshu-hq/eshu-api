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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// relationshipStoryCountingSource is a counting codeStoresSource.
type relationshipStoryCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   atomic.Int32
}

func (c *relationshipStoryCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls.Add(1)
	return c.handler, c.stores, c.missing, c.err
}

// bootServeRelationshipStory runs one shared-key relationship-story
// POST through srv.
func bootServeRelationshipStory(srv *api.Server, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships/story", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeRelationshipStoryComputeOffReadsOnlyTheFlag pins the
// dark default: with the flag off only the flag is read, the
// stores source is never called, and the call forwards to core.
func TestApplyCodeRelationshipStoryComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipStoryComputeEnvVar: ""}}
	src := &relationshipStoryCountingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeRelationshipStoryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CodeRelationshipStoryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeRelationshipStory(srv, `{"entity_id":"class-a","relationship_type":"INHERITS"}`)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCodeRelationshipStoryComputeWithMissingStoresServesLocally
// pins the half-configured lane: ON with a missing piece boots,
// logs one error naming the pieces, and answers locally without
// forwarding. The lane still mounts over the degraded stores —
// the mount is nil-safe — so the answer is core's own
// store-unavailable shape (exact code owned by the api tests),
// never a forward.
func TestApplyCodeRelationshipStoryComputeWithMissingStoresServesLocally(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipStoryComputeEnvVar: "1"}}
	src := &relationshipStoryCountingSource{stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeRelationshipStoryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON missing = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON missing called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code stores graph (verify)") {
		t.Errorf("ON missing logged %q, want the missing piece named", logs.String())
	}
	rec := bootServeRelationshipStory(srv, `{"entity_id":"class-a","relationship_type":"INHERITS"}`)
	if hits != 0 || rec.Code == http.StatusOK {
		t.Errorf("ON missing = %d %q (core hits %d), want a local non-2xx with no forward", rec.Code, rec.Body.String(), hits)
	}
}

// TestApplyCodeRelationshipStoryComputeWithNilGraphServesStoreUnavailable503
// pins the verify-failure lane through the real applicator: ON
// over stores with a nil graph (the verify-failure shape, guarded
// behind `stores.graph != nil` like the sibling lanes) boots,
// logs one error naming the missing piece, and answers core's own
// store-unavailable 503 byte-matched against the direct no-stores
// mount, without forwarding.
func TestApplyCodeRelationshipStoryComputeWithNilGraphServesStoreUnavailable503(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	var logs bytes.Buffer
	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipStoryComputeEnvVar: "1"}}
	src := &relationshipStoryCountingSource{stores: &codeStores{}, missing: []string{"code stores graph (verify)"}}
	srv := api.NewServer(core.URL, "key")
	if err := applyCodeRelationshipStoryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(&logs, nil))); err != nil {
		t.Fatalf("ON nil graph = %v", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("ON nil graph called source %d times, want 1", src.calls.Load())
	}
	if !strings.Contains(logs.String(), "code stores graph (verify)") {
		t.Errorf("ON nil graph logged %q, want the missing piece named", logs.String())
	}
	refHandler, err := api.BuildCodeRelationshipStoryHandler(coreserve.GraphBackend(""), coreserve.CodeRelationshipsDeps{})
	if err != nil {
		t.Fatalf("direct no-stores mount = %v", err)
	}
	ref := api.NewServer(core.URL, "key").WithCodeRelationshipStoryCompute(true).WithCodeRelationshipStoryHandler(refHandler)
	const body = `{"entity_id":"class-a","relationship_type":"INHERITS"}`
	rec := bootServeRelationshipStory(srv, body)
	want := bootServeRelationshipStory(ref, body)
	if rec.Code != http.StatusServiceUnavailable || rec.Body.String() != want.Body.String() || hits != 0 {
		t.Errorf("nil graph = %d %q (want direct-mount %d %q, core hits %d), want core's store-unavailable 503 with no forward",
			rec.Code, rec.Body.String(), want.Code, want.Body.String(), hits)
	}
}

// TestApplyCodeRelationshipStoryComputeRefusesInvalidStores pins
// the boot refusal: a source error fails the boot with the lane
// named.
func TestApplyCodeRelationshipStoryComputeRefusesInvalidStores(t *testing.T) {
	t.Parallel()

	env := &recordingEnv{vars: map[string]string{api.CodeRelationshipStoryComputeEnvVar: "true"}}
	src := &relationshipStoryCountingSource{err: errors.New("boom")}
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCodeRelationshipStoryCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "code relationship-story compute") {
		t.Fatalf("ON error = %v, want the lane-named refusal", err)
	}
}

// TestCodeRelationshipStoryLaneHandlerNilStoresMounts pins the
// always-non-nil builder contract: even over nil stores the lane
// builds a handler (GraphBackend empty, ContentRelationships the
// production builder), so flag-ON answers core's own
// store-unavailable 503, never the dest local 503 and never a
// forward.
func TestCodeRelationshipStoryLaneHandlerNilStoresMounts(t *testing.T) {
	t.Parallel()

	if handler := codeRelationshipStoryLaneHandler(nil); handler == nil {
		t.Fatalf("nil stores built no handler, want the store-unavailable mount")
	}
	if handler := codeRelationshipStoryLaneHandler(&codeStores{}); handler == nil {
		t.Fatalf("empty stores built no handler, want the store-unavailable mount")
	}
}
