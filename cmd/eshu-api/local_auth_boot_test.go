// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestLocalAuthResolver pins the N3 credential front wiring moved out
// of build: OFF (the default) builds no resolver, so the relay gates
// keep their legacy behavior; ON builds one enabled resolver over the
// shared key with no session store.
func TestLocalAuthResolver(t *testing.T) {
	t.Parallel()

	for _, off := range []string{"", "0", "false", "yes"} {
		if res := localAuthResolver(bootEnv(map[string]string{localAuthEnvVar: off}), "key"); res != nil {
			t.Fatalf("%s=%q: resolver = %v, want none", localAuthEnvVar, off, res)
		}
	}
	for _, on := range []string{"1", "true", " TRUE "} {
		res := localAuthResolver(bootEnv(map[string]string{localAuthEnvVar: on}), "key")
		if res == nil || !res.Enabled {
			t.Fatalf("%s=%q: resolver = %v, want one enabled resolver", localAuthEnvVar, on, res)
		}
	}
}

// TestBuildMountsLocalAuthResolver pins that build() attaches the
// resolver to the served handler. A credential-less call to a D3 gate
// route answers the 401 either way; only the attached resolver files
// it as one deny on eshu_api_resolver_total, so a build that drops the
// attachment serves no resolver row under ESHU_LOCAL_AUTH.
func TestBuildMountsLocalAuthResolver(t *testing.T) {
	const deny = `eshu_api_resolver_total{outcome="deny"} 1`
	for flag, wantDeny := range map[string]bool{"1": true, "": false} {
		t.Run(localAuthEnvVar+"="+flag, func(t *testing.T) {
			t.Setenv(localAuthEnvVar, flag)
			b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
			if err != nil {
				t.Fatalf("build() error = %v", err)
			}
			t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

			rec := httptest.NewRecorder()
			b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/admin/shared-projection/tuning-report", nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("credential-less D3 call: status = %d, want 401", rec.Code)
			}
			rec = httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			req.Header.Set("Authorization", "Bearer key")
			b.handler.ServeHTTP(rec, req)
			if got := strings.Contains(rec.Body.String(), deny); got != wantDeny {
				t.Fatalf("GET /metrics carries %q = %v, want %v:\n%s", deny, got, wantDeny, rec.Body.String())
			}
		})
	}
}
