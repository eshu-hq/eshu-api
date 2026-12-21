// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// TestAdminMutationNVDBaselineTripCloseLive is the #11135 lane's live
// least-privilege proof through the real build(): a scratch database
// bootstrapped by core at the pinned parent (corebootstrap over
// ESHU_POSTGRES_DSN inside newRetireLiveDB), a writer role holding only
// core's 3-row / 19-unit nvd_baseline_trip_close manifest and a separate
// audit role holding only GovernanceAuditAppendGrants (each plus the
// probe rows), pools in all three plan_cache_mode values, 200
// nothing_to_close when absent or already shut, 422 refused before six
// quiet hours, 200 closed once eligible, 42501 denials outside both
// manifests (zero INSERT/DELETE grants), fail-closed boots, and flag-off
// 503 rollback. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway PostgreSQL 18 cluster.
func TestAdminMutationNVDBaselineTripCloseLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the nvd-baseline-trip-close lane proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	db.exec(t, `ALTER DATABASE `+db.name+` SET deadlock_timeout = '10s'`)
	manifest, ok := adminMutationManifest(coreserve.AdminMutationNVDBaselineTripClose)
	if !ok {
		t.Fatal("coreserve lists no nvd_baseline_trip_close manifest")
	}
	if len(manifest.Grants) != 3 {
		t.Fatalf("nvd_baseline_trip_close manifest has %d grant rows, want 3", len(manifest.Grants))
	}
	units := nvdGrantUnits(manifest.Grants)
	if units != 19 {
		t.Fatalf("nvd_baseline_trip_close manifest has %d units, want 19", units)
	}
	t.Logf("nvd_baseline_trip_close manifest: %s %s, %d grant rows, %d units, audits %v",
		manifest.Method, manifest.Path, len(manifest.Grants), units, manifest.Audits)
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "nvd_w", slices.Concat(manifest.Grants, probeRows))
	audit := db.createLoginRole(t, "nvd_a", slices.Concat(coreserve.GovernanceAuditAppendGrants(), probeRows))

	for i, mode := range []string{"force_generic_plan", "force_custom_plan", "auto"} {
		t.Run("serves/"+mode, func(t *testing.T) {
			requireNVDLaneServes(t, db, writer, audit, mode, "m"+string(rune('0'+i)))
		})
	}

	t.Run("denied outside the manifests", func(t *testing.T) {
		requireNVDLaneDeniedOutsideManifests(t, db, writer, audit)
	})

	t.Run("fails closed", func(t *testing.T) {
		requireNVDLaneFailsClosed(t, db, manifest.Grants, probeRows, writer, audit)
	})

	t.Run("off rollback", func(t *testing.T) {
		env := nvdLaneEnv(db.roleDSN(writer, "auto"), db.roleDSN(audit, "auto"))
		env[nvdBaselineTripCloseFlag] = ""
		b, _ := bootRetireLane(t, env)
		if b.adminMutation != nil {
			t.Fatal("flag off opened the lane pools")
		}
		a := nvdPost(b.handler, "run-off", "rollback proof", "oncall-alice")
		if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
			t.Fatalf("OFF POST = %d %s, want the local unconfigured 503", a.code, a.raw)
		}
	})
}

type nvdLatchRow struct {
	open             bool
	consecutiveHigh  int
	page             bool
	reEnableSamples  int
	reEnableEligible bool
	softQuietStreak  int
	sampledAt        time.Time
	revision         int64
}

func nvdSeedLatch(
	t *testing.T,
	db *retireLiveDB,
	runID string,
	open bool,
	consecutiveHigh int,
	page bool,
	reEnableSamples int,
	reEnableEligible bool,
	softQuietStreak int,
	sampledAt time.Time,
	revision int64,
) {
	t.Helper()
	db.exec(t, `INSERT INTO vulnerability_nvd_baseline_trip_latches
		(baseline_run_id, open, consecutive_high, page, re_enable_samples, re_enable_eligible, soft_quiet_streak, sampled_at, revision, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, now())`,
		runID, open, consecutiveHigh, page, reEnableSamples, reEnableEligible, softQuietStreak, sampledAt.UTC(), revision)
}

func nvdReadLatch(t *testing.T, db *retireLiveDB, runID string) nvdLatchRow {
	t.Helper()
	var r nvdLatchRow
	if err := db.admin.QueryRow(
		db.ctx,
		`SELECT open, consecutive_high, page, re_enable_samples, re_enable_eligible, soft_quiet_streak, sampled_at, revision
		 FROM vulnerability_nvd_baseline_trip_latches WHERE baseline_run_id = $1`, runID,
	).Scan(&r.open, &r.consecutiveHigh, &r.page, &r.reEnableSamples, &r.reEnableEligible, &r.softQuietStreak, &r.sampledAt, &r.revision); err != nil {
		t.Fatalf("read latch %s: %v", runID, err)
	}
	r.sampledAt = r.sampledAt.UTC()
	return r
}

func nvdPost(h http.Handler, runID, reason, actor string) skipAnswer {
	return skipPost(h, nvdBaselineTripClosePath, map[string]any{
		"baseline_run_id": runID,
		"reason":          reason,
		"actor":           actor,
	})
}

func nvdLaneEnv(writerDSN, auditDSN string) map[string]string {
	return map[string]string{
		nvdBaselineTripCloseFlag:              "true",
		retireFlag:                            "",
		repositoryRetirementsFlag:             "",
		scopeRetirementsFlag:                  "",
		nvdBaselineTripCloseWriterDSNEnv:      writerDSN,
		nvdBaselineTripCloseWriterMaxConnsEnv: "",
		nvdBaselineTripCloseAuditDSNEnv:       auditDSN,
		nvdBaselineTripCloseAuditMaxConnsEnv:  "",
		"ESHU_API_AUTH_COMPUTE":               "",
		"ESHU_API_ADMIN_READ_DSN":             "",
		"ESHU_API_AUTH_READ_DSN":              "",
	}
}

func nvdGrantUnits(grants []coreserve.AdminMutationGrant) int {
	units := 0
	for _, g := range grants {
		if len(g.Columns) == 0 {
			units++
		} else {
			units += len(g.Columns)
		}
	}
	return units
}

func withoutColumnGrant(grants []coreserve.AdminMutationGrant, table string, priv coreserve.AdminMutationPrivilege, col string) []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, 0, len(grants))
	for _, g := range grants {
		if g.Table == table && g.Privilege == priv {
			var cols []string
			for _, c := range g.Columns {
				if c != col {
					cols = append(cols, c)
				}
			}
			g.Columns = cols
		}
		out = append(out, g)
	}
	return out
}

func requireNVDLaneServes(t *testing.T, db *retireLiveDB, writer, audit liveRole, mode, p string) {
	t.Helper()
	b, logs := bootRetireLane(t, nvdLaneEnv(db.roleDSN(writer, mode), db.roleDSN(audit, mode)))
	if !strings.Contains(logs.String(), `"msg":"admin mutation lane wired","operation":"nvd_baseline_trip_close"`) {
		t.Fatalf("lane not wired; logs:\n%s", logs.String())
	}
	if n := strings.Count(logs.String(), `"msg":"admin mutation schema probe passed"`); n != 2 {
		t.Fatalf("probe passed %d times, want writer and audit; logs:\n%s", n, logs.String())
	}
	before := db.auditReasons(t)
	sampledAt := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)

	// 1. Absent latch -> 200 nothing_to_close without inserting a row.
	missingID := "nvd-absent-" + p
	absent := nvdPost(b.handler, missingID, "check absent latch", "oncall-alice")
	if absent.code != http.StatusOK || absent.body["status"] != "nothing_to_close" || absent.body["outcome"] != "nothing" {
		t.Fatalf("serves/%s absent = %d %s, want 200 nothing_to_close/nothing", mode, absent.code, absent.raw)
	}
	if n := db.count(t, `SELECT count(*) FROM vulnerability_nvd_baseline_trip_latches WHERE baseline_run_id = $1`, missingID); n != 0 {
		t.Fatalf("absent close inserted %d rows, want 0", n)
	}

	// 2. Open latch before 6 quiet hours -> 422 refused, row untouched.
	ineligibleID := "nvd-ineligible-" + p
	nvdSeedLatch(t, db, ineligibleID, true, 2, true, 3, false, 0, sampledAt, 5)
	refused := nvdPost(b.handler, ineligibleID, "early close attempt", "oncall-alice")
	if refused.code != http.StatusUnprocessableEntity || refused.body["status"] != "refused" || refused.body["outcome"] != "refused" {
		t.Fatalf("serves/%s ineligible = %d %s, want 422 refused/refused", mode, refused.code, refused.raw)
	}
	if row := nvdReadLatch(t, db, ineligibleID); !row.open || row.revision != 5 || row.reEnableSamples != 3 {
		t.Fatalf("422 refusal mutated latch row: %+v", row)
	}

	// 3. Open eligible latch -> 200 closed, row zeroed and revision bumped.
	eligibleID := "nvd-eligible-" + p
	nvdSeedLatch(t, db, eligibleID, true, 2, true, 6, true, 2, sampledAt, 8)
	closed := nvdPost(b.handler, eligibleID, "six quiet hours confirmed", "oncall-alice")
	if closed.code != http.StatusOK || closed.body["status"] != "closed" || closed.body["outcome"] != "cleared" {
		t.Fatalf("serves/%s eligible = %d %s, want 200 closed/cleared", mode, closed.code, closed.raw)
	}
	row := nvdReadLatch(t, db, eligibleID)
	if row.open || row.consecutiveHigh != 0 || row.page || row.reEnableSamples != 0 ||
		row.reEnableEligible || row.softQuietStreak != 0 || !row.sampledAt.Equal(sampledAt) || row.revision != 9 {
		t.Fatalf("cleared latch = %+v, want shut zeroed state at revision 9", row)
	}

	// 4. Repeat close on shut latch -> 200 nothing_to_close, revision stays 9.
	repeat := nvdPost(b.handler, eligibleID, "repeat close check", "oncall-alice")
	if repeat.code != http.StatusOK || repeat.body["status"] != "nothing_to_close" || repeat.body["outcome"] != "nothing" {
		t.Fatalf("serves/%s repeat = %d %s, want 200 nothing_to_close/nothing", mode, repeat.code, repeat.raw)
	}
	if after := nvdReadLatch(t, db, eligibleID); after.revision != 9 {
		t.Fatalf("repeat close changed revision: got %d, want 9", after.revision)
	}

	delta := replayAuditDelta(before, db.auditReasons(t))
	want := map[string]int{
		"nvd_baseline_trip_close_nothing":              2,
		"nvd_baseline_trip_close_refused_not_eligible": 1,
		"nvd_baseline_trip_close_cleared":              1,
	}
	if !replayAuditEqual(delta, want) {
		t.Fatalf("audit delta = %v, want %v", delta, want)
	}
	if got := rrText(t, db, `SELECT count(*) FROM governance_audit_events WHERE actor_class <> 'shared_token' AND reason_code LIKE 'nvd_baseline_trip_close_%'`); got != "0" {
		t.Fatalf("non-shared-token audit rows = %s, want 0", got)
	}
	t.Logf("serves/%s: absent nothing_to_close, 422 refused, 200 closed rev 8->9, repeat nothing_to_close", mode)
}

func requireNVDLaneDeniedOutsideManifests(t *testing.T, db *retireLiveDB, writer, audit liveRole) {
	t.Helper()
	for _, c := range [][2]string{
		{"vulnerability_nvd_baseline_trip_latches", "baseline_run_id"},
		{"vulnerability_nvd_baseline_trip_latches", "open"},
		{"vulnerability_nvd_baseline_trip_latches", "updated_at"},
		{"governance_audit_events", "event_id"},
		{"admin_replay_requests", "idempotency_key"},
		{"fact_work_items", "work_item_id"},
	} {
		if got := db.count(t, `SELECT count(*) FROM information_schema.columns WHERE table_schema = 'public' AND table_name = $1 AND column_name = $2`, c[0], c[1]); got != 1 {
			t.Fatalf("information_schema lacks %s.%s: the denial would prove nothing", c[0], c[1])
		}
	}
	if got := db.sqlStateAs(t, writer, `SELECT open, revision FROM vulnerability_nvd_baseline_trip_latches LIMIT 1`); got != "" {
		t.Fatalf("positive control: writer reading granted latch columns = SQLSTATE %q", got)
	}
	for _, stmt := range []string{
		`INSERT INTO vulnerability_nvd_baseline_trip_latches
			(baseline_run_id, open, consecutive_high, page, re_enable_samples, re_enable_eligible, soft_quiet_streak, sampled_at, revision, updated_at)
			VALUES ('denied', true, 0, false, 0, false, 0, now(), 1, now())`,
		`DELETE FROM vulnerability_nvd_baseline_trip_latches WHERE baseline_run_id = 'denied'`,
		`SELECT updated_at FROM vulnerability_nvd_baseline_trip_latches`,
		`SELECT * FROM vulnerability_nvd_baseline_trip_latches`,
		`UPDATE vulnerability_nvd_baseline_trip_latches SET baseline_run_id = 'denied'`,
		`SELECT event_id FROM governance_audit_events`,
		`INSERT INTO governance_audit_events (event_id) VALUES ('denied')`,
		`SELECT idempotency_key FROM admin_replay_requests`,
		`SELECT work_item_id FROM fact_work_items`,
		`TRUNCATE vulnerability_nvd_baseline_trip_latches`,
	} {
		if got := db.sqlStateAs(t, writer, stmt); got != sqlStateDenied {
			t.Errorf("writer %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
	for _, stmt := range []string{
		`SELECT open FROM vulnerability_nvd_baseline_trip_latches`,
		`UPDATE vulnerability_nvd_baseline_trip_latches SET open = false`,
		`DELETE FROM vulnerability_nvd_baseline_trip_latches`,
	} {
		if got := db.sqlStateAs(t, audit, stmt); got != sqlStateDenied {
			t.Errorf("audit %q = SQLSTATE %q, want %s", stmt, got, sqlStateDenied)
		}
	}
}

func requireNVDLaneFailsClosed(t *testing.T, db *retireLiveDB, grants, probeRows []coreserve.AdminMutationGrant, writer, audit liveRole) {
	t.Helper()
	shortCol := db.createLoginRole(t, "nvd_shortcol",
		slices.Concat(withoutColumnGrant(grants, "vulnerability_nvd_baseline_trip_latches", coreserve.AdminMutationPrivilegeUpdate, "open"), probeRows))
	shortTable := db.createLoginRole(t, "nvd_shorttbl",
		slices.Concat(withoutGrants(grants, "vulnerability_nvd_baseline_trip_latches"), probeRows))
	sampledAt := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name, writerDSN, auditDSN, wantLog string
	}{
		{
			"single UPDATE(open) unit removed at provision", db.roleDSN(shortCol, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the nvd_baseline_trip_close writer role: incompatible",
		},
		{
			"latch table grants removed at provision", db.roleDSN(shortTable, "auto"), db.roleDSN(audit, "auto"),
			"schema probe for the nvd_baseline_trip_close writer role: incompatible",
		},
		{
			"superuser writer login", db.dsn("", "", map[string]string{"sslmode": "disable"}), db.roleDSN(audit, "auto"),
			"schema probe for the nvd_baseline_trip_close writer role: failed (reason=connect_superuser)",
		},
		{"audit dsn absent", db.roleDSN(writer, "auto"), "", "audit pool (" + nvdBaselineTripCloseAuditDSNEnv + ")"},
		{"writer dsn absent", "", db.roleDSN(audit, "auto"), "writer pool (" + nvdBaselineTripCloseWriterDSNEnv + ")"},
	}
	for i, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runID := fmt.Sprintf("nvd-fail-%d", i)
			nvdSeedLatch(t, db, runID, true, 2, true, 6, true, 1, sampledAt, 8)
			before := db.auditReasons(t)
			b, logs := bootRetireLane(t, nvdLaneEnv(tc.writerDSN, tc.auditDSN))
			a := nvdPost(b.handler, runID, "fail-closed proof", "oncall-alice")
			if a.code != http.StatusServiceUnavailable || !strings.Contains(a.raw, `"reason":"unconfigured"`) {
				t.Fatalf("fail-closed boot = %d %s, want the local unconfigured 503", a.code, a.raw)
			}
			if !strings.Contains(logs.String(), tc.wantLog) {
				t.Fatalf("boot log lacks %q:\n%s", tc.wantLog, logs.String())
			}
			if row := nvdReadLatch(t, db, runID); !row.open || row.revision != 8 {
				t.Fatalf("a fail-closed boot touched the latch row: %+v", row)
			}
			if delta := replayAuditDelta(before, db.auditReasons(t)); len(delta) != 0 {
				t.Fatalf("a fail-closed boot appended audit rows: %v", delta)
			}
		})
	}
	t.Run("shared login refuses the boot", func(t *testing.T) {
		same := db.roleDSN(writer, "auto")
		if _, _, err := tryBootRetireLane(t, nvdLaneEnv(same, same)); err == nil ||
			!strings.Contains(err.Error(), "share a login identity") || strings.Contains(err.Error(), writer.password) {
			t.Fatalf("build() error = %v, want a login identity refusal without the DSN", err)
		}
	})
}
