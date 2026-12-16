// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
	"github.com/eshu-hq/eshu-api/internal/supplywrite"
)

const (
	suppLivePath  = "/api/v0/supply-chain/impact/suppressions"
	suppLiveScope = "operator:vulnerability_suppressions"
)

// suppressionLiveEnv is the flag-ON suppression environment over
// the writer DSN, with the read flag OFF and every sibling lane
// blanked, so only the writer lane wires (the both-flags leg
// overrides).
func suppressionLiveEnv(writerDSN string) map[string]string {
	env := supplyLiveEnv("", nil)
	env[api.SupplyChainComputeEnvVar] = ""
	env[api.SupplyChainSuppressionComputeEnvVar] = "true"
	env[supplywrite.DSNEnv] = writerDSN
	env[supplywrite.MaxConnsEnv] = ""
	return env
}

// suppBody renders one valid operator suppression POST body.
func suppBody(id, reason string) string {
	return fmt.Sprintf(`{"suppression_id":%q,"justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":%q,"scope":{"cve_id":"CVE-2026-0001"}}`, id, reason)
}

// suppPostLive sends one suppression POST with a pinned
// correlation ID, so error bodies are byte-comparable across
// serving paths.
func suppPostLive(handler http.Handler, key, target, body, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(body))
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	req.Header.Set("Content-Type", "application/json")
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	req.Header.Set("X-Correlation-ID", "boot-parity")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// suppGenerationID extracts generation_id from one upsert answer.
func suppGenerationID(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var out struct {
		GenerationID string `json:"generation_id"`
		Status       string `json:"status"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || out.GenerationID == "" {
		t.Fatalf("answer %d %q carries no generation_id (err %v)", rec.Code, rec.Body.String(), err)
	}
	return out.GenerationID
}

// suppCounts reads (generations, facts, work items) of the
// operator suppression scope as the fixture superuser.
func suppCounts(t *testing.T, db *retireLiveDB) (int, int, int) {
	t.Helper()
	return db.count(t, `SELECT count(*) FROM scope_generations WHERE scope_id = $1`, suppLiveScope),
		db.count(t, `SELECT count(*) FROM fact_records WHERE scope_id = $1`, suppLiveScope),
		db.count(t, `SELECT count(*) FROM fact_work_items WHERE scope_id = $1`, suppLiveScope)
}

// suppReset wipes the operator suppression scope (cascading to
// generations, facts, work items, and the claim fence) so a leg
// starts from the never-written state.
func suppReset(t *testing.T, db *retireLiveDB) {
	t.Helper()
	db.exec(t, `DELETE FROM ingestion_scopes WHERE scope_id = $1`, suppLiveScope)
}

// requireSuppressionDomainFamily proves the Stage 2B dual-write
// (eshu-hq/eshu#11944): every fact the suppression upsert writes
// carries domain_family = 'supply_chain' (the domain of its
// vulnerability.suppression fact kind), with no NULL left behind.
func requireSuppressionDomainFamily(t *testing.T, db *retireLiveDB, handler http.Handler) {
	t.Helper()
	suppReset(t, db)
	if rec := suppPostLive(handler, "key", suppLivePath, suppBody("dom-1", "first"), ""); rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %q, want 201", rec.Code, rec.Body.String())
	}
	distinct := db.count(t, `SELECT count(DISTINCT domain_family) FROM fact_records WHERE scope_id = $1`, suppLiveScope)
	nul := db.count(t, `SELECT count(*) FROM fact_records WHERE scope_id = $1 AND domain_family IS NULL`, suppLiveScope)
	if distinct != 1 || nul != 0 {
		t.Fatalf("domain_family distinct = %d, null = %d, want 1 and 0 (every fact dual-writes one domain)", distinct, nul)
	}
	var family string
	if err := db.admin.QueryRow(db.ctx, `SELECT domain_family FROM fact_records WHERE scope_id = $1 LIMIT 1`, suppLiveScope).Scan(&family); err != nil || family != "supply_chain" {
		t.Fatalf("domain_family = %q (%v), want supply_chain", family, err)
	}
}

// bootSuppressionLane boots the real build() over env and requires
// the suppression lane wired write-ready.
func bootSuppressionLane(t *testing.T, coreURL string, env map[string]string) *boot {
	t.Helper()
	b, logs := bootRetireLane(t, env)
	if !strings.Contains(logs.String(), `"msg":"supply-chain suppression compute lane wired","flag":"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE","write_ready":true`) {
		t.Fatalf("lane not wired write-ready; logs:\n%s", logs.String())
	}
	if !strings.Contains(logs.String(), `"role":"supply-chain suppression writer","verdict":"compatible"`) {
		t.Fatalf("probe did not pass; logs:\n%s", logs.String())
	}
	if b.supplyChainSuppressionWriter == nil || b.supplyChainSuppressionWriter.db == nil {
		t.Fatal("the writer pool did not open")
	}
	return b
}

// TestSupplyChainSuppressionsLive is the #443 P6 live proof: a
// role holding only the supplywrite manifest must serve the
// upsert byte-identically to the owner-backed mux, idempotently,
// atomically, and under scope-row-lock contention, with zero core
// contact. It needs ESHU_TEST_PG_DSN naming a superuser on a
// throwaway cluster; the necessity sweeps live in
// supplychain_suppressions_live_sweep_test.go.
func TestSupplyChainSuppressionsLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain suppressions proof needs a live database")
	}
	start := time.Now()
	t.Cleanup(func() {
		t.Logf("TestSupplyChainSuppressionsLive wall: %s", time.Since(start).Round(time.Millisecond))
	})
	db := newRetireLiveDB(t, base)
	manifest := supplywrite.Grants()
	probeRows := coreserve.AdminMutationSchemaProbeGrants()
	writer := db.createLoginRole(t, "supw", slices.Concat(manifest, probeRows))
	reader := db.createLoginRole(t, "supr", slices.Concat(supplyread.Grants(), probeRows))

	ownerDB, err := sql.Open("pgx", db.dsn("", "", nil))
	if err != nil {
		t.Fatalf("open owner pool: %v", err)
	}
	t.Cleanup(func() { _ = ownerDB.Close() })
	reference := supplyReferenceMux(t, ownerDB, nil)

	t.Run("coreserve probe cannot judge the census", func(t *testing.T) {
		_, err := coreserve.ProbeAdminMutationSchema(context.Background(), ownerDB, manifest)
		if !errors.Is(err, coreserve.ErrAdminMutationSchemaProbeInput) {
			t.Fatalf("ProbeAdminMutationSchema err = %v, want ErrAdminMutationSchemaProbeInput (the dest-owned probe's reason to exist)", err)
		}
	})

	b := bootSuppressionLane(t, "", suppressionLiveEnv(db.roleDSN(writer, "auto")))

	t.Run("idempotency and generations", func(t *testing.T) {
		suppReset(t, db)
		first := suppPostLive(b.handler, "key", suppLivePath, suppBody("supp-1", "first"), "")
		if first.Code != http.StatusCreated {
			t.Fatalf("create = %d %q, want 201", first.Code, first.Body.String())
		}
		gen1 := suppGenerationID(t, first)
		if g, f, w := suppCounts(t, db); g != 1 || f != 1 || w != 1 {
			t.Fatalf("after create counts = %d generations, %d facts, %d work items, want 1/1/1", g, f, w)
		}
		again := suppPostLive(b.handler, "key", suppLivePath, suppBody("supp-1", "first"), "")
		if again.Code != http.StatusOK || suppGenerationID(t, again) != gen1 {
			t.Fatalf("identical repeat = %d %q, want 200 unchanged in %s", again.Code, again.Body.String(), gen1)
		}
		if g, f, w := suppCounts(t, db); g != 1 || f != 1 || w != 1 {
			t.Fatalf("after repeat counts = %d/%d/%d, want unchanged 1/1/1 (single generation, single work item)", g, f, w)
		}
		mutated := suppPostLive(b.handler, "key", suppLivePath, suppBody("supp-1", "changed"), "")
		gen2 := suppGenerationID(t, mutated)
		if mutated.Code != http.StatusCreated || gen2 == gen1 {
			t.Fatalf("mutated payload = %d %q, want 201 in a new generation", mutated.Code, mutated.Body.String())
		}
		if g, f, w := suppCounts(t, db); g != 2 || f != 2 || w != 2 {
			t.Fatalf("after mutation counts = %d/%d/%d, want 2/2/2", g, f, w)
		}
		second := suppPostLive(b.handler, "key", suppLivePath, suppBody("supp-2", "second"), "")
		gen3 := suppGenerationID(t, second)
		if second.Code != http.StatusCreated {
			t.Fatalf("second suppression = %d %q, want 201", second.Code, second.Body.String())
		}
		if n := db.count(t, `SELECT count(*) FROM fact_records WHERE scope_id = $1 AND generation_id = $2`, suppLiveScope, gen3); n != 2 {
			t.Fatalf("facts in the newest generation = %d, want the full set of 2", n)
		}
	})

	t.Run("domain family dual-write", func(t *testing.T) { requireSuppressionDomainFamily(t, db, b.handler) })
	t.Run("projector wake notify", func(t *testing.T) { requireSuppressionProjectorWake(t, db, b.handler) })
	t.Run("differential parity", func(t *testing.T) { requireSuppressionParity(t, db, b.handler, reference) })
	t.Run("auth legs", func(t *testing.T) { requireSuppressionAuthLegs(t, db, writer, ownerDB, b.handler) })

	t.Run("single transaction atomicity", func(t *testing.T) {
		suppReset(t, db)
		if rec := suppPostLive(b.handler, "key", suppLivePath, suppBody("atom-1", "seed"), ""); rec.Code != http.StatusCreated {
			t.Fatalf("seed create = %d %q, want 201", rec.Code, rec.Body.String())
		}
		g0, f0, w0 := suppCounts(t, db)
		// Inject failure at the enqueue, the transaction's last
		// write: the generation and fact inserts ahead of it must
		// roll back with it.
		db.exec(t, fmt.Sprintf(`REVOKE INSERT (work_item_id) ON TABLE "public"."fact_work_items" FROM "%s"`, writer.name))
		defer db.exec(t, fmt.Sprintf(`GRANT INSERT (work_item_id) ON TABLE "public"."fact_work_items" TO "%s"`, writer.name))
		rec := suppPostLive(b.handler, "key", suppLivePath, suppBody("atom-2", "doomed"), "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
			t.Fatalf("injected failure = %d %q, want the library fixed-body 500", rec.Code, rec.Body.String())
		}
		if g, f, w := suppCounts(t, db); g != g0 || f != f0 || w != w0 {
			t.Fatalf("after rollback counts = %d/%d/%d, want the pre-failure %d/%d/%d (no partial generation, facts, or queue)", g, f, w, g0, f0, w0)
		}
		db.exec(t, fmt.Sprintf(`GRANT INSERT (work_item_id) ON TABLE "public"."fact_work_items" TO "%s"`, writer.name))
		if rec := suppPostLive(b.handler, "key", suppLivePath, suppBody("atom-2", "doomed"), ""); rec.Code != http.StatusCreated {
			t.Fatalf("retry after re-grant = %d %q, want 201", rec.Code, rec.Body.String())
		}
	})

	t.Run("contention", func(t *testing.T) { requireSuppressionContention(t, db, b.handler) })
	t.Run("least privilege", func(t *testing.T) { requireSuppressionLeastPrivilege(t, db, writer, reader) })
	t.Run("probe necessity sweep", func(t *testing.T) { requireSuppressionProbeSweep(t, db, manifest, probeRows) })
	t.Run("execution necessity sweep", func(t *testing.T) { requireSuppressionExecutionSweep(t, db, writer, manifest, b.handler) })

	t.Run("store down after boot", func(t *testing.T) {
		suppReset(t, db)
		b2 := bootSuppressionLane(t, "", suppressionLiveEnv(db.roleDSN(writer, "auto")))
		if rec := suppPostLive(b2.handler, "key", suppLivePath, suppBody("down-1", "alive"), ""); rec.Code != http.StatusCreated {
			t.Fatalf("pre-down create = %d %q, want 201", rec.Code, rec.Body.String())
		}
		_ = b2.supplyChainSuppressionWriter.db.Close()
		rec := suppPostLive(b2.handler, "key", suppLivePath, suppBody("down-2", "down"), "")
		if rec.Code != http.StatusInternalServerError || !strings.Contains(rec.Body.String(), "persist vulnerability suppression") {
			t.Fatalf("store down = %d %q, want the library fixed-body 500 verbatim", rec.Code, rec.Body.String())
		}
	})

	t.Run("both flags on", func(t *testing.T) {
		suppReset(t, db)
		env := suppressionLiveEnv(db.roleDSN(writer, "auto"))
		env[api.SupplyChainComputeEnvVar] = "true"
		env[supplyread.DSNEnv] = db.roleDSN(reader, "auto")
		b3 := bootSuppressionLane(t, "", env)
		if rec := bootScannerIdentical(b3.handler, "key", "/api/v0/supply-chain/vulnerability-scanner/contract", ""); rec.Code != http.StatusOK {
			t.Fatalf("scanner with both flags = %d %q, want the local contract", rec.Code, rec.Body.String())
		}
		if rec := suppPostLive(b3.handler, "key", suppLivePath, suppBody("both-1", "both"), ""); rec.Code != http.StatusCreated {
			t.Fatalf("suppression with both flags = %d %q, want 201", rec.Code, rec.Body.String())
		}
	})

	t.Run("off rollback", func(t *testing.T) {
		var coreHits atomic.Int64
		relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			coreHits.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"relayed":true}`)
		}))
		defer relay.Close()
		env := suppressionLiveEnv(db.roleDSN(writer, "auto"))
		env[api.SupplyChainSuppressionComputeEnvVar] = ""
		b4, _ := bootRetireLane(t, env)
		if b4.supplyChainSuppressionWriter.db != nil || slices.Contains(closerNames(b4), supplyChainSuppressionWritePoolCloser) {
			t.Fatal("flag off opened the writer pool (writer env must stay unread)")
		}
		for _, target := range []string{suppLivePath, suppLivePath + "/"} {
			got := suppPostLive(b4.handler, "key", target, suppBody("off-1", "off"), "")
			if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "unconfigured") || coreHits.Load() != 0 {
				t.Errorf("OFF %s = %d %s hits %d, want fail-closed 503 unconfigured / 0", target, got.Code, got.Body.String(), coreHits.Load())
			}
		}
	})
}

// suppParityInputs is the differential sequence: run in order
// against a freshly reset scope on each side, since upserts move
// state. Generation ids are content hashes, so identical
// sequences produce identical bodies on both sides.
var suppParityInputs = []struct {
	name   string
	target string
	body   string
	accept string
}{
	{"create", suppLivePath, suppBody("par-1", "first"), ""},
	{"create envelope repeat", suppLivePath, suppBody("par-1", "first"), api.EnvelopeMIME},
	{"mutated", suppLivePath, suppBody("par-1", "changed"), ""},
	{"second suppression", suppLivePath, suppBody("par-2", "second"), ""},
	{"unknown field", suppLivePath, `{"suppression_id":"par-3","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"},"dry_run":true}`, ""},
	{"bad justification", suppLivePath, `{"suppression_id":"par-3","justification":"whatever","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"undiscoverable scope", suppLivePath, `{"suppression_id":"par-3","justification":"accepted_risk","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"workload_id":"deploy/web"}}`, ""},
	{"ignored without expires", suppLivePath, `{"suppression_id":"par-3","justification":"ignored","authored_at":"2026-01-01T00:00:00Z","reason":"r","scope":{"cve_id":"CVE-1"}}`, ""},
	{"malformed json", suppLivePath, `{"suppression_id":`, ""},
	{"trailing slash", suppLivePath + "/", suppBody("par-4", "slash"), ""},
}

// requireSuppressionParity runs the parity sequence on dest and on
// the owner-backed reference from the same reset state and
// requires byte-identical answers per step.
func requireSuppressionParity(t *testing.T, db *retireLiveDB, dest, reference http.Handler) {
	t.Helper()
	skip := map[string]bool{"Deprecation": true, "Sunset": true, "X-Correlation-Id": true}
	run := func(handler http.Handler) []*httptest.ResponseRecorder {
		suppReset(t, db)
		out := make([]*httptest.ResponseRecorder, 0, len(suppParityInputs))
		for _, in := range suppParityInputs {
			out = append(out, suppPostLive(handler, "key", in.target, in.body, in.accept))
		}
		return out
	}
	got := run(dest)
	want := run(reference)
	for i, in := range suppParityInputs {
		assertBootScannerParity(t, "parity "+in.name, got[i], want[i], skip)
	}
	if got[0].Code != http.StatusCreated || got[1].Code != http.StatusOK {
		t.Fatalf("sequence head = %d then %d, want 201 created then 200 unchanged", got[0].Code, got[1].Code)
	}
}
