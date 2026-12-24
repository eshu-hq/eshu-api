// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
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

var statusOperationsLiveInputs = []statusSnapshotLiveInput{
	{"operations plain", "/api/v0/status/operations", "", http.StatusOK},
	{"operations envelope", "/api/v0/status/operations", api.EnvelopeMIME, http.StatusOK},
	{"operations trailing slash", "/api/v0/status/operations/", "", http.StatusNotFound},
	{"operations with query", "/api/v0/status/operations?ignored=1", "", http.StatusOK},
	{"operations limit min", "/api/v0/status/operations?limit=1", "", http.StatusOK},
	{"operations limit two truncates", "/api/v0/status/operations?limit=2", "", http.StatusOK},
	{"operations limit max", "/api/v0/status/operations?limit=500", "", http.StatusOK},
	{"operations limit zero", "/api/v0/status/operations?limit=0", "", http.StatusBadRequest},
	{"operations limit over max", "/api/v0/status/operations?limit=501", "", http.StatusBadRequest},
	{"operations limit non-numeric", "/api/v0/status/operations?limit=abc", "", http.StatusBadRequest},
}

// TestStatusOperationsLive is the #291 live proof: a role
// holding only the extended statusread manifest (PR3 adds
// ingestion_scopes.source_key for the live-activity leg) must
// answer operations through the real boot byte-identically
// (after the volatile scrub) to the owner-backed mux, over
// seeded in-flight work items including one retrying on a
// superseded generation. The live leg executes through the
// library mux over the same reader pool. Shared legs live in
// status_snapshot_live_test.go.
func TestStatusOperationsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status operations proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusOperationsLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := pgpools.ReadGrants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sto", slices.Concat(manifest, probeRows))
	seedStatusOperationsLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/operations"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusOperationsLiveInputs, nil)
		b, _ := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		operations := bootScannerIdentical(b.handler, "key", "/api/v0/status/operations", "")
		if !strings.Contains(operations.Body.String(), `"work_item_id":"st-live-stale"`) || !strings.Contains(operations.Body.String(), `"generation_state":"stale"`) || !strings.Contains(operations.Body.String(), `"source_key":"st-scope"`) {
			t.Errorf("seeded operations lacks the stale live row or its source_key: %.600s", operations.Body.String())
		}
		truncated := bootScannerIdentical(b.handler, "key", "/api/v0/status/operations?limit=2", "")
		if !strings.Contains(truncated.Body.String(), `"truncated":true`) {
			t.Errorf("operations at limit 2 over five in-flight rows did not truncate: %.400s", truncated.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusOperationsLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT scope_kind, collector_kind, source_system, source_key, active_generation_id, payload FROM ingestion_scopes`,
				`SELECT work_item_id, stage, status, domain, scope_id, generation_id FROM fact_work_items`,
				`SELECT ingested_at, generation_id, scope_id FROM scope_generations`,
			},
			[]string{
				`SELECT partition_key FROM ingestion_scopes`,
				`SELECT * FROM ingestion_scopes`,
				`SELECT sealed_credential FROM identity_bootstrap_credentials`,
				`SELECT count(*) FROM container_image_identity_support_sets`,
				`INSERT INTO fact_work_items DEFAULT VALUES`,
				`DELETE FROM fact_work_items`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"ingestion_scopes", "source_key"},
			{"scope_generations", "ingested_at"},
			{"fact_work_items", "domain"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "ingestion_scopes", "source_key", "/api/v0/status/operations")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusOperationsScaled(t, db, reader, reference) })
}
