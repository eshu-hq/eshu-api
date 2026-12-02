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

var statusSemanticExtractionLiveInputs = []statusSnapshotLiveInput{
	{"semantic plain", "/api/v0/status/semantic-extraction", "", http.StatusOK},
	{"semantic envelope", "/api/v0/status/semantic-extraction", api.EnvelopeMIME, http.StatusOK},
	{"semantic trailing slash", "/api/v0/status/semantic-extraction/", "", http.StatusNotFound},
	{"semantic with query", "/api/v0/status/semantic-extraction?ignored=1", "", http.StatusOK},
}

// TestStatusSemanticExtractionLive is the #294 live proof: a
// role holding only the (unchanged) statusread manifest must
// answer the semantic route through the real boot
// byte-identically (after the volatile scrub) to the
// owner-backed mux, over seeded extraction jobs whose queue,
// provider-profile, and budget sections surface. The
// semantic-only read is one statement over the 14 columns PR0
// granted and short-circuits before the summary gates, so this
// proof has no summary-gate leg. Shared legs live in
// status_snapshot_live_test.go.
func TestStatusSemanticExtractionLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status semantic-extraction proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusSemanticExtractionLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := statusread.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "sts", slices.Concat(manifest, probeRows))
	seedStatusSemanticLive(t, db)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	targets := []string{"/api/v0/status/semantic-extraction"}
	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusSemanticExtractionLiveInputs, nil)
		core := screamingCore(t)
		defer core.Close()
		b, _ := bootRetireLane(t, core.URL, statusLiveEnv(db.roleDSN(reader, "auto"), nil))
		semantic := bootScannerIdentical(b.handler, "key", "/api/v0/status/semantic-extraction", "")
		if !strings.Contains(semantic.Body.String(), `"total":2`) || !strings.Contains(semantic.Body.String(), `"provider_profile_id":"st-profile"`) || !strings.Contains(semantic.Body.String(), `"estimated_input_tokens":120`) {
			t.Errorf("seeded semantic lacks queue total 2, st-profile, or budget 120: %.400s", semantic.Body.String())
		}
	})
	t.Run("least privilege", func(t *testing.T) {
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT status, source_class, provider_kind, provider_profile_id, provider_profile_class, policy_state, policy_reason, guard_state, guard_reason, actor_class, acl_state, failure_class, budget_metadata, updated_at FROM semantic_extraction_jobs`,
			},
			[]string{
				`SELECT job_id FROM semantic_extraction_jobs`,
				`SELECT failure_message FROM semantic_extraction_jobs`,
				`SELECT * FROM semantic_extraction_jobs`,
				`INSERT INTO semantic_extraction_jobs DEFAULT VALUES`,
				`DELETE FROM semantic_extraction_jobs`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"semantic_extraction_jobs", "budget_metadata"},
			{"semantic_extraction_jobs", "status"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusSnapshotRevokedAfterBoot(t, db, reader, "semantic_extraction_jobs", "budget_metadata", "/api/v0/status/semantic-extraction")
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) { requireStatusSnapshotOffRollback(t, db, reader, targets) })
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) { requireStatusSemanticScaled(t, db, reader, reference) })
}
