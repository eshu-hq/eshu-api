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

var statusIngesterDetailLiveInputs = []statusSnapshotLiveInput{
	{"detail status", "/api/v0/status/ingesters/repository", "", http.StatusOK},
	{"detail status envelope", "/api/v0/status/ingesters/repository", api.EnvelopeMIME, http.StatusOK},
	{"detail alias", "/api/v0/ingesters/repository", "", http.StatusOK},
	{"detail alias envelope", "/api/v0/ingesters/repository", api.EnvelopeMIME, http.StatusOK},
	{"detail trailing slash", "/api/v0/status/ingesters/repository/", "", http.StatusNotFound},
	{"detail unknown", "/api/v0/status/ingesters/nope", "", http.StatusNotFound},
	{"detail unknown alias", "/api/v0/ingesters/nope", "", http.StatusNotFound},
	{"detail bad case", "/api/v0/status/ingesters/Repository", "", http.StatusNotFound},
}

// TestStatusIngesterDetailLive is the #290 live proof: the detail
// route — PR0's grant oracle, now dest-wired — must answer both
// spellings through the real boot byte-identically to the
// owner-backed mux as a role holding only the statusread
// manifest. This leaf's selection is the pilot's identical one,
// so its grant delta over PR0 is zero; the column-necessity leg
// reuses a pilot column to prove the detail route itself is
// 503-gated at the boot probe. Shared legs live in
// status_snapshot_live_test.go.
func TestStatusIngesterDetailLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status ingester-detail proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusIngesterDetailLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "std", slices.Concat(manifest, probeRows))
	seedStatusIngestersLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/ingesters/repository", "/api/v0/ingesters/repository"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusIngesterDetailLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		detail := bootScannerIdentical(b.handler, "key", "/api/v0/status/ingesters/repository", "")
		if !strings.Contains(detail.Body.String(), `"outstanding":1`) || !strings.Contains(detail.Body.String(), `"instance_id":"st-coll"`) {
			t.Errorf("seeded detail = %s, want queue outstanding 1 and st-coll", detail.Body.String())
		}
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT * FROM fact_work_items`,
				`SELECT scope_id, active_generation_id, collector_kind FROM ingestion_scopes`,
				`SELECT instance_id, configuration FROM collector_instances`,
			},
			[]string{
				`SELECT source_key FROM ingestion_scopes`,
				`SELECT actor_id_hash FROM collector_terminal_failure_acknowledgements`,
				`SELECT * FROM workflow_work_items`,
				`INSERT INTO fact_work_items DEFAULT VALUES`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"fact_work_items", "payload"},
			{"workflow_work_items", "status"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "fact_work_items", "payload", "/api/v0/status/ingesters/repository")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
}
