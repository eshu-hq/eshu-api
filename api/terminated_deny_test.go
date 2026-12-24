// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTerminatedAsDenyBranch pins the unreachable-until-D8 deny branch
// of the six simple terminated readers: a caller without all scopes
// gets the family 403, the deny judgment files on the family
// authorizer counter, and nothing dispatches. The wave gates always
// pass allScopes=true today (the shared key maps to AllScopes), so
// only a direct call as a scoped caller reaches this branch; it is
// the hookup point for the day dest gains a scoped/session resolver.
func TestTerminatedAsDenyBranch(t *testing.T) {
	t.Parallel()

	lanes := []struct {
		name  string
		path  string
		serve func(*Server, http.ResponseWriter, *http.Request, bool)
	}{
		{"code_cypher", codeCypherQueryPath, (*Server).serveCodeCypherTerminatedAs},
		{"code_investigation", "/api/v0/code/investigation", (*Server).serveCodeInvestigationTerminatedAs},
		{"code_language", "/api/v0/code/language", (*Server).serveCodeLanguageTerminatedAs},
		{"code_scan", "/api/v0/code/scan", (*Server).serveCodeScanTerminatedAs},
		{"code_secrets", "/api/v0/code/secrets", (*Server).serveCodeSecretsTerminatedAs},
		{"relationship", "/api/v0/relationships", (*Server).serveRelationshipTerminatedAs},
	}
	for _, lane := range lanes {
		t.Run(lane.name+"/deny", func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			req := httptest.NewRequest(http.MethodPost, lane.path, nil)
			rec := httptest.NewRecorder()

			lane.serve(srv, rec, req, false)

			if rec.Code != http.StatusForbidden {
				t.Fatalf("scoped terminated call = %d %q, want the family 403", rec.Code, rec.Body.String())
			}
			if body := rec.Body.String(); !strings.Contains(body, "all-scopes operator authorization is required") {
				t.Errorf("deny body = %q, want the family deny message", body)
			}
			family := classifyFamily(lane.path)
			snap := tel.snapshot()
			if got := snap.authorizer[family][decisionDeny]; got != 1 {
				t.Errorf("authorizer[%s][deny] = %d, want 1 (the deny stays observable)", family, got)
			}
			if got := snap.authorizer[family][decisionAllow]; got != 0 {
				t.Errorf("authorizer[%s][allow] = %d, want 0 on the deny path", family, got)
			}
		})
		t.Run(lane.name+"/allow", func(t *testing.T) {
			t.Parallel()

			tel := NewTelemetry(nil)
			srv := NewServer(skeletonTestKey).WithTelemetry(tel)
			req := httptest.NewRequest(http.MethodPost, lane.path, nil)
			rec := httptest.NewRecorder()

			lane.serve(srv, rec, req, true)

			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("all-scopes terminated call = %d %q, want the permanent local 503", rec.Code, rec.Body.String())
			}
			if body := rec.Body.String(); !strings.Contains(body, "local compute lane is not configured") {
				t.Errorf("allow body = %q, want the unconfigured-lane 503 text", body)
			}
			family := classifyFamily(lane.path)
			snap := tel.snapshot()
			if got := snap.authorizer[family][decisionAllow]; got != 1 {
				t.Errorf("authorizer[%s][allow] = %d, want 1", family, got)
			}
			if got := snap.authorizer[family][decisionDeny]; got != 0 {
				t.Errorf("authorizer[%s][deny] = %d, want 0 on the allow path", family, got)
			}
		})
	}
}
