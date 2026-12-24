// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
	"github.com/eshu-hq/eshu-api/internal/pgpools"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

var statusIndexLiveInputs = []statusSnapshotLiveInput{
	{"index plain", "/api/v0/status/index", "", http.StatusOK},
	{"index envelope", "/api/v0/status/index", api.EnvelopeMIME, http.StatusOK},
	{"alias plain", "/api/v0/index-status", "", http.StatusOK},
	{"alias envelope", "/api/v0/index-status", api.EnvelopeMIME, http.StatusOK},
	{"index trailing slash", "/api/v0/status/index/", "", http.StatusNotFound},
	{"index with query", "/api/v0/status/index?ignored=1", "", http.StatusOK},
}

// TestStatusIndexLive is the #288 dual-store live proof
// (PostgreSQL 18 + Neo4j Community): a role holding only the
// extended statusread manifest (PR5 adds
// repository_retirements for the tombstone leg) must answer both
// index spellings through the real boot byte-identically to the
// owner-backed graph-carrying reference mux, over seeded graph
// repositories whose count and by-state split carry the payload
// and seeded tombstones whose aggregate carries the retirements
// block (the readmitted row excluded). It also pins the verdict
// bridge executed (a post-boot graph outage answers the
// library's retryable 503, never the 500), graph-neutrality of a
// flipped graph-free leaf against a graph-less oracle, and the
// recorded seven-statement census. Shared legs live in
// status_snapshot_live_test.go and status_graph_live_test.go; the
// scaled dual-store leg lives in status_graph_scaled_live_test.go.
func TestStatusIndexLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the status index proof needs a live database")
	}
	neoURI := strings.TrimSpace(os.Getenv("ESHU_TEST_NEO4J_URI"))
	if neoURI == "" {
		t.Skip("ESHU_TEST_NEO4J_URI unset: the status index proof needs a live graph")
	}
	neoUser, neoPass := statusNeoCredentials()
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestStatusIndexLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := pgpools.ReadGrants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	reader := db.createLoginRole(t, "stix", slices.Concat(manifest, probeRows))
	seedStatusRetirementsLive(t, db)
	_, raw, graphCtx := seedStatusGraphLive(t, neoURI, neoUser, neoPass)

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	recorder := &statusRecordingGraph{inner: statusLiveStatusRunner(t, neoURI, neoUser, neoPass)}
	reference := statusGraphReferenceMux(t, ownerDB, recorder, nil)
	gates := statusGraphGates(neoURI, neoUser, neoPass)
	targets := []string{"/api/v0/status/index", "/api/v0/index-status"}

	t.Run("matrix", func(t *testing.T) {
		requireStatusSnapshotMatrix(t, db, reader, reference, statusIndexLiveInputs, gates)
		b, logs := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
		if !strings.Contains(logs.String(), `"graph_ready":true`) {
			t.Fatalf("boot is not graph-ready; logs:\n%s", logs.String())
		}
		wantCount := fmt.Sprintf(`"repository_count":%d`, statusGraphCount(graphCtx, t, raw))
		indexed, stub := statusGraphByState(graphCtx, t, raw)
		body := bootScannerIdentical(b.handler, "key", "/api/v0/status/index", "").Body.String()
		for _, want := range []string{
			wantCount,
			fmt.Sprintf(`"repository_count_by_state":{"indexed":%d,"stub":%d}`, indexed, stub),
			`"repository_retirements":`,
			`"counts_by_state":{"complete":1,"pending":1}`,
			`"oldest_pending_age_seconds"`,
			`"last_completed_at"`,
		} {
			if !strings.Contains(body, want) {
				t.Errorf("seeded index lacks %s: %.800s", want, body)
			}
		}
		requireStatusRecordedCensus(t, recorder)
	})
	t.Run("summary reader on", func(t *testing.T) {
		gated := statusGraphGates(neoURI, neoUser, neoPass)
		gated[statusSummaryReadEnv] = "true"
		gated[statusSummaryStaleEnv] = "90s"
		ref := statusGraphReferenceMux(t, ownerDB, recorder, gated)
		requireStatusSnapshotMatrix(t, db, reader, ref, statusIndexLiveInputs, gated)
	})
	t.Run("graph verdict bridge", func(t *testing.T) {
		// A status adapter whose driver reports connectivity
		// unavailability, over the live owner store: the library
		// must claim the retryable 503 backend_unavailable through
		// the adapter's verdict bridge, never the fixed 500.
		down := &fakeGraphFactory{runErr: &graphread.ReadError{Sentinel: apilibadmin.ErrGraphUnavailable, Reason: "connectivity"}}
		adapter, err := graphread.NewStatusRunner(down, fakeStatusGraphConfig(t))
		if err != nil {
			t.Fatalf("NewStatusRunner: %v", err)
		}
		mux := statusGraphReferenceMux(t, ownerDB, adapter, nil)
		rec := bootScannerIdentical(mux, "key", "/api/v0/status/index", api.EnvelopeMIME)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "backend_unavailable") {
			t.Errorf("bridge leg = %d %.400q, want the claimed 503 backend_unavailable, never the 500", rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "index status repository count failed") {
			t.Errorf("bridge leg fell through to the fixed 500 shape: %.400q", rec.Body.String())
		}
	})
	t.Run("graph neutrality live", func(t *testing.T) {
		plain := statusGraphReferenceMux(t, ownerDB, nil, nil)
		b, _ := bootRetireLane(t, statusLiveEnv(db.roleDSN(reader, "auto"), gates))
		for _, target := range []string{"/api/v0/status/governance", "/api/v0/status/pipeline", "/api/v0/status/collectors"} {
			want := bootScannerIdentical(plain, "key", target, "")
			got := bootScannerIdentical(b.handler, "key", target, "")
			assertStatusParity(t, "neutral "+target, got, want, map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true})
		}
	})
	t.Run("least privilege", func(t *testing.T) {
		// Since #889 the reader holds the cohesive
		// pgpools.ReadGrants() union, so the retirements read
		// columns (repo_id, scope_id among them) read
		// legitimately; the denied set is the credential columns
		// no read census carries, the still-ungranted
		// actor_id_hash (which also keeps the star denied), and
		// writes.
		requireStatusLeastPrivilege(t, db, reader,
			[]string{
				`SELECT state, readmitted_at, requested_at, retired_at FROM repository_retirements`,
				`SELECT payload FROM ingestion_scopes`,
			},
			[]string{
				`SELECT password_hash FROM identity_local_credentials`,
				`SELECT sealed_credential FROM identity_bootstrap_credentials`,
				`SELECT session_hash FROM browser_sessions`,
				`SELECT actor_id_hash FROM repository_retirements`,
				`SELECT * FROM repository_retirements`,
				`INSERT INTO repository_retirements DEFAULT VALUES`,
				`DELETE FROM repository_retirements`,
			})
	})
	t.Run("column necessity", func(t *testing.T) {
		requireStatusSnapshotColumnDrops(t, db, manifest, probeRows, []struct{ table, column string }{
			{"repository_retirements", "state"},
			{"repository_retirements", "requested_at"},
		}, targets)
	})
	t.Run("grant revoked after boot", func(t *testing.T) {
		requireStatusGraphRevokedAfterBoot(t, db, reader, gates, "repository_retirements", "state", "/api/v0/status/index")
	})
	t.Run("graph down at boot", func(t *testing.T) {
		requireStatusGraphDown(t, db, reader, statusGraphGates("bolt://127.0.0.1:1", neoUser, neoPass), targets)
	})
	t.Run("graph credential refused", func(t *testing.T) {
		requireStatusGraphDown(t, db, reader, statusGraphGates(neoURI, neoUser, "wrong-password"), targets)
	})
	t.Run("store down", func(t *testing.T) { requireStatusSnapshotDeadDSN(t, targets) })
	t.Run("off rollback", func(t *testing.T) {
		requireStatusSnapshotOffRollback(t, db, reader, targets)
		// With the flag off the graph pool never opens either,
		// even with the graph environment fully set.
		env := statusLiveEnv("", nil)
		b, _ := bootRetireLane(t, env)
		if b.statusGraph.runner != nil || slices.Contains(closerNames(b), statusGraphPoolCloser) {
			t.Errorf("flag off opened the status graph pool (closers %v)", closerNames(b))
		}
	})
	// Last: the scaled seed must not disturb the legs above.
	t.Run("scaled measurement", func(t *testing.T) {
		requireStatusIndexScaled(t, db, reader, raw, graphCtx, reference, gates)
	})
}

// TestStatusGraphProbeDeadlineBounded pins that the boot probe
// context outlives the runner's own read timeout, so a slow graph
// is judged by the runner's verdict rather than cut by the probe.
func TestStatusGraphProbeDeadlineBounded(t *testing.T) {
	t.Parallel()

	if statusGraphProbeTimeout <= graphread.ReadTimeout {
		t.Fatalf("probe timeout %s must exceed the runner read timeout %s", statusGraphProbeTimeout, graphread.ReadTimeout)
	}
	if err := probeStatusGraph(context.Background(), fakeBootGraphQuery{}); err != nil {
		t.Fatalf("probe over a healthy fake: %v", err)
	}
	if got := statusGraphProbeReason(errors.New("x")); got != "failed" {
		t.Errorf("unreasoned failure reason = %q, want failed", got)
	}
}
