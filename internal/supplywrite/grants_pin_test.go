// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// pinnedCensusSources pins, by sha256, the 15 core files the Grants
// census and the lane's execution rest on at the linked parent
// module (github.com/eshu-hq/eshu/go
// v0.0.0-20261204204624-96d23482bb2d, coreserve v0.8.2): the
// Upsert transaction and every helper whose SQL it executes (the
// streaming fact upsert with its guard lists, the projector
// enqueue and its wake notify), the mutation-store adapter and the route handler
// (auth judgment, validation, and the fixed store-error body), the
// serve wiring that builds the store from CoreServeDeps.DB, and
// the migrations defining the five census tables and the one
// invoker-rights trigger the census carries. coreserve exports no
// suppression-write manifest, so the dest manifest rests on having
// read exactly this code; any edit to a pinned file, a comment
// included, needs a reviewed re-census of grants.go and a re-pin
// of this file — the supplyread vocabulary-pin approach. The live
// proof (cmd/eshu-api/supplychain_suppressions_live_test.go) is
// the second guard: it serves the upsert as a role holding only
// Grants. Re-census at v0.6.2: exactly one pinned file moved,
// projector_queue_sql.go — Ack's activateProjectorGenerationQuery
// gained committed_lsn (migration 404); Ack never executes on the
// Upsert path (which only enqueues), so grants.go is unchanged.
// Re-census at v0.8.1: projector_queue.go moved — Enqueue now
// sends pg_notify through wake.NotifyProjector after an insert,
// in the same transaction (wake/notify.go and wake/channels.go
// pinned here). pg_notify needs only PostgreSQL's default PUBLIC
// EXECUTE, so grants.go gains no row. Re-census at v0.8.2:
// projector_queue.go and projector_queue_sql.go moved — the claim
// fence on Heartbeat, the retries, Fail and Ack now names
// work_item_id (#11185); Enqueue and its SQL are unchanged and the
// Upsert path runs no fenced statement, so grants.go is unchanged.
// v0.9.12: serve_router.go added Security mount on APIRouter (v0.9.11 added TerraformCatalog;
// SuppressionMutation unchanged).
var pinnedCensusSources = map[string]string{
	"internal/storage/postgres/vulnerability_suppression_store.go":              "112f45cc4701283bfb9da2897b1667c00ee68ef25170c43a3b86179783e96d8c",
	"internal/storage/postgres/facts_streaming.go":                              "0994bf7b89b9c96d0130609c7d7684eae66a98ebc85eb0eea6074cf0def4be2a",
	"internal/storage/postgres/unchanged_guard.go":                              "7e43293b9b4c784d4f7453b976e9720421302db81a427a2d4d57924b4840bfc0",
	"internal/storage/postgres/projector_queue.go":                              "45a9c6cc2055e39a47efc40991e529a2f5a577b84bf92c05ebf506ac4188240b",
	"internal/storage/postgres/wake/notify.go":                                  "ce3db8112ae54ef0b74184f5905077279350b50e1c53faf65917dacc05438c5d",
	"internal/storage/postgres/wake/channels.go":                                "9080d3ddd12e39d58cb29671532e181674f5a113e3b681f902ba0932a083687d",
	"internal/storage/postgres/projector_queue_sql.go":                          "7cca0fd37e8769f2d60a7bffa93c91eca17768eefebf14b1e2007fbc047173b3",
	"internal/query/supply/chain/impact/suppression_mutation_postgres.go":       "7830f99c7b2fbee17112cfea745b40208734038d5db90edf405457c569555cab",
	"internal/query/supply/chain/suppression_mutation.go":                       "90ee9f20149ac8d36883db5c5db33adf9df65c6552573f6ad9317e0544a016d5",
	"internal/query/serve_router.go":                                            "acf1748d2c87aabed65c79f89a2fa6d5b9ea5554841533a595cdc67910336e0a",
	"internal/storage/postgres/migrations/001_ingestion_scopes.sql":             "054ebcb810faf78c693141834892781be1ce4d22268bed154c16bd5cc9e3dc1b",
	"internal/storage/postgres/migrations/002_scope_generations.sql":            "74a1776523f3a14f27b53e42dc0275248f5774fcc8d4a88bd769922514f29de7",
	"internal/storage/postgres/migrations/003_fact_records.sql":                 "17e98ba4f72588f0913d2ed631e6699c24e52958674b367ca4b9218c1f2a47d1",
	"internal/storage/postgres/migrations/005_fact_work_items.sql":              "1ec8e11fcab1e34bc5655e2a0e72f7d30181d3f3a81e737a85e22adf416b61df",
	"internal/storage/postgres/migrations/130_projector_scope_claim_fences.sql": "b3045983192db8dd1272264ce5032266499bb5c8bdf2ada76ad4c45c834c4861",
}

// TestPinnedCensusSource fails when the linked core module's
// suppression write SQL differs from the source the grant census
// was taken against.
func TestPinnedCensusSource(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu/go").Output()
	if err != nil {
		t.Fatalf("locate the linked core module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	for rel, want := range pinnedCensusSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s at %s = %s, pinned %s: re-census grants.go against the new SQL", rel, version, got, want)
		}
	}
}
