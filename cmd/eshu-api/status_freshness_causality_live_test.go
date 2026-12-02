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

var statusFreshnessCausalityLiveInputs = []statusSnapshotLiveInput{
	{"causality plain", "/api/v0/status/freshness-causality", "", http.StatusOK},
	{"causality envelope", "/api/v0/status/freshness-causality", api.EnvelopeMIME, http.StatusOK},
	{"causality trailing slash", "/api/v0/status/freshness-causality/", "", http.StatusNotFound},
	{"causality with query", "/api/v0/status/freshness-causality?ignored=1", "", http.StatusOK},
}

// TestStatusFreshnessCausalityLive is the #285 live proof: a
// role holding only the (unchanged) statusread manifest must
// answer the causality route through the real boot
// byte-identically (after the volatile scrub) to the
// owner-backed mux, over seeded lifecycle generations and a
// dead-letter work item. This leaf's selection is the pilot's
// identical one, so its grant delta is zero; the proof re-runs
// the matrix under both summary gate states as PR0 did. Shared
// legs live in status_snapshot_live_test.go.
func TestStatusFreshnessCausalityLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status freshness-causality proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusFreshnessCausalityLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stf", slices.Concat(manifest, probeRows))
	seedStatusFreshnessLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/freshness-causality"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusFreshnessCausalityLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		causality := bootScannerIdentical(b.handler, "key", "/api/v0/status/freshness-causality", "")
		if !strings.Contains(causality.Body.String(), `"dead_letter":1`) || !strings.Contains(causality.Body.String(), `"superseded":1`) || !strings.Contains(causality.Body.String(), `"generation_id":"st-scope-gen-old"`) {
			t.Errorf("seeded causality lacks dead_letter 1, superseded 1, or the superseded transition: %.400s", causality.Body.String())
		}
	})
	t.Run("summary reader on", func(t *testing.T) {
		gates := map[string]string{statusSummaryReadEnv: "true", statusSummaryStaleEnv: "90s"}
		ref := supplyReferenceMux(t, ownerDB, gates)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusFreshnessCausalityLiveInputs, gates)
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT scope_id, generation_id, status, observed_at, superseded_at FROM scope_generations`,
				`SELECT * FROM fact_work_items`,
				`SELECT scope_id, active_generation_id, status FROM ingestion_scopes`,
			},
			[]string{
				`SELECT payload FROM scope_generations`,
				`SELECT source_key FROM ingestion_scopes`,
				`SELECT source_system FROM fact_records`,
				`INSERT INTO scope_generations DEFAULT VALUES`,
				`DELETE FROM scope_generations`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"scope_generations", "status"},
			{"scope_generations", "superseded_at"},
			{"fact_work_items", "domain"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "scope_generations", "status", "/api/v0/status/freshness-causality")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusFreshnessScaled(t, db, reader, reference) })
}
