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

var statusCollectorReadinessLiveInputs = []statusSnapshotLiveInput{
	{"readiness status", "/api/v0/status/collector-readiness", "", http.StatusOK},
	{"readiness status envelope", "/api/v0/status/collector-readiness", api.EnvelopeMIME, http.StatusOK},
	{"readiness alias", "/api/v0/collector-readiness", "", http.StatusOK},
	{"readiness alias envelope", "/api/v0/collector-readiness", api.EnvelopeMIME, http.StatusOK},
	{"readiness trailing slash", "/api/v0/status/collector-readiness/", "", http.StatusNotFound},
	{"readiness with query", "/api/v0/status/collector-readiness?ignored=1", "", http.StatusOK},
}

// TestStatusCollectorReadinessLive is the #283 live proof: a role
// holding only the (unchanged) statusread manifest must answer
// both readiness spellings through the real boot byte-identically
// (after the volatile scrub, which drops generated_at) to the
// owner-backed mux, over the seeded collector-evidence summary
// row this leaf's operator selection reads. The handler caches
// the payload for 30 s inside each mux instance, so every leg
// boots fresh (requireStatusSnapshotMatrix and the content leg
// each build their own mux) and no leg compares across a warmed
// cache. Shared legs live in status_snapshot_live_test.go.
func TestStatusCollectorReadinessLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status collector-readiness proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusCollectorReadinessLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "str", slices.Concat(manifest, probeRows))
	seedStatusCollectorsLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/collector-readiness", "/api/v0/collector-readiness"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusCollectorReadinessLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		readiness := bootScannerIdentical(b.handler, "key", "/api/v0/status/collector-readiness", "")
		if !strings.Contains(readiness.Body.String(), `"collector_kind":"git"`) || !strings.Contains(readiness.Body.String(), `"observation_count":3`) || !strings.Contains(readiness.Body.String(), `"instance_id":"st-coll"`) {
			t.Errorf("seeded readiness lacks the git entry with observation_count 3 for st-coll: %.400s", readiness.Body.String())
		}
		if strings.Contains(readiness.Body.String(), `"collector_kind":"git","instance_id":"st-coll","promotion_state":"unsupported"`) {
			t.Errorf("seeded readiness git entry stayed unsupported despite the evidence row: %.400s", readiness.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusCollectorReadinessLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT scope_id, generation_id, collector_kind, collector_instance_id, evidence_source, source_system, observation_count, last_observed_at, last_ingested_at FROM collector_evidence_summary`,
				`SELECT collector_kind FROM ingestion_scopes`,
				`SELECT instance_id, configuration FROM collector_instances`,
			},
			[]string{
				`SELECT materialized_at FROM collector_evidence_summary`,
				`SELECT * FROM collector_evidence_summary`,
				`SELECT source_system FROM fact_records`,
				`SELECT stable_fact_key FROM fact_records`,
				`SELECT * FROM fact_records`,
				`SELECT source_key FROM ingestion_scopes`,
				`INSERT INTO collector_evidence_summary DEFAULT VALUES`,
				`DELETE FROM collector_evidence_summary`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"collector_evidence_summary", "observation_count"},
			{"collector_evidence_summary", "collector_instance_id"},
			{"ingestion_scopes", "collector_kind"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "collector_evidence_summary", "observation_count", "/api/v0/status/collector-readiness")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusCollectorReadinessScaled(t, db, reader, ownerDB) })
}
