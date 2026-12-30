// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	"github.com/eshu-hq/eshu-api/internal/authhttp"
	queryauth "github.com/eshu-hq/eshu-api/internal/query/auth"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/governanceaudit"
)

// recordingAppender counts audit events so a test can assert a silent path.
type recordingAppender struct {
	mu     sync.Mutex
	events []governanceaudit.Event
}

func (r *recordingAppender) Append(_ context.Context, events []governanceaudit.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, events...)
	return nil
}

func (r *recordingAppender) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.events)
}

func TestOperationRoutesMatchTheirMounts(t *testing.T) {
	t.Parallel()
	for _, op := range adminmut.Operations() {
		scenario, ok := liveScenarios[op.ID]
		if !ok {
			t.Fatalf("operation %q has no scenario row", op.ID)
		}
		mux := http.NewServeMux()
		if err := scenario.mount(mux, adminmut.Deps{}); err != nil {
			t.Fatalf("mount %q: %v", op.ID, err)
		}
		req := httptest.NewRequest(op.Method, op.Path, nil)
		_, pattern := mux.Handler(req)
		if want := op.Method + " " + op.Path; pattern != want {
			t.Fatalf("operation %q: mounted pattern %q, registry says %q", op.ID, pattern, want)
		}
	}
}

// completionGuardWhenMigration is the squashed PublicOnly baseline migration
// carrying former migration 372 (eshu-hq/eshu#11800) that retires the
// registrations row.
const completionGuardWhenMigration = "002_baseline_public_only.sql"

// TestManifestRetiredRowsNameEmbeddedMigrations pins the one retired row:
// only the retire manifest's registrations SELECT row names a RetiredBy
// migration, it names 002_baseline_public_only.sql (squashed 372), and every
// RetiredBy file is an embedded migration.
func TestManifestRetiredRowsNameEmbeddedMigrations(t *testing.T) {
	t.Parallel()
	embedded := map[string]bool{}
	for _, def := range adminmut.ExpectedMigrations() {
		embedded[path.Base(def.Path)] = true
	}
	type retired struct {
		manifest, table string
		privilege       adminmut.Privilege
		columns         string
		migration       string
	}
	var got []retired
	sweep := func(manifest string, grants []adminmut.Grant) {
		for _, g := range grants {
			if g.RetiredBy == "" {
				continue
			}
			if !embedded[g.RetiredBy] {
				t.Errorf("%s row %s %s names RetiredBy %q, which is not an embedded migration", manifest, g.Privilege, g.Table, g.RetiredBy)
			}
			got = append(got, retired{manifest, g.Table, g.Privilege, strings.Join(g.Columns, ","), g.RetiredBy})
		}
	}
	for _, op := range adminmut.Operations() {
		sweep(string(op.ID), op.Grants)
	}
	sweep("audit append", adminmut.AuditAppendGrants())
	sweep("collector failure read", adminmut.CollectorFailureReadGrants())
	want := []retired{{
		manifest:  string(adminmut.WorkflowRetireUnclaimed),
		table:     "scanner_advisory_public_registrations",
		privilege: adminmut.PrivilegeSelect,
		columns:   "active,advisory_scope_id,collector_instance_id",
		migration: completionGuardWhenMigration,
	}}
	if !slices.Equal(got, want) {
		t.Fatalf("retired rows = %+v, want %+v", got, want)
	}
}

func TestMountWorkflowRetireUnclaimedRejectsNilMux(t *testing.T) {
	t.Parallel()
	if err := adminmut.MountWorkflowRetireUnclaimed(nil, adminmut.Deps{}); err == nil {
		t.Fatal("MountWorkflowRetireUnclaimed(nil, ...) returned nil error")
	}
}

func TestMountWorkflowRetireUnclaimedGuardAndNilStore(t *testing.T) {
	t.Parallel()
	shared := authhttp.ContextWithSharedAuthContext
	withAuth := func(a queryauth.AuthContext) func(context.Context) context.Context {
		return func(ctx context.Context) context.Context { return queryauth.ContextWithAuthContext(ctx, a) }
	}
	cases := []struct {
		name       string
		ctx        func(context.Context) context.Context
		wantStatus int
		wantDetail string
	}{
		{name: "shared principal reaches the nil store", ctx: shared, wantStatus: http.StatusServiceUnavailable, wantDetail: "admin store not configured"},
		{name: "no auth context", ctx: func(ctx context.Context) context.Context { return ctx }, wantStatus: http.StatusServiceUnavailable, wantDetail: "authorization context is not configured"},
		{name: "scoped token", ctx: withAuth(queryauth.AuthContext{Mode: queryauth.AuthModeScoped, AllScopes: true}), wantStatus: http.StatusForbidden},
		{name: "browser session", ctx: withAuth(queryauth.AuthContext{Mode: queryauth.AuthModeBrowserSession, AllScopes: true}), wantStatus: http.StatusForbidden},
		{name: "shared without all scopes", ctx: withAuth(queryauth.AuthContext{Mode: queryauth.AuthModeShared}), wantStatus: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			appender := &recordingAppender{}
			mux := http.NewServeMux()
			if err := adminmut.MountWorkflowRetireUnclaimed(mux, adminmut.Deps{Audit: appender}); err != nil {
				t.Fatalf("mount: %v", err)
			}
			body := strings.NewReader(`{"collector_kind":"git","collector_instance_id":"x"}`)
			req := httptest.NewRequest(http.MethodPost, "/api/v0/admin/workflow-retire-unclaimed", body)
			req = req.WithContext(tc.ctx(req.Context()))
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if tc.wantDetail != "" {
				var payload struct {
					Detail string `json:"detail"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
					t.Fatalf("decode body %q: %v", rec.Body.String(), err)
				}
				if !strings.Contains(payload.Detail, tc.wantDetail) {
					t.Fatalf("detail = %q, want it to name %q", payload.Detail, tc.wantDetail)
				}
			}
			if n := appender.count(); n != 0 {
				t.Fatalf("refused request appended %d audit events, want 0", n)
			}
		})
	}
}
