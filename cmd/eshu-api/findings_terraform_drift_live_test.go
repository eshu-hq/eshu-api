// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// TestTerraformDriftFindingsLive is the #444 live PostgreSQL proof for
// POST /api/v0/terraform/config-state-drift/findings: scratch DB
// bootstrapped with real migrations, exact shared findingsread role (+0
// grants, +0 connections), real srv.build() boot with ONLY
// terraform-drift compute lane (no Neo4j), differential parity
// against coreserve.NewCoreServeMux, zero core contact on flag ON,
// relay preservation for foreign creds, local 401/503 fail-closed
// guards, span verification, and a 10-column necessity sweep.
func TestTerraformDriftFindingsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the terraform drift live proof needs PostgreSQL")
	}
	db := newRetireLiveDB(t, base)
	grants := append(findingsread.Grants(), coreserve.AdminMutationSchemaProbeGrants()...)
	role := db.createLoginRole(t, "td", grants)
	seedTerraformDriftLive(t, db)

	coreMux := findingsLiveCoreMux(t, db, "UTC", nil)

	// Real boot with ONLY terraform-drift compute lane, NO Neo4j,
	// and an unreachable core origin so any accidental forward fails.
	bOn, logsOn := bootRetireLane(t, tdLiveEnv(true, documentationLiveRoleDSN(db, role, "UTC")))
	for _, want := range []string{`"findings schema probe passed"`, `"db_ready":true`, `"graph_ready":false`} {
		if !strings.Contains(logsOn.String(), want) {
			t.Fatalf("boot logs missing %s:\n%s", want, logsOn.String())
		}
	}
	if strings.Contains(logsOn.String(), `"graph_read"`) {
		t.Fatalf("terraform drift boot must not touch graph_read; logs:\n%s", logsOn.String())
	}

	t.Run("differential parity standalone and flag-OFF forward", func(t *testing.T) {
		var coreHits atomic.Int64
		coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			coreMux.ServeHTTP(w, r)
		}))
		t.Cleanup(coreSrv.Close)

		bOff, _ := bootRetireLane(t, tdLiveEnv(false, documentationLiveRoleDSN(db, role, "UTC")))
		bPaired, _ := bootRetireLane(t, tdLiveEnv(true, documentationLiveRoleDSN(db, role, "UTC")))

		cases := tdLiveCases()
		cases = append(cases, tdLiveCase{
			name: "v1 alias 200", path: tdLiveV1Path,
			body: fmt.Sprintf(`{"scope_id":%q,"limit":2}`, tdLiveMainScope), wantCode: http.StatusOK,
			contains: []string{`"td-fact-1"`, `"td-fact-2"`, `"truncated":true`, `"next_offset":2`},
		})
		for _, tc := range cases {
			for _, accept := range []string{"", "application/eshu.envelope+json"} {
				// 1. Flag ON with unreachable core vs standalone coreserve on v0.
				gotUnreach := tdLivePost(bOn.handler, tc.path, tc.body, accept, nil, nil)
				if gotUnreach.code != tc.wantCode {
					t.Fatalf("%s accept=%q (unreachable core): code=%d body=%q want %d", tc.name, accept, gotUnreach.code, gotUnreach.body, tc.wantCode)
				}
				for _, sub := range tc.contains {
					if !strings.Contains(gotUnreach.body, sub) {
						t.Errorf("%s accept=%q: body %q missing %q", tc.name, accept, gotUnreach.body, sub)
					}
				}
				for _, sub := range tc.excludes {
					if strings.Contains(gotUnreach.body, sub) {
						t.Errorf("%s accept=%q: body %q must exclude %q", tc.name, accept, gotUnreach.body, sub)
					}
				}
				if strings.HasPrefix(tc.path, "/api/v0/") {
					wantStd := tdLivePost(coreMux, tc.path, tc.body, accept, nil, nil)
					if gotUnreach != wantStd {
						t.Errorf("%s accept=%q standalone mismatch:\n got  %+v\n want %+v", tc.name, accept, gotUnreach, wantStd)
					}
				}

				// 2. Flag OFF fails closed locally vs Flag ON standalone with 0 core hits.
				before := coreHits.Load()
				off := tdLivePost(bOff.handler, tc.path, tc.body, accept, nil, nil)
				if coreHits.Load() != before || off.code != http.StatusServiceUnavailable || !strings.Contains(off.body, "unconfigured") {
					t.Fatalf("%s accept=%q flag-OFF = (%d %q, hits=%d), want fail-closed 503 unconfigured / 0 hits",
						tc.name, accept, off.code, off.body, coreHits.Load()-before)
				}
				beforeOn := coreHits.Load()
				on := tdLivePost(bPaired.handler, tc.path, tc.body, accept, nil, nil)
				if coreHits.Load() != beforeOn {
					t.Fatalf("%s accept=%q flag-ON hit core %d times, want 0", tc.name, accept, coreHits.Load()-beforeOn)
				}
				if on != gotUnreach {
					t.Errorf("%s accept=%q paired-vs-standalone mismatch:\n paired %+v\n unreach %+v", tc.name, accept, on, gotUnreach)
				}
			}
		}
	})

	t.Run("timezone parity America/New_York", func(t *testing.T) {
		bNY, _ := bootRetireLane(t, tdLiveEnv(true, documentationLiveRoleDSN(db, role, "America/New_York")))
		coreNY := findingsLiveCoreMux(t, db, "America/New_York", nil)
		body := fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope)
		for _, accept := range []string{"", "application/eshu.envelope+json"} {
			got := tdLivePost(bNY.handler, tdLivePath, body, accept, nil, nil)
			want := tdLivePost(coreNY, tdLivePath, body, accept, nil, nil)
			if got.code != http.StatusOK || got != want {
				t.Fatalf("NY parity accept=%q: got %+v, want %+v", accept, got, want)
			}
		}
	})

	t.Run("auth 401 denial and foreign credential relay", func(t *testing.T) {
		var coreHits atomic.Int64
		coreSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			coreHits.Add(1)
			coreMux.ServeHTTP(w, r)
		}))
		t.Cleanup(coreSrv.Close)
		bRelay, _ := bootRetireLane(t, tdLiveEnv(true, documentationLiveRoleDSN(db, role, "UTC")))
		body := fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope)

		for _, tc := range []struct {
			name string
			hdrs map[string]string
		}{
			{"missing auth", map[string]string{"Authorization": ""}},
			{"junk cookie", map[string]string{"Authorization": "", "Cookie": "junk=1"}},
		} {
			got := tdLivePost(bRelay.handler, tdLivePath, body, "", tc.hdrs, nil)
			if got.code != http.StatusUnauthorized || coreHits.Load() != 0 {
				t.Fatalf("%s: code=%d hits=%d, want 401 and 0 core hits", tc.name, got.code, coreHits.Load())
			}
		}

		for _, tc := range []struct {
			name string
			hdrs map[string]string
		}{
			{"foreign bearer", map[string]string{"Authorization": "Bearer foreign-scoped-live-token"}},
			{"eshu_session cookie", map[string]string{"Authorization": "", "Cookie": "eshu_session=live-session"}},
			{"__Host-eshu_session cookie", map[string]string{"Authorization": "", "Cookie": "__Host-eshu_session=live-session"}},
		} {
			before := coreHits.Load()
			got := tdLivePost(bRelay.handler, tdLivePath, body, "", tc.hdrs, nil)
			if got.code != http.StatusUnauthorized || coreHits.Load() != before {
				t.Fatalf("%s: coreHits %d->%d code=%d, want fail-closed 401 / 0 core hits", tc.name, before, coreHits.Load(), got.code)
			}
		}
	})

	t.Run("store spans 2 on 200 and 0 on 401", func(t *testing.T) {
		rec := &storespans.RecordingStoreSpans{}
		body := fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope)
		ans := tdLivePost(bOn.handler, tdLivePath, body, "", nil, rec)
		if ans.code != http.StatusOK {
			t.Fatalf("status=%d body=%q, want 200", ans.code, ans.body)
		}
		spans := rec.Snapshot()
		if len(spans) != 2 {
			t.Fatalf("spans=%d (%+v), want 2 findings read spans", len(spans), spans)
		}
		for _, sp := range spans {
			if sp.Name != "findings read" || sp.System != storespans.StoreSystemPostgreSQL || sp.Operation != storespans.StoreOpRead {
				t.Errorf("unexpected span %+v", sp)
			}
		}
		recDeny := &storespans.RecordingStoreSpans{}
		deny := tdLivePost(bOn.handler, tdLivePath, body, "", map[string]string{"Authorization": ""}, recDeny)
		if deny.code != http.StatusUnauthorized || len(recDeny.Snapshot()) != 0 {
			t.Fatalf("deny status=%d spans=%d, want 401 and 0 spans", deny.code, len(recDeny.Snapshot()))
		}
	})

	t.Run("missing DSN and short grant probe fail closed 503", func(t *testing.T) {
		bNoDSN, logsNoDSN := bootRetireLane(t, tdLiveEnv(true, ""))
		if bNoDSN.findingsReader != nil && (bNoDSN.findingsReader.built || bNoDSN.findingsReader.db != nil) {
			t.Fatalf("missing DSN opened findings reader pool; logs = %s", logsNoDSN.String())
		}
		rNoDSN := tdLivePost(bNoDSN.handler, tdLivePath, fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope), "", nil, nil)
		if rNoDSN.code != http.StatusServiceUnavailable || rNoDSN.retryAfter != "" {
			t.Fatalf("missing DSN: code=%d retryAfter=%q, want 503 empty Retry-After", rNoDSN.code, rNoDSN.retryAfter)
		}

		short := withoutColumn(findingsread.Grants(), "fact_records", coreserve.AdminMutationPrivilegeSelect, "payload")
		weakRole := db.createLoginRole(t, "tdw", slices.Concat(short, coreserve.AdminMutationSchemaProbeGrants()))
		bWeak, logsWeak := bootRetireLane(t, tdLiveEnv(true, documentationLiveRoleDSN(db, weakRole, "UTC")))
		if !strings.Contains(logsWeak.String(), `"db_ready":false`) {
			t.Fatalf("short grant logs = %s, want db_ready=false", logsWeak.String())
		}
		rWeak := tdLivePost(bWeak.handler, tdLivePath, fmt.Sprintf(`{"scope_id":%q}`, tdLiveMainScope), "", nil, nil)
		if rWeak.code != http.StatusServiceUnavailable || rWeak.retryAfter != "" {
			t.Fatalf("short grant: code=%d retryAfter=%q, want 503 empty Retry-After", rWeak.code, rWeak.retryAfter)
		}
	})

	t.Run("least privilege and 10-column necessity sweep", func(t *testing.T) {
		requireTDLiveLeastPrivilege(t, db, role)
		requireTDLiveColumnSweep(t, db, role, bOn.handler)
	})
}
