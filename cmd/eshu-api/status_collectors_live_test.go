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

var statusCollectorsLiveInputs = []statusSnapshotLiveInput{
	{"collectors status", "/api/v0/status/collectors", "", http.StatusOK},
	{"collectors status envelope", "/api/v0/status/collectors", api.EnvelopeMIME, http.StatusOK},
	{"collectors alias", "/api/v0/collectors", "", http.StatusOK},
	{"collectors alias envelope", "/api/v0/collectors", api.EnvelopeMIME, http.StatusOK},
	{"collectors trailing slash", "/api/v0/status/collectors/", "", http.StatusNotFound},
	{"collectors scope query", "/api/v0/status/collectors?scope_id=st-scope", "", http.StatusOK},
}

// TestStatusCollectorsLive is the #284 live proof: a role holding
// only the extended statusread manifest must answer both
// collectors spellings through the real boot byte-identically to
// the owner-backed mux, over a seeded collector-evidence summary
// row (the statement this leaf's wider selection adds). Shared
// legs live in status_snapshot_live_test.go.
func TestStatusCollectorsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status collectors proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusCollectorsLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stc", slices.Concat(manifest, probeRows))
	seedStatusCollectorsLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/collectors", "/api/v0/collectors"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusCollectorsLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		list := bootScannerIdentical(b.handler, "key", "/api/v0/status/collectors", "")
		if !strings.Contains(list.Body.String(), `"observation_count":3`) || !strings.Contains(list.Body.String(), `"instance_id":"st-coll"`) {
			t.Errorf("seeded collectors = %s, want observation_count 3 for st-coll", list.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusCollectorsLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT collector_kind, scope_kind FROM ingestion_scopes`,
				`SELECT scope_id, generation_id, collector_kind, collector_instance_id, evidence_source, source_system, observation_count, last_observed_at, last_ingested_at FROM collector_evidence_summary`,
				`SELECT instance_id, configuration FROM collector_instances`,
			},
			[]string{
				`SELECT materialized_at FROM collector_evidence_summary`,
				`SELECT source_key FROM ingestion_scopes`,
				`SELECT * FROM collector_evidence_summary`,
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
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "collector_evidence_summary", "observation_count", "/api/v0/status/collectors")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusCollectorsScaled(t, db, reader, reference) })
}
