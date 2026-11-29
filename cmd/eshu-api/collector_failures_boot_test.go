// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/api"
)

// bootFailureStore is a collector-failure store that answers one empty
// page and counts calls.
type bootFailureStore struct{ calls int }

func (b *bootFailureStore) ListTerminalFailures(context.Context, apilibadmin.TerminalFailureListFilter) (apilibadmin.TerminalFailureListPage, error) {
	b.calls++
	return apilibadmin.TerminalFailureListPage{}, nil
}

// bootServeFailures runs one shared-key collector-failures query
// through srv.
func bootServeFailures(srv *api.Server) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/collector-failures/query",
		strings.NewReader(`{"collector_kind":"jira","instance_id":"inst-1"}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCollectorFailuresComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the store stays
// unwired, and the call forwards to core.
func TestApplyCollectorFailuresComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CollectorFailuresQueryComputeEnvVar: "", "ESHU_API_ADMIN_READ_DSN": "postgres://x"}}
	store := &bootFailureStore{}
	srv := api.NewServer(core.URL, "key")
	applyCollectorFailuresCompute(srv, env.get, store, slog.New(slog.NewTextHandler(io.Discard, nil)))
	for _, key := range env.read {
		if key != api.CollectorFailuresQueryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeFailures(srv)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || store.calls != 0 {
		t.Errorf("OFF = %d %q (core hits %d, store calls %d), want the core forward", rec.Code, rec.Body.String(), hits, store.calls)
	}
}

// TestApplyCollectorFailuresComputeWithoutReaderStaysUnconfigured pins
// the half-configured lane: ON with no admin reader boots, logs one
// error naming the reader DSN, and answers the apilib not-configured
// 503 without forwarding.
func TestApplyCollectorFailuresComputeWithoutReaderStaysUnconfigured(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	var logs bytes.Buffer
	srv := api.NewServer(core.URL, "key")
	applyCollectorFailuresCompute(srv, bootEnv(map[string]string{api.CollectorFailuresQueryComputeEnvVar: "true"}), nil, slog.New(slog.NewJSONHandler(&logs, nil)))
	if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), "ESHU_API_ADMIN_READ_DSN") {
		t.Errorf("logs = %s, want one error naming the reader DSN", logs.String())
	}
	rec := bootServeFailures(srv)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "collector terminal failure acknowledgement is not configured") {
		t.Errorf("%d %s, want the apilib not-configured 503", rec.Code, rec.Body.String())
	}
}

// TestApplyCollectorFailuresComputeWiresStore pins the wired lane: ON
// with the reader answers locally from the store and never forwards.
func TestApplyCollectorFailuresComputeWiresStore(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	store := &bootFailureStore{}
	srv := api.NewServer(core.URL, "key")
	applyCollectorFailuresCompute(srv, bootEnv(map[string]string{api.CollectorFailuresQueryComputeEnvVar: "1"}), store, nil)
	rec := bootServeFailures(srv)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"count":0`) || store.calls != 1 {
		t.Errorf("wired = %d %s (store calls %d), want the local empty page", rec.Code, rec.Body.String(), store.calls)
	}
}

// TestHandlerCollectorFailuresOnWithoutReaderBoots pins the handler
// wiring: flag ON with no admin reader mounted still boots, and the
// lane answers the not-configured 503 instead of forwarding.
func TestHandlerCollectorFailuresOnWithoutReaderBoots(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(api.CollectorFailuresQueryComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	srv := newServer(core.URL, "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	h, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/collector-failures/query", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("%d %s, want the not-configured 503", rec.Code, rec.Body.String())
	}
}
