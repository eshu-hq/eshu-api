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

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/statusread"
)

var statusPipelineLiveInputs = []statusSnapshotLiveInput{
	{"pipeline plain", "/api/v0/status/pipeline", "", http.StatusOK},
	{"pipeline envelope", "/api/v0/status/pipeline", api.EnvelopeMIME, http.StatusOK},
	{"pipeline trailing slash", "/api/v0/status/pipeline/", "", http.StatusNotFound},
	{"pipeline scope query", "/api/v0/status/pipeline?scope_id=st-scope", "", http.StatusOK},
}

// TestStatusPipelineLive is the #293 live proof: a role holding
// only the extended statusread manifest must answer the pipeline
// route through the real boot byte-identically (after the
// volatile scrub) to the owner-backed mux, over seeded
// collector-evidence and Terraform-warning rows — the two
// sections this leaf's wider selection adds, the second behind
// both summary gate states. Shared legs live in
// status_snapshot_live_test.go.
func TestStatusPipelineLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status pipeline proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusPipelineLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stp", slices.Concat(manifest, probeRows))
	seedStatusPipelineLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/pipeline"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusPipelineLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		pipeline := bootScannerIdentical(b.handler, "key", "/api/v0/status/pipeline", "")
		if !strings.Contains(pipeline.Body.String(), `"observation_count":3`) {
			t.Errorf("seeded pipeline lacks collector_runtimes observation_count 3: %.400s", pipeline.Body.String())
		}
		if !strings.Contains(pipeline.Body.String(), `"warning_kind":"state_serial_gap"`) {
			t.Errorf("seeded pipeline lacks the terraform warning: %.400s", pipeline.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusPipelineLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT collector_kind, scope_kind, payload FROM ingestion_scopes`,
				`SELECT fact_id, fact_kind, generation_id, observed_at, payload, scope_id FROM fact_records`,
				`SELECT collector_kind, observation_count FROM collector_evidence_summary`,
				`SELECT model_key, rows FROM status_summary_snapshots`,
			},
			[]string{
				`SELECT source_system FROM fact_records`,
				`SELECT stable_fact_key FROM fact_records`,
				`SELECT * FROM fact_records`,
				`SELECT source_key FROM ingestion_scopes`,
				`SELECT materialized_at FROM collector_evidence_summary`,
				`INSERT INTO fact_records DEFAULT VALUES`,
				`DELETE FROM fact_records`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"fact_records", "payload"},
			{"fact_records", "fact_kind"},
			{"ingestion_scopes", "payload"},
			{"collector_evidence_summary", "observation_count"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "fact_records", "payload", "/api/v0/status/pipeline")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
}
