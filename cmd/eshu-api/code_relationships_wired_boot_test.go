// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// relationshipsCountingSource is a counting codeStoresSource.
type relationshipsWiredCountingSource struct {
	handler http.Handler
	stores  *codeStores
	missing []string
	err     error
	calls   int
}

func (c *relationshipsWiredCountingSource) source() (http.Handler, *codeStores, []string, error) {
	c.calls++
	return c.handler, c.stores, c.missing, c.err
}

// TestApplyCodeRelationshipsComputeWiresHandler pins the wired lane:
// ON over complete stores (graph plus content pool) attaches the
// relationships mount, logs the wired line with no error, and the
// slash twin answers the library mux's 404 without touching the
// graph or the core.
func TestApplyCodeRelationshipsComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	stores := &codeStores{graph: openLazyCodeGraphForBoot(t), contentDB: unopenedContentDB()}
	src := &relationshipsWiredCountingSource{handler: http.NewServeMux(), stores: stores}
	if err := applyCodeRelationshipsCompute(srv, bootEnv(map[string]string{api.CodeRelationshipsComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if src.calls != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls)
	}
	if strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("logs = %s, want no error on the wired lane", logs.String())
	}
	if !strings.Contains(logs.String(), "code relationships compute lane wired") {
		t.Errorf("logs = %s, want the wired line", logs.String())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/code/relationships/", strings.NewReader(`{"entity_id":"e1"}`))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404 with no core contact", rec.Code, rec.Body.String())
	}
}

// TestApplyCodeRelationshipsComputeNilLogBoots pins the nil-log
// guard: a nil logger still boots the half-configured lane.
func TestApplyCodeRelationshipsComputeNilLogBoots(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	src := &relationshipsWiredCountingSource{missing: []string{"reader pool (ESHU_API_CODE_FLOW_READ_DSN)"}}
	if err := applyCodeRelationshipsCompute(srv, bootEnv(map[string]string{api.CodeRelationshipsComputeEnvVar: "1"}), src.source, nil); err != nil {
		t.Fatalf("ON nil log = %v, want a boot", err)
	}
	if src.calls != 1 {
		t.Errorf("source calls = %d, want 1", src.calls)
	}
}
