// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestContentSearchTerminatedHandlerSwitch pins the W4 route switch the
// search leaves flip: every wave route selects a terminal (the forward
// until its leaf flips it, so a shared-key call reaches the core once
// with flags off), and any other route fails closed with 404 instead
// of silently riding a leg, mirroring the point-read switch.
func TestContentSearchTerminatedHandlerSwitch(t *testing.T) {
	t.Parallel()

	for _, entry := range contentSearchWave {
		f := newContentComputeFixture(t, contentFixtureOptions{noLibrary: true})
		rec := httptest.NewRecorder()
		f.srv.contentSearchTerminatedHandler(entry.Path)(rec, contentAuthedPost(entry.Path, `{}`, "application/json"))
		if rec.Code != http.StatusServiceUnavailable || f.core.hits != 0 {
			t.Fatalf("%s: switch = %d (core %d), want fail-closed local 503", entry.Path, rec.Code, f.core.hits)
		}
	}
	srv := NewServer(skeletonTestKey)
	for _, route := range []string{"/api/v0/content/files/bogus", "/api/v0/content/files/read", ""} {
		rec := httptest.NewRecorder()
		srv.contentSearchTerminatedHandler(route)(rec, httptest.NewRequest(http.MethodPost, "/api/v0/content/files/search", nil))
		res := rec.Result()
		body, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusNotFound || len(body) == 0 {
			t.Errorf("route %q: = %d %q, want the fail-closed 404", route, res.StatusCode, body)
		}
	}
}
