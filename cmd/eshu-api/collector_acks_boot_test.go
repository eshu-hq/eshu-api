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
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/failureread"
)

// bootServeAcks runs one shared-key acknowledgements query through srv.
func bootServeAcks(srv *api.Server) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/collector-failures/acknowledgements/query", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer key")
	rec := httptest.NewRecorder()
	srv.Handler(api.V0SunsetFromEnv(func(string) string { return "" })).ServeHTTP(rec, req)
	return rec
}

// TestApplyCollectorAcksComputeOffReadsOnlyTheFlag pins the dark
// default: with the flag off only the flag is read, the reader source is
// never called, and the call forwards to core.
func TestApplyCollectorAcksComputeOffReadsOnlyTheFlag(t *testing.T) {
	t.Parallel()

	hits := 0
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write([]byte(`{"relayed":true}`))
	}))
	defer core.Close()
	env := &recordingEnv{vars: map[string]string{api.CollectorAcksQueryComputeEnvVar: "", failureread.DSNEnv: readerDSN}}
	src := &countingSource{}
	srv := api.NewServer(core.URL, "key")
	if err := applyCollectorAcksCompute(srv, env.get, src.source, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("OFF = %v", err)
	}
	for _, key := range env.read {
		if key != api.CollectorAcksQueryComputeEnvVar {
			t.Errorf("OFF read %q; only the flag may be read", key)
		}
	}
	rec := bootServeAcks(srv)
	if rec.Code != http.StatusOK || rec.Body.String() != `{"relayed":true}` || hits != 1 || src.calls.Load() != 0 {
		t.Errorf("OFF = %d %q (core hits %d, source calls %d), want the core forward", rec.Code, rec.Body.String(), hits, src.calls.Load())
	}
}

// TestApplyCollectorAcksComputeWithMissingReaderStaysUnconfigured pins the
// half-configured lane: ON with a missing piece (or no source, or a source
// that returns nothing) boots, logs one error naming the pieces, and
// answers the apilib not-configured 503 without forwarding.
func TestApplyCollectorAcksComputeWithMissingReaderStaysUnconfigured(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		source collectorFailureReadSource
		want   string
	}{
		"missing dsn": {(&countingSource{missing: []string{"reader pool (" + failureread.DSNEnv + ")"}}).source, failureread.DSNEnv},
		"no source":   {nil, "no source in this build"},
		"no store":    {(&countingSource{}).source, "source returned none"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			core := screamingCore(t)
			defer core.Close()
			var logs bytes.Buffer
			srv := api.NewServer(core.URL, "key")
			if err := applyCollectorAcksCompute(srv, bootEnv(map[string]string{api.CollectorAcksQueryComputeEnvVar: "true"}), tc.source, slog.New(slog.NewJSONHandler(&logs, nil))); err != nil {
				t.Fatalf("ON = %v, want a boot", err)
			}
			if strings.Count(logs.String(), `"level":"ERROR"`) != 1 || !strings.Contains(logs.String(), tc.want) {
				t.Errorf("logs = %s, want one error naming %q", logs.String(), tc.want)
			}
			rec := bootServeAcks(srv)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "collector terminal failure acknowledgement is not configured") {
				t.Errorf("%d %s, want the apilib not-configured 503", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestApplyCollectorAcksComputeRefusesOnSourceError pins the boot refusal of
// invalid reader configuration.
func TestApplyCollectorAcksComputeRefusesOnSourceError(t *testing.T) {
	t.Parallel()

	boom := errors.New("invalid reader configuration")
	srv := api.NewServer("http://core.invalid", "key")
	err := applyCollectorAcksCompute(srv, bootEnv(map[string]string{api.CollectorAcksQueryComputeEnvVar: "1"}), (&countingSource{err: boom}).source, nil)
	if !errors.Is(err, boom) || !strings.Contains(err.Error(), api.CollectorAcksQueryComputeEnvVar) {
		t.Fatalf("err = %v, want the source error naming the flag", err)
	}
}

// TestApplyCollectorAcksComputeWiresStore pins the wired lane: ON with the
// reader answers locally through core's reader and never forwards.
func TestApplyCollectorAcksComputeWiresStore(t *testing.T) {
	t.Parallel()

	core := screamingCore(t)
	defer core.Close()
	store, db := emptyReaderStore(t)
	srv := api.NewServer(core.URL, "key")
	if err := applyCollectorAcksCompute(srv, bootEnv(map[string]string{api.CollectorAcksQueryComputeEnvVar: "1"}), (&countingSource{store: store}).source, nil); err != nil {
		t.Fatal(err)
	}
	rec := bootServeAcks(srv)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"count":0`) || db.queries.Load() < 2 {
		t.Errorf("wired = %d %s (statements %d), want the local empty answer from core's reader", rec.Code, rec.Body.String(), db.queries.Load())
	}
}

// TestHandlerCollectorAcksOnWithoutReaderBoots pins the handler wiring:
// flag ON with no admin reader mounted still boots, and the lane answers
// the not-configured 503 instead of forwarding.
func TestHandlerCollectorAcksOnWithoutReaderBoots(t *testing.T) {
	core := screamingCore(t)
	defer core.Close()
	t.Setenv(api.CollectorAcksQueryComputeEnvVar, "true")
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv(failureread.DSNEnv, "")
	t.Setenv(failureread.MaxConnsEnv, "")
	srv := newServer(core.URL, "key", slog.New(slog.NewTextHandler(io.Discard, nil)))
	h, err := testHandler(t, srv)
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/collector-failures/acknowledgements/query", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer key")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("%d %s, want the not-configured 503", rec.Code, rec.Body.String())
	}
}
