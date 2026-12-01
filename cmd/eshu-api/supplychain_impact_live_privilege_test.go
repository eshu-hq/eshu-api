// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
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
		`SELECT singleton FROM supply_chain_impact_winners_materialization`,
		`SELECT contract_hash FROM supply_chain_impact_winners_materialization`,
		`SELECT count(*) FROM supply_chain_impact_winners_dirty_log`,
		`SELECT count(*) FROM supply_chain_impact_scope_pass_state`,
		`SELECT stable_fact_key FROM fact_records`,
		`SELECT updated_at FROM graph_node_owner`,
		`SELECT mode FROM collector_instances`,
		`SELECT scan_scope_id FROM scanner_image_result_fact_classifications`,
		`SELECT system_identifier FROM eshu_security.role_policy_state`,
		`SELECT count(*) FROM eshu_security.role_contracts`,
		`SELECT display_handle_hash FROM tenants`,
		`SELECT count(*) FROM workflow_work_items`,
	}
	for _, table := range []string{"supply_chain_impact_canonical_winners", "supply_chain_impact_finding_supports"} {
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

// impactNecessityColumns enumerates every census column this leaf
// added: the new objects' columns plus the widened rows'
// additions, read back out of the manifest so a widened census
// sweeps its own additions.
func impactNecessityColumns(t *testing.T) []struct{ schema, table, column string } {
	t.Helper()
	newObjects := map[string]bool{
		"graph_node_owner": true, "package_manifest_consumption_key_backfill_markers": true,
		"package_manifest_consumption_key_dirty_scopes": true, "package_manifest_consumption_keys": true,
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
		"ingestion_scopes":    {"source_key", "status"},
		"supply_chain_impact_finding_supports": {
			"advisory_id", "canonical_key", "cve_id", "detection_profile", "ecosystem",
			"finding_id", "has_payload_finding_id", "image_ref", "impact_status",
			"key_presence", "match_reason", "observed_version", "package_id",
			"priority_bucket", "priority_score", "severity_bucket", "source_confidence",
			"stable_fact_key", "subject_digest", "suppression_state",
		},
	}
	var out []struct{ schema, table, column string }
	for _, g := range supplyread.Grants() {
		switch {
		case newObjects[g.Table]:
			for _, c := range g.Columns {
				out = append(out, struct{ schema, table, column string }{g.Schema, g.Table, c})
			}
		case widened[g.Table] != nil:
			for _, c := range widened[g.Table] {
				if !slices.Contains(g.Columns, c) {
					t.Fatalf("manifest %s row lacks this leaf's column %q", g.Table, c)
				}
				out = append(out, struct{ schema, table, column string }{g.Schema, g.Table, c})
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
// so it cannot ride TestSupplyChainImpactLive's database.
func TestSupplyChainImpactColumnNecessityLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the supply-chain impact necessity proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	reader := db.createLoginRole(t, "sin", slices.Concat(supplyread.Grants(), coreserve.AdminMutationSchemaProbeGrants()))
	seedImpactLive(t, db)
	requireImpactColumnNecessity(t, db, reader)
}

// requireImpactColumnNecessity proves every column this leaf
// added is necessary at serve level (the container sweep's
// argument): revoke one column and some real target must answer
// differently. Targets span both gate muxes over the reader's own
// pool so legacy, winners, supplement, image, aggregate, grouped,
// explain, readiness, and cloud-probe statements all parse-check.
func requireImpactColumnNecessity(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	roleDB, err := sql.Open("pgx", db.roleDSN(reader, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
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
	baseline := make([]outcome, len(targets))
	for i, tg := range targets {
		baseline[i] = serve(tg)
	}
	if baseline[0].code != http.StatusOK || !strings.Contains(baseline[0].body, "CVE-2024-0001") {
		t.Fatalf("baseline legacy findings = %d %q, want the seeded 200", baseline[0].code, baseline[0].body)
	}
	if baseline[1].code != http.StatusOK || !strings.Contains(baseline[1].body, "CVE-2024-0005") {
		t.Fatalf("baseline winners findings = %d %q, want the winners-only row", baseline[1].code, baseline[1].body)
	}

	columns := impactNecessityColumns(t)
	for _, cc := range columns {
		db.exec(t, fmt.Sprintf(`REVOKE SELECT (%q) ON TABLE "%s"."%s" FROM "%s"`, cc.column, cc.schema, cc.table, reader.name))
		degraded := false
		for i, tg := range targets {
			if got := serve(tg); got != baseline[i] {
				degraded = true
				break
			}
		}
		db.exec(t, fmt.Sprintf(`GRANT SELECT (%q) ON TABLE "%s"."%s" TO "%s"`, cc.column, cc.schema, cc.table, reader.name))
		if !degraded {
			t.Errorf("%s.%s.%s: every sweep target served byte-identically without the grant; the census grants a column nothing on the serve path reads",
				cc.schema, cc.table, cc.column)
			continue
		}
		if got := serve(targets[0]); got != baseline[0] {
			t.Fatalf("%s.%s.%s: baseline not restored after re-grant: %d %q", cc.schema, cc.table, cc.column, got.code, got.body)
		}
	}
	t.Logf("column necessity sweep: swept %d census columns", len(columns))
}
