// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// requireSecurityAlertsReadModelLegs proves the two #937 live paths against
// real PostgreSQL:
//  1. Primary materialized leg + NOT EXISTS suppression: adding an extra
//     fact_records row to an already-materialized active generation keeps
//     /count at 3 (NOT doubled or leaked from fact_records).
//  2. Unmaterialized active generation fallback leg: an active security_alert
//     generation with rows only in fact_records (zero rows in
//     security_alert_reconciliations_current) is included in /count and
//     /inventory.
//  3. Post-boot grant revocation on security_alert_reconciliations_current
//     fails /count and /inventory closed with 500.
func requireSecurityAlertsReadModelLegs(t *testing.T, db *retireLiveDB, reader liveRole) {
	t.Helper()
	now := time.Now().UTC()
	b, logs := bootRetireLane(t, supplyLiveEnv(db.roleDSN(reader, "auto"), nil))
	if !strings.Contains(logs.String(), `"store_ready":true`) {
		t.Fatalf("lane not store-ready; logs:\n%s", logs.String())
	}

	// 1. Primary NOT EXISTS suppression: insert a distinct fact_records-only
	// row into materialized (sec-scope, sec-scope-gen). Because
	// security_alert_reconciliations_current already holds rows for that
	// generation, NOT EXISTS must suppress fact_records so total stays 3.
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ('sec-rec-only-in-facts', 'sec-scope', 'sec-scope-gen', 'reducer_security_alert_reconciliation', 'sec-rec-only-in-facts', 'test', 'sec-rec-only-in-facts', 'high', $1, $1, '{"provider":"github","provider_alert_id":"99","provider_alert_number":99,"provider_state":"open","repository_id":"repo:acme/widgets","provider_repository_id":"security-alert:github:acme/widgets","package_id":"npm:lodash","cve_ids":["CVE-2026-9991"],"ghsa_ids":[],"reconciliation_status":"unmatched"}'::jsonb, fact_domain_family('reducer_security_alert_reconciliation'))`, now)
	defer db.exec(t, `DELETE FROM fact_records WHERE fact_id = 'sec-rec-only-in-facts'`)

	countSuppressed := bootScannerIdentical(b.handler, "key", secAlertsBase+"/count", "")
	if countSuppressed.Code != http.StatusOK ||
		!strings.Contains(countSuppressed.Body.String(), `"total_reconciliations":3`) ||
		strings.Contains(countSuppressed.Body.String(), `"unmatched"`) {
		t.Errorf("materialized generation leaked fact_records row: %d %s", countSuppressed.Code, countSuppressed.Body.String())
	}

	// 2. Unmaterialized active generation fallback leg: second security_alert
	// scope with rows only in fact_records and none in the read model table.
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key, observed_at, ingested_at, status, payload)
VALUES ('sec-scope-fallback', 'security_alert', 'test', 'sec-scope-fallback', 'test', 'p', $1, $1, 'active', '{}'::jsonb)`, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
VALUES ('sec-scope-fallback-gen', 'sec-scope-fallback', 'scheduled', $1, $1, 'active')`, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = 'sec-scope-fallback-gen' WHERE scope_id = 'sec-scope-fallback'`)
	db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, source_system, source_fact_key, source_confidence, observed_at, ingested_at, payload, domain_family)
VALUES ('sec-rec-fallback-1', 'sec-scope-fallback', 'sec-scope-fallback-gen', 'reducer_security_alert_reconciliation', 'sec-rec-fallback-1', 'test', 'sec-rec-fallback-1', 'high', $1, $1, '{"provider":"snyk","provider_alert_id":"77","provider_alert_number":77,"provider_state":"open","repository_id":"repo:acme/fallback","provider_repository_id":"security-alert:snyk:acme/fallback","package_id":"go:stdlib","cve_ids":["CVE-2026-7777"],"ghsa_ids":[],"reconciliation_status":"unmatched"}'::jsonb, fact_domain_family('reducer_security_alert_reconciliation'))`, now)
	defer func() {
		db.exec(t, `DELETE FROM fact_records WHERE fact_id = 'sec-rec-fallback-1'`)
		db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = NULL WHERE scope_id = 'sec-scope-fallback'`)
		db.exec(t, `DELETE FROM scope_generations WHERE generation_id = 'sec-scope-fallback-gen'`)
		db.exec(t, `DELETE FROM ingestion_scopes WHERE scope_id = 'sec-scope-fallback'`)
	}()

	countWithFallback := bootScannerIdentical(b.handler, "key", secAlertsBase+"/count", "")
	if countWithFallback.Code != http.StatusOK ||
		!strings.Contains(countWithFallback.Body.String(), `"total_reconciliations":4`) ||
		!strings.Contains(countWithFallback.Body.String(), `"snyk":1`) ||
		!strings.Contains(countWithFallback.Body.String(), `"unmatched":1`) {
		t.Errorf("unmaterialized fallback count = %d %s, want total=4 snyk=1 unmatched=1", countWithFallback.Code, countWithFallback.Body.String())
	}
	countFallbackCVE := bootScannerIdentical(b.handler, "key", secAlertsBase+"/count?cve_id=CVE-2026-7777", "")
	if countFallbackCVE.Code != http.StatusOK || !strings.Contains(countFallbackCVE.Body.String(), `"total_reconciliations":1`) {
		t.Errorf("unmaterialized fallback cve filter = %d %s, want total=1", countFallbackCVE.Code, countFallbackCVE.Body.String())
	}
	invFallback := bootScannerIdentical(b.handler, "key", secAlertsBase+"/inventory?group_by=provider", "")
	if invFallback.Code != http.StatusOK || !strings.Contains(invFallback.Body.String(), `"snyk"`) {
		t.Errorf("unmaterialized fallback inventory = %d %s, want snyk bucket", invFallback.Code, invFallback.Body.String())
	}

	// 3. Post-boot grant revocation on security_alert_reconciliations_current
	// must fail /count and /inventory closed with 500.
	db.exec(t, fmt.Sprintf(`REVOKE SELECT (reconciliation_status) ON TABLE "public"."security_alert_reconciliations_current" FROM "%s"`, reader.name))
	defer db.exec(t, fmt.Sprintf(`GRANT SELECT (reconciliation_status) ON TABLE "public"."security_alert_reconciliations_current" TO "%s"`, reader.name))
	for _, target := range []string{secAlertsBase + "/count", secAlertsBase + "/inventory?group_by=provider"} {
		rec := bootScannerIdentical(b.handler, "key", target, "")
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("revoke read model table %s = %d %s, want 500", target, rec.Code, rec.Body.String())
		}
	}
}
