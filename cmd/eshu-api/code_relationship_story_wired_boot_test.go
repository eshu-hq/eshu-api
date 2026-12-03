// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

// refuseConnect is a driver.Connector that fails every connect, so
// content-reader pools built over it never dial anywhere.
type refuseConnect struct{}

func (refuseConnect) Connect(context.Context) (driver.Conn, error) {
	return nil, errors.New("code boot test: no connect")
}

func (refuseConnect) Driver() driver.Driver { return refuseDriver{} }

type refuseDriver struct{}

func (refuseDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("code boot test: connector only")
}

// unopenedContentDB returns a non-nil *sql.DB that never dials: the
// lane builders only need the pool handle to exist, never a
// connection.
func unopenedContentDB() *sql.DB { return sql.OpenDB(refuseConnect{}) }

// TestApplyCodeRelationshipStoryComputeWiresHandler pins the wired
// lane: ON over complete stores (graph plus content pool) attaches
// the story mount, logs the wired line with no error, and the
// slash twin answers the library mux's 404 without touching the
// graph or the core.
func TestApplyCodeRelationshipStoryComputeWiresHandler(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	stores := &codeStores{graph: openLazyCodeGraphForBoot(t), contentDB: unopenedContentDB()}
	src := &relationshipStoryCountingSource{handler: http.NewServeMux(), stores: stores}
	if err := applyCodeRelationshipStoryCompute(srv, bootEnv(map[string]string{api.CodeRelationshipStoryComputeEnvVar: "1"}), src.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
		t.Fatalf("ON = %v, want a boot", err)
	}
	if src.calls.Load() != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls.Load())
	}
	if strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Fatalf("logs = %s, want no error on the wired lane", logs.String())
	}
	if !strings.Contains(logs.String(), "code relationship-story compute lane wired") {
		t.Errorf("logs = %s, want the wired line", logs.String())
	}
	rec := bootServeRelationshipStoryAt(srv, `/api/v0/code/relationships/story/`, `{"entity_id":"class-a","relationship_type":"INHERITS"}`)
	if rec.Code != http.StatusNotFound {
		t.Errorf("slash twin = %d %q, want the library 404 with no core contact", rec.Code, rec.Body.String())
	}
}

// bootServeRelationshipStoryAt runs one shared-key relationship-story
// POST at an explicit target through srv.
func bootServeRelationshipStoryAt(srv *api.Server, target, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCodeRelationshipStoryComputeNilLogBoots pins the nil-log
// guard: a nil logger still boots the half-configured lane.
func TestApplyCodeRelationshipStoryComputeNilLogBoots(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("http://core.invalid", "key")
	src := &relationshipStoryCountingSource{missing: []string{"code stores graph (verify)"}}
	if err := applyCodeRelationshipStoryCompute(srv, bootEnv(map[string]string{api.CodeRelationshipStoryComputeEnvVar: "1"}), src.source, nil); err != nil {
		t.Fatalf("ON nil log = %v, want a boot", err)
	}
	if src.calls.Load() != 1 {
		t.Errorf("source calls = %d, want 1", src.calls.Load())
	}
}
