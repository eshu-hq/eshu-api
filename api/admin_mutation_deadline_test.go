// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestAdminMutationWriteDeadlineExtendedForLongMutations pins #327/#328/#333:
// serveAdminMutationLocal extends the HTTP write deadline by budget + 15s (so
// recover-generations, refinalize, and repository-retirements clear 360s + 15s,
// while shorter ops carry dispatchTimeout + 15s) and safely ignores
// http.ErrNotSupported on httptest.ResponseRecorder.
func TestAdminMutationWriteDeadlineExtendedForLongMutations(t *testing.T) {
	t.Parallel()

	longOps := map[AdminMutationOp]bool{
		AdminMutationRecoverGenerations:    true,
		AdminMutationRefinalize:            true,
		AdminMutationRepositoryRetirements: true,
	}

	for _, op := range AdminMutationOps() {
		t.Run(string(op), func(t *testing.T) {
			t.Parallel()

			srv := NewServer("http://core.invalid", skeletonTestKey).
				WithAdminMutationCompute(op, true).
				WithAdminMutationAuthContext(adminMutationTestInject).
				WithAdminMutationHandler(op, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"ok":true}`))
				}))
			route, ok := adminMutationRoute(op)
			if !ok {
				t.Fatalf("missing route for %s", op)
			}
			method, path := adminMutationPath(route)

			// 1. deadlineRecordingWriter observes the exact deadline set by ResponseController.
			recW := &deadlineRecordingWriter{ResponseRecorder: httptest.NewRecorder()}
			req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			before := time.Now()
			srv.Handler(DefaultV0Sunset).ServeHTTP(recW, req)
			if recW.Code != http.StatusOK {
				t.Fatalf("%s status = %d, want 200 (body=%s)", op, recW.Code, recW.Body.String())
			}
			if len(recW.deadlines) != 1 {
				t.Fatalf("%s SetWriteDeadline calls = %d, want 1", op, len(recW.deadlines))
			}
			wantMin := adminMutationWriteBudget(op) + adminMutationWriteHeadroom - 2*time.Second
			gotDelta := recW.deadlines[0].Sub(before)
			if gotDelta < wantMin {
				t.Fatalf("%s write deadline delta = %s, want >= %s", op, gotDelta, wantMin)
			}
			if longOps[op] && gotDelta < 370*time.Second {
				t.Fatalf("%s long-mutation deadline delta = %s, want >= 370s", op, gotDelta)
			}

			// 2. Plain httptest.ResponseRecorder returns ErrNotSupported and is ignored cleanly.
			plainRec := httptest.NewRecorder()
			plainReq := httptest.NewRequest(method, path, strings.NewReader(`{}`))
			plainReq.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			srv.Handler(DefaultV0Sunset).ServeHTTP(plainRec, plainReq)
			if plainRec.Code != http.StatusOK {
				t.Fatalf("%s recorder status = %d, want 200", op, plainRec.Code)
			}
		})
	}
}

// TestAdminMutationLongWriteSurvivesShortServerWriteTimeout proves end-to-end
// on a real net/http.Server with a short WriteTimeout (50ms) that a 150ms handler
// for #327/#328/#333 completes with 200 instead of having its response aborted.
func TestAdminMutationLongWriteSurvivesShortServerWriteTimeout(t *testing.T) {
	t.Parallel()

	for _, op := range []AdminMutationOp{
		AdminMutationRecoverGenerations,
		AdminMutationRefinalize,
		AdminMutationRepositoryRetirements,
	} {
		t.Run(string(op), func(t *testing.T) {
			t.Parallel()

			srv := NewServer("http://core.invalid", skeletonTestKey).
				WithAdminMutationCompute(op, true).
				WithAdminMutationAuthContext(adminMutationTestInject).
				WithAdminMutationHandler(op, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					timer := time.NewTimer(150 * time.Millisecond)
					defer timer.Stop()
					select {
					case <-timer.C:
					case <-r.Context().Done():
						return
					}
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"extended":true}`))
				}))
			ts := httptest.NewUnstartedServer(srv.Handler(DefaultV0Sunset))
			ts.Config.WriteTimeout = 50 * time.Millisecond
			ts.Start()
			defer ts.Close()

			route, _ := adminMutationRoute(op)
			method, path := adminMutationPath(route)
			req, err := http.NewRequest(method, ts.URL+path, strings.NewReader(`{}`))
			if err != nil {
				t.Fatalf("NewRequest: %v", err)
			}
			req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
			resp, err := ts.Client().Do(req)
			if err != nil {
				t.Fatalf("%s Do failed (WriteTimeout tripped?): %v", op, err)
			}
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil || resp.StatusCode != http.StatusOK || string(body) != `{"extended":true}` {
				t.Fatalf("%s response = (%d, %q, err=%v), want 200 {\"extended\":true}", op, resp.StatusCode, string(body), readErr)
			}
		})
	}
}
