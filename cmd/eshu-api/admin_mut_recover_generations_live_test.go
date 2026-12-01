// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAdminMutationRecoverGenerationsLive is the #327 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent, a writer role holding only
// core's recover-generations manifest and separate replay and reopen writer
// roles plus an audit role holding only GovernanceAuditAppendGrants (each
// plus the probe rows), pools in all three plan_cache_mode values, every
// status the route answers, the shared admin_replay_requests ledger against
// the replay lane and the scoped/all-scopes fingerprint, the audit rows and
// metrics each answer leaves, the denials outside both manifests, every
// fail-closed boot, a grant revoked after boot, the fence and contention
// proof, an all_scopes rebuild, OFF rollback, and two replicas under
// contention. It needs ESHU_TEST_PG_DSN naming a superuser on a throwaway
// cluster; the live-postgres CI job runs it and fails on a skip.
func TestAdminMutationRecoverGenerationsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the recover-generations lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationRecoverGenerations)
	if !ok {
		t.Fatal("coreserve lists no recover-generations manifest")
	}
	replayManifest, ok := adminMutationManifest(coreserve.AdminMutationReplay)
	if !ok {
		t.Fatal("coreserve lists no replay manifest")
	}
	reopenManifest, ok := adminMutationManifest(coreserve.AdminMutationReopen)
	if !ok {
		t.Fatal("coreserve lists no reopen manifest")
	}
	t.Logf("recover-generations manifest: %s %s, %d grant rows, audits %v", manifest.Method, manifest.Path, len(manifest.Grants), manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "recover_w", slices.Concat(manifest.Grants, probeRows))
	replayWriter := db.createLoginRole(t, "recover_rw", slices.Concat(replayManifest.Grants, probeRows))
	reopenWriter := db.createLoginRole(t, "recover_ow", slices.Concat(reopenManifest.Grants, probeRows))
	audit := db.createLoginRole(t, "recover_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireRecoverGenerationsLaneServes(t, db, writer, replayWriter, audit, mode, fmt.Sprintf("m%d", i))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireRecoverGenerationsLaneDenials(t, db, writer, audit)
	})

	t.Run("fail closed", func(t *testing.T) {
		requireRecoverGenerationsLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("grant revoked after boot", func(t *testing.T) {
		requireRecoverGenerationsLaneRevokedAfterBoot(t, db, manifest.Grants, probeRows, audit)
	})

	t.Run("fence", func(t *testing.T) {
		requireRecoverGenerationsLaneFence(t, db, writer, audit)
	})

	t.Run("all scopes", func(t *testing.T) {
		requireRecoverGenerationsLaneAllScopes(t, db, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `{"status":"recovered"}`)
		}))
		defer core.Close()
		seed := recoverGenerationsSeed(t, db, "off")
		env := recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[recoverGenerationsFlag] = ""
		b, _ := bootRetireLane(t, core.URL, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := replayPost(b.handler, recoverGenerationsPath, recoverGenerationsRequest("off-key", seed.scope))
		if a.code != http.StatusOK || a.raw != `{"status":"recovered"}` || coreHits.Load() != 1 {
			t.Fatalf("OFF = %d %s with core hits %d, want the core forward", a.code, a.raw, coreHits.Load())
		}
		if got := recoverGenerationsWorkState(t, db, seed.succWorkload); got != "succeeded" {
			t.Fatalf("OFF moved the succeeded row to %q", got)
		}
		if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector'`, seed.scope); got != 0 {
			t.Fatalf("OFF enqueued %d projector rows, want 0", got)
		}
		if got := replayLedger(t, db, "off-key"); got != "" {
			t.Fatalf("OFF wrote ledger %q, want none (the write-through claims nothing)", got)
		}
	})

	t.Run("two replicas", func(t *testing.T) {
		requireRecoverGenerationsLaneContention(t, db, writer, audit)
	})

	t.Run("cross-op burst", func(t *testing.T) {
		requireRecoverGenerationsLaneCrossOpBurst(t, db, writer, reopenWriter, replayWriter, audit)
	})
}

// requireRecoverGenerationsLaneFailsClosed boots the lane with one piece
// wrong at a time. Every case keeps the lane off the database and off
// core: a local 503 (or, for a shared login, a refused boot), no row
// changed, no ledger row, no audit row, and the missing piece in the boot
// log. Unlike #328, an absent audit pool or appender fails closed here:
// the operation audits.
func requireRecoverGenerationsLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	short := db.createLoginRole(t, "recover_short", slices.Concat(
		slices.DeleteFunc(slices.Clone(grants), func(g coreserve.AdminMutationGrant) bool {
			return g.Table == "fact_work_items" && g.Privilege == coreserve.AdminMutationPrivilegeDelete
		}), probeRows))
	noProbe := db.createLoginRole(t, "recover_noprobe", coreserve.GovernanceAuditAppendGrants())
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"fence unit revoked", db.roleDSN(short, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the recover_generations writer role: incompatible (privilege_missing=1)",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the recover_generations writer role: failed (reason=connect_superuser)",
		},
		{
			"audit role without probe rows", db.roleDSN(writer, "auto"), db.roleDSN(noProbe, "auto"),
			"schema probe for the audit role: incompatible",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + recoverGenerationsAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + recoverGenerationsWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			core := screamingCore(t)
			defer core.Close()
			seed := recoverGenerationsSeed(t, db, fmt.Sprintf("rf%d", i))
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, core.URL, recoverGenerationsLaneEnv(tc.writerDSN, tc.auditDSN))
			a := replayPost(b.handler, recoverGenerationsPath, recoverGenerationsRequest(fmt.Sprintf("rf%d-key", i), seed.scope))
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if got := recoverGenerationsWorkState(t, db, seed.succWorkload); got != "succeeded" {
				t.Fatalf("a fail-closed boot moved the succeeded row to %q", got)
			}
			if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector'`, seed.scope); got != 0 {
				t.Fatalf("a fail-closed boot enqueued %d projector rows, want 0", got)
			}
			if got := replayLedger(t, db, fmt.Sprintf("rf%d-key", i)); got != "" {
				t.Fatalf("a fail-closed boot wrote ledger %q, want none", got)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, core.URL, recoverGenerationsLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}

// requireRecoverGenerationsLaneRevokedAfterBoot revokes one manifest unit
// after a passing boot probe, which the probe cannot see. A failure after
// the claim strands the key in_progress, so a retry answers 409; a failure
// in the claim before the claim consumes nothing, so a retry answers the
// same 500. Every request answers core's 500 with no role name, password,
// or SQL in the body, no audit row is appended, and the lane counter and
// the store error log carry the failure.
func requireRecoverGenerationsLaneRevokedAfterBoot(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, audit liveRole) {
	t.Helper()
	for _, tc := range []struct {
		name, revoke, detail string
		wantLedger           string
		wantRetry            int
		wantRowKept          bool // the succeeded row is untouched
		wantProjector        int  // pending projector rows for the seed scope
	}{
		// The fence DELETE is refused: the rebuild fails after the claim.
		{
			"fence delete", `REVOKE DELETE ON fact_work_items FROM %s`,
			"recover-generations failed", "in_progress", http.StatusConflict, true, 0,
		},
		// The rebuild committed; only the ledger finalize is refused.
		{
			"ledger finalize", `REVOKE UPDATE (completed_at) ON admin_replay_requests FROM %s`,
			"recover-generations applied but recording its idempotency outcome failed", "in_progress", http.StatusConflict, false, 1,
		},
		// The ledger claim itself is refused: nothing is consumed.
		{
			"claim insert", `REVOKE INSERT (idempotency_key) ON admin_replay_requests FROM %s`,
			"recover-generations idempotency claim failed", "", http.StatusInternalServerError, true, 0,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writer := db.createLoginRole(t, "recover_rev", slices.Concat(grants, probeRows))
			core := screamingCore(t)
			defer core.Close()
			b, logs := bootRetireLane(t, core.URL, recoverGenerationsLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto")))
			h := b.handler
			failedBefore := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="recover_generations"`, `result="failed"`)
			seed := recoverGenerationsSeed(t, db, "rv-"+strings.ReplaceAll(tc.name, " ", "-"))
			before := db.auditReasons(t)
			db.exec(t, fmt.Sprintf(tc.revoke, writer.name))
			key := seed.scope + "-key"
			body := recoverGenerationsRequest(key, seed.scope)
			a := replayPost(h, recoverGenerationsPath, body)
			if want := `{"detail":"` + tc.detail + `","error":"Internal Server Error"}`; a.code != http.StatusInternalServerError || a.raw != want {
				t.Fatalf("after revoke = %d %s, want core's exact 500 %s", a.code, a.raw, want)
			}
			if strings.Contains(a.raw, writer.name) || strings.Contains(a.raw, writer.password) {
				t.Fatalf("500 body leaks the role: %s", a.raw)
			}
			if tc.wantRowKept {
				if got := recoverGenerationsWorkState(t, db, seed.succWorkload); got != "succeeded" {
					t.Fatalf("workload row = %q, want succeeded (the aborted run did not rebuild)", got)
				}
			} else if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE work_item_id = $1`, seed.succWorkload); got != 0 {
				t.Fatalf("workload row survived, want it deleted (the mutation applied before the finalize failed)")
			}
			if got := db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1 AND stage = 'projector' AND status = 'pending'`, seed.scope); got != tc.wantProjector {
				t.Fatalf("pending projector rows = %d, want %d", got, tc.wantProjector)
			}
			if got := replayLedger(t, db, key); got != tc.wantLedger {
				t.Fatalf("ledger = %q, want %q", got, tc.wantLedger)
			}
			if a := replayPost(h, recoverGenerationsPath, body); a.code != tc.wantRetry {
				t.Fatalf("retry = %d %s, want %d", a.code, a.raw, tc.wantRetry)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a failed recovery appended audit rows: %v", delta)
			}
			wantFailed := failedBefore + 1
			if tc.wantRetry == http.StatusInternalServerError {
				wantFailed++
			}
			if got := replayMetric(t, h, "eshu_api_admin_mutation_lane_total", `operation="recover_generations"`, `result="failed"`); got != wantFailed {
				t.Fatalf("lane failed counter = %v, want %v", got, wantFailed)
			}
			if !strings.Contains(logs.String(), "postgres.store.error") || !strings.Contains(logs.String(), sqlStateDenied) {
				t.Fatalf("logs lack the store error with SQLSTATE %s:\n%s", sqlStateDenied, logs.String())
			}
			if strings.Contains(logs.String(), writer.password) {
				t.Fatal("the log carries the role password")
			}
		})
	}
}
