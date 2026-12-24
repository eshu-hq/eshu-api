// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

var statusHostedReadinessLiveInputs = []statusSnapshotLiveInput{
	{"hosted plain", "/api/v0/status/hosted-readiness", "", http.StatusOK},
	{"hosted envelope", "/api/v0/status/hosted-readiness", api.EnvelopeMIME, http.StatusOK},
	{"hosted trailing slash", "/api/v0/status/hosted-readiness/", "", http.StatusNotFound},
	{"hosted text", "/api/v0/status/hosted-readiness?format=text", "", http.StatusOK},
	{"hosted with query", "/api/v0/status/hosted-readiness?ignored=1", "", http.StatusOK},
}

// TestStatusHostedReadinessLive is the #287 dual-store live proof
// (PostgreSQL 18 + Neo4j Community): a role holding only the
// statusread manifest must answer hosted-readiness through the
// real boot byte-identically to the owner-backed graph-carrying
// reference mux, over seeded graph state whose repository count
// carries the payload and whose name-only Workload leftover
// flips the workload_identity_leftovers check (and clears it
// once the leftover is gone). The recorded reference statements
// must equal the seven-statement census. Shared legs live in
// status_snapshot_live_test.go and status_graph_live_test.go; the
// scaled dual-store leg lives in status_graph_scaled_live_test.go.
func TestStatusHostedReadinessLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status hosted-readiness proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the status hosted-readiness proof needs a live graph")
	}
	neoUser, neoPass := statusNeoCredentials()
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusHostedReadinessLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := pgpools.ReadGrants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sthr", slices.Concat(manifest, probeRows))
	seedStatusCollectorsLive(t, db)
	seed, raw, graphCtx := seedStatusGraphLive(t, neoURI, neoUser, neoPass)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	recorder := &statusRecordingGraph{inner: statusLiveStatusRunner(t, neoURI, neoUser, neoPass)}
	reference := statusGraphReferenceMux(t, ownerDB, recorder, nil)
	gates := statusGraphGates(neoURI, neoUser, neoPass)
	targets := []string{"/api/v0/status/hosted-readiness"}

	t.Run("matrix with leftover", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusHostedReadinessLiveInputs, gates)
		b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
		if !strings.Contains(logs.String(), `"graph_ready":true`) {
			t.Fatalf("boot is not graph-ready; logs:\n%s", logs.String())
		}
		wantCount := fmt.Sprintf(`"repository_count":%d`, statusGraphCount(graphCtx, t, raw))
		body := bootScannerIdentical(b.handler, "key", "/api/v0/status/hosted-readiness", "").Body.String()
		for _, want := range []string{wantCount, `"legacy_workload_nodes"`, `"name":"workload_identity_leftovers"`} {
			if !strings.Contains(body, want) {
				t.Errorf("seeded hosted-readiness lacks %s: %.600s", want, body)
			}
		}
		requireStatusRecordedCensus(t, recorder)
	})
	t.Run("leftover cleared", func(t *testing.T) {
		statusGraphExec(graphCtx, t, raw, `MATCH (w:Workload {id: $cand}) DETACH DELETE w`, seed.params)
		b, _ := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
		body := bootScannerIdentical(b.handler, "key", "/api/v0/status/hosted-readiness", "").Body.String()
		if strings.Contains(body, "legacy_workload_nodes") || !strings.Contains(body, "no name-only Workload nodes with a scoped twin") {
			t.Errorf("leftover-cleared body still fails the check or lacks its pass detail: %.600s", body)
		}
	})
	t.Run("least privilege", func(t *testing.T) {
		// Since #889 the reader holds the cohesive
		// pgpools.ReadGrants() union, so repository_retirements
		// reads legitimately; the denied set is the credential
		// columns no read census carries plus writes.
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT collector_kind, scope_id FROM ingestion_scopes`,
				`SELECT observation_count FROM collector_evidence_summary`,
			},
			[]string{
				`SELECT password_hash FROM identity_local_credentials`,
				`SELECT sealed_credential FROM identity_bootstrap_credentials`,
				`SELECT session_hash FROM browser_sessions`,
				`DELETE FROM repository_retirements`,
				`INSERT INTO repository_retirements DEFAULT VALUES`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"collector_evidence_summary", "observation_count"},
			{"scope_generations", "status"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusGraphRevokedAfterBoot(t, db, reader, gates, "collector_evidence_summary", "observation_count", "/api/v0/status/hosted-readiness")
	})
	t.Run("graph down at boot", func(t *testing.T) {
		requireStatusGraphDown(t, db, reader, statusGraphGates("bolt://127.0.0.1:1", neoUser, neoPass), targets)
	})
	t.Run("graph credential refused", func(t *testing.T) {
		requireStatusGraphDown(t, db, reader, statusGraphGates(neoURI, neoUser, "wrong-password"), targets)
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) {
		requireStatusHostedReadinessScaled(t, db, reader, raw, graphCtx, reference, gates)
	})
}

// requireStatusGraphRevokedAfterBoot is
// requireStatusSnapshotRevokedAfterBoot with the graph gates in
// the boot env, so the stranded 500 is the strict route's own
// store failure and never a graph-gate 503.
func requireStatusGraphRevokedAfterBoot(t *testing.T, db *retireLiveDB, reader liveRole, gates map[string]string, table, column, target string) {
	t.Helper()
	b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
	if !strings.Contains(logs.String(), `"store_ready":true`) || !strings.Contains(logs.String(), `"graph_ready":true`) {
		t.Fatalf("lane not store+graph ready; logs:\n%s", logs.String())
	}
	db.exec(t, fmt.Sprintf(`REVOKE SELECT (%s) ON TABLE "public"."%s" FROM "%s"`, column, table, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (%s) ON TABLE "public"."%s" TO "%s"`, column, table, reader.name))
	rec := bootScannerIdentical(b.handler, "key", target, "")
	if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "read failed") {
		t.Errorf("revoked %s.%s: %s = %d %q, want the library 500 through dest", table, column, target, rec.Code, rec.Body.String())
	}
}
