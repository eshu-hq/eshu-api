// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

// requireImpactLeastPrivilege proves the shared reader role holds
// exactly the accumulated union census for the impact surfaces:
// every granted column read in the manifest succeeds, and reads
// past the union — ungranted winner/support excess, unused
// authority bookkeeping, and maintainer state — are denied.
func requireImpactLeastPrivilege(t *testing.T, db *retireLiveDB, r liveRole) {
	t.Helper()
	for _, g := range supplyread.Grants() {
		if g.Table == "" {
			continue
		}
		var cols []string
		for _, c := range g.Columns {
			cols = append(cols, fmt.Sprintf("%q", c))
		}
		q := fmt.Sprintf(`SELECT %s FROM "%s"."%s"`, strings.Join(cols, ", "), g.Schema, g.Table)
		if got := db.sqlStateAs(t, r, q); got != "" {
			t.Fatalf("granted read %s = %s, want success", q, got)
		}
	}
	denied := []string{
		`SELECT source_count FROM supply_chain_impact_canonical_winners`,
		`SELECT service_ids FROM supply_chain_impact_canonical_winners`,
		`SELECT materialized_at FROM supply_chain_impact_canonical_winners`,
		`SELECT * FROM supply_chain_impact_canonical_winners`,
		`SELECT * FROM supply_chain_impact_finding_supports_backfill`,
		`SELECT cursor_scope_id FROM supply_chain_impact_finding_supports_backfill`,
		// singleton joined the census at coreserve v0.6.2 (the
		// sharded watermark read filters on it), so this table's
		// excess-column denial rides contract_hash alone.
		`SELECT contract_hash FROM supply_chain_impact_winners_materialization`,
		// No winners-ON leg reads the widened watermark row whole.
		`SELECT * FROM supply_chain_impact_winners_materialization`,
		`SELECT count(*) FROM supply_chain_impact_winners_dirty_log`,
		`SELECT count(*) FROM supply_chain_impact_scope_pass_state`,
		// fact_records holds all 18 columns (including domain_family)
		// because Graph != nil enables runtime environment evidence
		// SELECT fact.*; excess-column denial rides content_files instead.
		`SELECT template_dialect FROM content_files`,
		`SELECT * FROM content_files`,
		`SELECT updated_at FROM graph_node_owner`,
		`SELECT mode FROM collector_instances`,
		`SELECT scan_scope_id FROM scanner_image_result_fact_classifications`,
		`SELECT system_identifier FROM eshu_security.role_policy_state`,
		`SELECT count(*) FROM eshu_security.role_contracts`,
		`SELECT display_handle_hash FROM tenants`,
		// workflow_work_items joined the union census with
		// L-SECALERT (the classifier reads it), so the denied
		// probe rides container_image_identity_support_sets:
		// never granted across the whole union, never read by
		// any landed leaf.
		`SELECT count(*) FROM container_image_identity_support_sets`,
		// kubernetes_live_objects_current (#12920/#12947) grants only the 9
		// namespace-environment columns; bookkeeping and non-Namespace columns
		// stay denied.
		`SELECT uid FROM kubernetes_live_objects_current`,
		`SELECT fencing_token FROM kubernetes_live_objects_current`,
		`SELECT generation_id FROM kubernetes_live_objects_current`,
		`SELECT environment FROM kubernetes_live_objects_current`,
		`SELECT updated_at FROM kubernetes_live_objects_current`,
		`SELECT * FROM kubernetes_live_objects_current`,
	}
	for _, table := range []string{"supply_chain_impact_canonical_winners", "supply_chain_impact_finding_supports", "kubernetes_live_objects_current"} {
		denied = append(denied,
			`INSERT INTO `+table+` DEFAULT VALUES`,
			`DELETE FROM `+table,
			`TRUNCATE `+table)
	}
	for _, q := range denied {
		if got := db.sqlStateAs(t, r, q); got != sqlStateDenied {
			t.Errorf("%s as the reader = %q, want %s", q, got, sqlStateDenied)
		}
	}
}

// impactNecessityColumn is one census column under sweep.
type impactNecessityColumn struct{ schema, table, column string }

// impactNecessityColumns enumerates every census column this leaf
// added: the new objects' columns plus the widened rows'
// additions, read back out of the manifest so a widened census
// sweeps its own additions.
func impactNecessityColumns(t *testing.T) []impactNecessityColumn {
	t.Helper()
	newObjects := map[string]bool{
		"graph_node_owner": true, "kubernetes_live_objects_current": true,
		"package_manifest_consumption_key_backfill_markers": true,
		"package_manifest_consumption_key_dirty_scopes":     true, "package_manifest_consumption_keys": true,
		"package_registry_identity_keys": true, "role_policy_state": true,
		"scanner_authority_epochs":                   true,
		"scanner_image_result_advisory_dependencies": true, "scanner_image_result_evidence_associations": true,
		"scanner_image_result_fact_associations": true, "scanner_image_result_fact_classifications": true,
		"scanner_image_scan_fact_associations": true, "scanner_image_scan_results": true,
		"scanner_image_target_attempts": true, "scanner_image_target_sources": true,
		"scanner_image_targets": true, "scanner_running_image_active_scopes": true,
		"scanner_running_image_generations": true, "scanner_running_image_observations": true,
		"scanner_running_image_producer_grants": true, "scanner_static_impact_finding_authority_revisions": true,
		"scanner_static_impact_public_advisory_evidence": true,
		"supply_chain_impact_canonical_winners":          true, "supply_chain_impact_winners_materialization": true,
		"tenant_scope_grants": true, "tenants": true,
		"vulnerability_source_state_packages": true, "vulnerability_source_states": true,
		"workflow_runs": true, "workspaces": true,
	}
	widened := map[string][]string{
		"collector_instances": {"claims_enabled", "configuration", "instance_id"},
		"ingestion_scopes":    {"collector_kind", "source_key", "status"},
		"supply_chain_impact_finding_supports": {
			"advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem",
			"finding_id", "has_payload_finding_id", "image_ref", "impact_status",
			"key_presence", "match_reason", "observed_version", "package_id",
			"priority_bucket", "priority_score", "severity_bucket", "source_confidence",
			"stable_fact_key", "subject_digest", "suppression_state",
		},
	}
	var out []impactNecessityColumn
	for _, g := range supplyread.Grants() {
		switch {
		case newObjects[g.Table]:
			for _, c := range g.Columns {
				out = append(out, impactNecessityColumn{g.Schema, g.Table, c})
			}
		case widened[g.Table] != nil:
			for _, c := range widened[g.Table] {
				if !slices.Contains(g.Columns, c) {
					t.Fatalf("manifest %s row lacks this leaf's column %q", g.Table, c)
				}
				out = append(out, impactNecessityColumn{g.Schema, g.Table, c})
			}
		}
	}
	if len(out) == 0 {
		t.Fatal("necessity sweep enumerated no columns")
	}
	return out
}

// TestSupplyChainImpactColumnNecessityLive is the necessity
// sweep over its own scratch database: at this leaf's column
// count the sweep alone approaches the shared fixture deadline,
// so it cannot ride TestSupplyChainImpactLive's database. The
// live-postgres-supplychain-sweeps CI job runs it alone and
// fails on a skip.
func TestSupplyChainImpactColumnNecessityLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain impact necessity proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	requireImpactColumnNecessity(t, db)
}

// impactNecessityShardCount bounds the sweep's parallelism:
// one shard per independent reader role (see
// requireImpactColumnNecessity), sized to the cores the test
// process may use and capped where more shards would spend
// their gain re-serving baselines.
func impactNecessityShardCount() int {
	return min(12, max(1, runtime.GOMAXPROCS(0)))
}

// requireImpactColumnNecessity proves every column this leaf
// added is necessary at serve level (the container sweep's
// argument): revoke one column and some real target must answer
// differently. Targets span both gate muxes over the reader's own
// pool so legacy, winners, supplement, image, aggregate, grouped,
// explain, readiness, and cloud-probe statements all parse-check.
//
// The proof is per column and unchanged by the sharding: each
// shard owns a reader role holding the full census, a role pool,
// and both gate muxes, and sweeps its columns sequentially
// (revoke, serve until a target degrades, regrant). Shards run
// in parallel only because a revoke on one role cannot move a
// serve on another. Sequentially this sweep
// measured past the fixture's 4-minute deadline (and left no
// headroom in its lane's 5-minute binary budget); sharded it
// pays the same per-column serves concurrently over
// independent backends.
func requireImpactColumnNecessity(t *testing.T, db *retireLiveDB) {
	t.Helper()
	seedImpactLive(t, db)
	// Pin the winners watermark an hour ahead: the aggregate
	// guard refuses winners routes once it ages past the
	// 2-minute freshness window, so a sweep that crosses the
	// window mid-run flips those targets for reasons unrelated
	// to any revoke and counterfeits a degrade for every column
	// swept after the flip (observed: the sequential sweep
	// crossed it, which masked the planner-eliminated columns
	// exempted below).
	db.exec(t, `UPDATE supply_chain_impact_winners_materialization SET materialized_at = now() + interval '1 hour'`)
	columns := impactNecessityColumns(t)
	exempt := requireImpactNecessityExemptionsCurrent(t, columns)
	grants := slices.Concat(supplyread.Grants(), coreserve.AdminMutationSchemaProbeGrants())
	shards := impactNecessityShards(columns, impactNecessityShardCount())
	t.Logf("column necessity sweep: %d census columns in %d shards (%d planner-eliminated exemptions)", len(columns), len(shards), exempt)
	// Hints are shared across shards: round-robin dealing splits
	// every table across all shards, so a per-shard hint map made
	// each shard pay the un-hinted full target scan for its first
	// column of every table. The hint only orders probes — a
	// column is still judged unnecessary only after every target
	// served byte-identically — so sharing the learned order
	// cannot change a verdict, only reach it sooner.
	hints := &impactNecessityHints{byTable: map[string][]int{}}
	for i, shard := range shards {
		reader := db.createLoginRole(t, fmt.Sprintf("sin%d", i), grants)
		t.Run(fmt.Sprintf("shard-%d", i), func(t *testing.T) {
			t.Parallel()
			requireImpactColumnNecessityShard(t, db, reader, shard, hints)
		})
	}
}

// impactNecessityExempt names, column by column, the only
// census columns this sweep does not serve-prove: the two
// scanner_static_impact_* tables the static-authority EXISTS
// names. At the pin every executed statement substitutes the
// protected-reads marker closed, so that EXISTS sits behind a
// literal-true OR and the planner eliminates it before the
// privilege check (settled live on PG18, minimal analog and
// full sweep): no serve degrades when these grants are
// revoked, and claiming one would counterfeit the proof. They
// stay granted for the protected statement text the library
// ships alongside the executed one; if a later pin executes
// it, the digest pin forces a re-census and this exemption is
// revisited. The set is exact: a census widening of either
// table fails requireImpactNecessityExemptionsCurrent instead
// of sweeping (or silently exempting) the new column.
var impactNecessityExempt = map[string][]string{
	"scanner_static_impact_finding_authority_revisions": {
		"advisory_dependency_count", "finding_fact_id", "finding_payload_sha256",
		"impact_fencing_token", "impact_generation_id", "impact_scope_id",
		"pinned_database_identity", "pinned_role_policy_revision",
	},
	"scanner_static_impact_public_advisory_evidence": {
		"activation_epoch", "evidence_fact_id", "evidence_payload_sha256",
		"finding_fact_id", "generation_receipt_id", "impact_fencing_token",
		"registration_epoch", "registration_id",
	},
}

// requireImpactNecessityExemptionsCurrent fails unless the
// exempt set is exactly the swept columns of its tables, and
// returns the exemption count.
func requireImpactNecessityExemptionsCurrent(t *testing.T, columns []impactNecessityColumn) int {
	t.Helper()
	n := 0
	for table, cols := range impactNecessityExempt {
		var swept []string
		for _, cc := range columns {
			if cc.table == table {
				swept = append(swept, cc.column)
			}
		}
		slices.Sort(swept)
		want := slices.Sorted(slices.Values(cols))
		if !slices.Equal(swept, want) {
			t.Fatalf("%s: swept columns %v, exempt set %v: a census change to an exempt table needs a conscious exemption edit", table, swept, want)
		}
		n += len(cols)
	}
	return n
}

// impactNecessityShards partitions columns into at most n
// shards round-robin in manifest order. Per-column cost is
// dominated by which target first degrades, which clusters by
// table, so dealing columns across shards spreads the heavy
// tables evenly instead of stranding one shard with a whole
// expensive table group; a table split across shards stays
// cheap because the probe-order hints are shared (see
// impactNecessityHints).
func impactNecessityShards(columns []impactNecessityColumn, n int) [][]impactNecessityColumn {
	shards := make([][]impactNecessityColumn, n)
	for i, cc := range columns {
		shards[i%n] = append(shards[i%n], cc)
	}
	out := shards[:0]
	for _, shard := range shards {
		if len(shard) > 0 {
			out = append(out, shard)
		}
	}
	return out
}

// impactNecessityHints is the shards' shared probe-order
// memory: which targets degraded for a table's earlier columns.
type impactNecessityHints struct {
	mu      sync.Mutex
	byTable map[string][]int
}

// order returns the hinted target indices for key, in learned
// order.
func (h *impactNecessityHints) order(key string) []int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.byTable[key])
}

// learn records target as the leading probe for key.
func (h *impactNecessityHints) learn(key string, target int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Contains(h.byTable[key], target) {
		h.byTable[key] = append([]int{target}, h.byTable[key]...)
	}
}

// requireImpactColumnNecessityShard sweeps one shard's columns
// over its own role. The pool pins force_generic_plan:
// branches whose elimination depends on parameter values
// privilege-check only under a generic plan, so under auto a
// column's necessity would depend on how often this pool
// happened to execute the statement before the revoke (the
// plan-cache switch) — history, not proof. Target order per
// column is an adaptive hint only: targets that degraded an
// earlier column of the same table in any shard go first (they
// read that table, so they are the cheapest probe of the next
// one), then every remaining target
// in baseline order — a column is judged unnecessary only after
// every target served byte-identically, exactly as the fixed
// order judged. Restore after the regrant is proven by
// has_column_privilege as the role (the regrant itself is the
// only fact the next column's baseline needs; PostgreSQL
// rechecks column privileges per execution), and the shard
// closes by re-serving every target against its baseline, so a
// silently lost grant still fails the sweep.
func requireImpactColumnNecessityShard(t *testing.T, db *retireLiveDB, reader liveRole, columns []impactNecessityColumn, hints *impactNecessityHints) {
	t.Helper()
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "force_generic_plan"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	// The baseline/restore rounds serve concurrently (below), and
	// every shard does so at once: an unbounded pool per shard
	// outruns the cluster's max_connections and the surplus
	// serves fail as 500s, counterfeiting degraded baselines.
	roleDB.SetMaxOpenConns(4)
	roleDB.SetMaxIdleConns(4)
	defer func() { _ = roleDB.Close() }()
	off := supplyReferenceMux(t, roleDB, map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "false"})
	on := supplyReferenceMux(t, roleDB, map[string]string{supplyChainRollupGateEnv: "false", supplyChainWinnersGateEnv: "true"})

	type target struct {
		mux  http.Handler
		path string
	}
	targets := []target{
		{off, "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets"},
		{on, "/api/v0/supply-chain/impact/findings?limit=10&profile=comprehensive&include_suppressed=true&repository_id=repo:acme/widgets"},
		{on, "/api/v0/supply-chain/impact/findings?limit=10&cve_id=CVE-2024-0001"},
		{on, "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1"},
		{on, "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets"},
		{off, "/api/v0/supply-chain/impact/findings/count?repository_id=repo:acme/widgets"},
		{on, "/api/v0/supply-chain/impact/inventory?group_by=service_id"},
		{on, "/api/v0/supply-chain/impact/inventory?group_by=environment"},
		{off, "/api/v0/supply-chain/impact/inventory?group_by=severity"},
		{off, "/api/v0/supply-chain/impact/explain?finding_id=finding%3Aimp-f1"},
		{on, "/api/v0/supply-chain/impact/explain?finding_id=finding%3Aimp-f1"},
		{off, "/api/v0/supply-chain/impact/explain?cve_id=CVE-2024-0001&package_id=npm:lodash&repository_id=repo:acme/widgets"},
		{off, "/api/v0/supply-chain/impact/findings?limit=10&subject_digest=" + impactDigest},
		{off, "/api/v0/supply-chain/impact/findings?limit=10&image_ref=ghcr.io/acme/gadgets:1"},
	}
	type outcome struct {
		code int
		body string
	}
	serve := func(tg target) outcome {
		rec := bootScannerIdentical(tg.mux, "key", tg.path, "")
		return outcome{rec.Code, rec.Body.String()}
	}
	// Baseline and restore rounds serve every target under the
	// full census, where serves cannot interfere, so they run
	// concurrently; the revoke probes between them stay
	// sequential because the role's grants are the swept state.
	serveAll := func() []outcome {
		out := make([]outcome, len(targets))
		var wg sync.WaitGroup
		for i, tg := range targets {
			wg.Add(1)
			go func() { defer wg.Done(); out[i] = serve(tg) }()
		}
		wg.Wait()
		return out
	}
	baseline := serveAll()
	if baseline[0].code != http.StatusOK || !strings.Contains(baseline[0].body, "CVE-2024-0001") {
		t.Fatalf("baseline legacy findings = %d %q, want the seeded 200", baseline[0].code, baseline[0].body)
	}
	if baseline[1].code != http.StatusOK || !strings.Contains(baseline[1].body, "CVE-2024-0005") {
		t.Fatalf("baseline winners findings = %d %q, want the winners-only row", baseline[1].code, baseline[1].body)
	}

	order := func(cc impactNecessityColumn) []int {
		seen := map[int]bool{}
		var out []int
		for _, i := range hints.order(cc.schema + "." + cc.table) {
			if !seen[i] {
				seen[i] = true
				out = append(out, i)
			}
		}
		for i := range targets {
			if !seen[i] {
				out = append(out, i)
			}
		}
		return out
	}
	swept := 0
	for _, cc := range columns {
		if slices.Contains(impactNecessityExempt[cc.table], cc.column) {
			continue
		}
		swept++
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "%s"."%s" FROM "%s"`, cc.column, cc.schema, cc.table, reader.name))
		degradedAt := -1
		for _, i := range order(cc) {
			if got := serve(targets[i]); got != baseline[i] {
				degradedAt = i
				break
			}
		}
		db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "%s"."%s" TO "%s"`, cc.column, cc.schema, cc.table, reader.name))
		var restored bool
		if err := roleDB.QueryRowContext(db.ctx, `SELECT has_column_privilege($1, $2, 'SELECT')`, cc.schema+"."+cc.table, cc.column).Scan(&restored); err != nil || !restored {
			t.Fatalf("%s.%s.%s: re-grant not in force (restored=%v, err=%v)", cc.schema, cc.table, cc.column, restored, err)
		}
		if degradedAt < 0 {
			t.Errorf("%s.%s.%s: every sweep target served byte-identically without the grant; the census grants a column nothing on the serve path reads",
				cc.schema, cc.table, cc.column)
			continue
		}
		hints.learn(cc.schema+"."+cc.table, degradedAt)
	}
	for i, got := range serveAll() {
		if got != baseline[i] {
			t.Errorf("target %d not restored to baseline after the sweep: %d %q, want %d", i, got.code, got.body, baseline[i].code)
		}
	}
	t.Logf("column necessity sweep shard: swept %d of %d census columns", swept, len(columns))
}
