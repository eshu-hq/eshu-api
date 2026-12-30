// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
)

// TestMountReindexRejectsRequestWithoutExplicitScope proves an empty or
// selector-free reindex body is a 400 instead of silently defaulting to a
// fleet reindex (eshu-hq/eshu#13594). An explicit scope still validates:
// over a nil DB it reaches the port check and answers 503.
func TestMountReindexRejectsRequestWithoutExplicitScope(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	if err := adminmut.MountReindex(mux, adminmut.Deps{}); err != nil {
		t.Fatalf("mount: %v", err)
	}

	for _, tc := range []struct {
		name string
		body string
		want int
	}{
		{name: "empty object", body: `{}`, want: http.StatusBadRequest},
		{name: "force only", body: `{"force":true}`, want: http.StatusBadRequest},
		{name: "ingester only", body: `{"ingester":"repository"}`, want: http.StatusBadRequest},
		{name: "blank scope", body: `{"scope":""}`, want: http.StatusBadRequest},
		{name: "explicit workspace", body: `{"scope":"workspace"}`, want: http.StatusServiceUnavailable},
		{name: "explicit repository", body: `{"scope":"repository","repositories":["r"]}`, want: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, reindexRoute, strings.NewReader(tc.body))
			req = req.WithContext(authhttp.ContextWithSharedAuthContext(req.Context()))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("body %s: status = %d (%s), want %d", tc.body, rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}
