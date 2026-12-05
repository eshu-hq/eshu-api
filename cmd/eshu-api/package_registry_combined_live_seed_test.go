// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Seed, Neo4j/PG fixture, boot env, reference mux, and parity helpers for
// TestPackageRegistryCombinedLive (package-registry #248-#254 dual-store
// live proof, selected by the live-impact CI lane). The live env names
// stay inside TestPackageRegistryCombinedLive so checkLiveProofRegistration
// maps them to that top-level test.

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
	"github.com/neo4j/neo4j-go-driver/v5/neo4j"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/contentread"
	"github.com/eshu-hq/eshu-api/internal/findingsread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
	"github.com/eshu-hq/eshu-api/internal/impactread"
	"github.com/eshu-hq/eshu-api/internal/packageregistryread"
	"github.com/eshu-hq/eshu-api/internal/statusread"
	"github.com/eshu-hq/eshu-api/internal/supplyread"
)

const (
	pkgRegOwnershipKind   = "reducer_package_ownership_correlation"
	pkgRegConsumptionKind = "reducer_package_consumption_correlation"
	pkgRegPublicationKind = "reducer_package_publication_correlation"
)

// packageRegistryLiveSeed names every run-unique identifier planted in
// Neo4j and PostgreSQL so concurrent or repeated runs never collide.
type packageRegistryLiveSeed struct {
	sfx string

	regPub, regPriv, regPypi, regEmpty string
	pkgAlpha, pkgBeta, pkgGamma        string
	pkgEmpty                           string
	nameAlpha, nameBeta, nameGamma     string
	nameEmpty                          string
	verAlpha1, verAlpha2, verBeta1     string
	dep1, dep2                         string

	repoPaymentsID, repoPaymentsName   string
	repoBillingID, repoBillingName     string
	repoGraphOnlyID, repoGraphOnlyName string
	repoQuietID, repoQuietName         string

	scopePayments, scopeBilling, scopeQuiet string
	scopeCorr, scopePending                 string
	genActive, genStale, genPending         string

	factOwn, factPub, factConsBill, factConsGraph, factConsBeta string
	factStale, factTomb, factPending, factOtherKind             string
}

func newPackageRegistryLiveSeed(t *testing.T) *packageRegistryLiveSeed {
	t.Helper()
	sfx := liveHex(t, 4)
	return &packageRegistryLiveSeed{
		sfx:               sfx,
		regPub:            "pkgreg-pub-" + sfx + ".example",
		regPriv:           "pkgreg-priv-" + sfx + ".example",
		regPypi:           "pkgreg-pypi-" + sfx + ".example",
		regEmpty:          "pkgreg-empty-" + sfx + ".example",
		pkgAlpha:          "pkg:npm/pkgreg-alpha-" + sfx,
		pkgBeta:           "pkg:npm/pkgreg-beta-" + sfx,
		pkgGamma:          "pkg:pypi/pkgreg-gamma-" + sfx,
		pkgEmpty:          "pkg:gomod/pkgreg-empty-" + sfx,
		nameAlpha:         "pkgreg-alpha-" + sfx,
		nameBeta:          "pkgreg-beta-" + sfx,
		nameGamma:         "pkgreg-gamma-" + sfx,
		nameEmpty:         "pkgreg-empty-" + sfx,
		verAlpha1:         "pkg:npm/pkgreg-alpha-" + sfx + "@1.0.0",
		verAlpha2:         "pkg:npm/pkgreg-alpha-" + sfx + "@2.0.0",
		verBeta1:          "pkg:npm/pkgreg-beta-" + sfx + "@0.5.0",
		dep1:              "dep-" + sfx + "-01",
		dep2:              "dep-" + sfx + "-02",
		repoPaymentsID:    "repository:r_pkgreg_pay_" + sfx,
		repoPaymentsName:  "pkgreg-payments-" + sfx,
		repoBillingID:     "repository:r_pkgreg_bill_" + sfx,
		repoBillingName:   "pkgreg-billing-" + sfx,
		repoGraphOnlyID:   "repository:r_pkgreg_graph_" + sfx,
		repoGraphOnlyName: "pkgreg-graphonly-" + sfx,
		repoQuietID:       "repository:r_pkgreg_quiet_" + sfx,
		repoQuietName:     "pkgreg-quiet-" + sfx,
		scopePayments:     "scope-pkgreg-pay-" + sfx,
		scopeBilling:      "scope-pkgreg-bill-" + sfx,
		scopeQuiet:        "scope-pkgreg-quiet-" + sfx,
		scopeCorr:         "scope-pkgreg-corr-" + sfx,
		scopePending:      "scope-pkgreg-pend-" + sfx,
		genActive:         "gen-pkgreg-active-" + sfx,
		genStale:          "gen-pkgreg-stale-" + sfx,
		genPending:        "gen-pkgreg-pend-" + sfx,
		factOwn:           "prf-" + sfx + "-001",
		factPub:           "prf-" + sfx + "-002",
		factConsBill:      "prf-" + sfx + "-003",
		factConsGraph:     "prf-" + sfx + "-004",
		factConsBeta:      "prf-" + sfx + "-005",
		factStale:         "prf-" + sfx + "-000-stale",
		factTomb:          "prf-" + sfx + "-000-tomb",
		factPending:       "prf-" + sfx + "-000-pend",
		factOtherKind:     "prf-" + sfx + "-000-other",
	}
}

// seedPackageRegistryGraphLive plants Package, PackageVersion,
// PackageDependency, and graph-only Repository nodes in Neo4j and registers
// full DETACH DELETE cleanup.
func seedPackageRegistryGraphLive(t *testing.T, uri, user, pass string, s *packageRegistryLiveSeed) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	raw, err := neo4j.NewDriverWithContext(uri, neo4j.BasicAuth(user, pass, ""))
	if err != nil {
		t.Fatalf("raw graph driver: %v", err)
	}
	t.Cleanup(func() { _ = raw.Close(context.Background()) })

	params := map[string]any{
		"pkgAlpha": s.pkgAlpha, "pkgBeta": s.pkgBeta, "pkgGamma": s.pkgGamma, "pkgEmpty": s.pkgEmpty,
		"nameAlpha": s.nameAlpha, "nameBeta": s.nameBeta, "nameGamma": s.nameGamma, "nameEmpty": s.nameEmpty,
		"regPub": s.regPub, "regPriv": s.regPriv, "regPypi": s.regPypi, "regEmpty": s.regEmpty,
		"verAlpha1": s.verAlpha1, "verAlpha2": s.verAlpha2, "verBeta1": s.verBeta1,
		"dep1": s.dep1, "dep2": s.dep2,
		"repoGraphOnlyID": s.repoGraphOnlyID, "repoGraphOnlyName": s.repoGraphOnlyName,
	}
	statusGraphExec(ctx, t, raw, `
CREATE (pa:Package {
  uid: $pkgAlpha, ecosystem: 'npm', registry: $regPub, namespace: '@acme',
  normalized_name: $nameAlpha, purl: $pkgAlpha, bom_ref: $pkgAlpha,
  package_manager: 'npm', source_path: 'packages/alpha', source_specific_id: 'alpha-1',
  visibility: 'public', source_confidence: 'high'
})
CREATE (pb:Package {
  uid: $pkgBeta, ecosystem: 'npm', registry: $regPriv, namespace: '@acme',
  normalized_name: $nameBeta, purl: $pkgBeta, bom_ref: $pkgBeta,
  package_manager: 'npm', source_path: 'packages/beta', source_specific_id: 'beta-1',
  visibility: 'private', source_confidence: 'high'
})
CREATE (pg:Package {
  uid: $pkgGamma, ecosystem: 'pypi', registry: $regPypi, namespace: '',
  normalized_name: $nameGamma, purl: $pkgGamma, bom_ref: $pkgGamma,
  package_manager: 'pip', source_path: 'packages/gamma', source_specific_id: 'gamma-1',
  visibility: 'public', source_confidence: 'medium'
})
CREATE (pe:Package {
  uid: $pkgEmpty, ecosystem: 'gomod', registry: $regEmpty, namespace: '',
  normalized_name: $nameEmpty, purl: $pkgEmpty, bom_ref: $pkgEmpty,
  package_manager: 'go', source_path: 'packages/empty', source_specific_id: 'empty-1',
  visibility: 'public', source_confidence: 'high'
})
CREATE (va1:PackageVersion {
  uid: $verAlpha1, package_id: $pkgAlpha, version: '1.0.0', purl: $verAlpha1,
  bom_ref: $verAlpha1, package_manager: 'npm', published_at: '2026-01-10T00:00:00Z',
  is_yanked: false, is_unlisted: false, is_deprecated: false, is_retracted: false
})
CREATE (va2:PackageVersion {
  uid: $verAlpha2, package_id: $pkgAlpha, version: '2.0.0', purl: $verAlpha2,
  bom_ref: $verAlpha2, package_manager: 'npm', published_at: '2026-02-10T00:00:00Z',
  is_yanked: false, is_unlisted: false, is_deprecated: true, is_retracted: false
})
CREATE (vb1:PackageVersion {
  uid: $verBeta1, package_id: $pkgBeta, version: '0.5.0', purl: $verBeta1,
  bom_ref: $verBeta1, package_manager: 'npm', published_at: '2026-01-05T00:00:00Z',
  is_yanked: true, is_unlisted: false, is_deprecated: false, is_retracted: false
})
CREATE (pa)-[:HAS_VERSION]->(va1)
CREATE (pa)-[:HAS_VERSION]->(va2)
CREATE (pb)-[:HAS_VERSION]->(vb1)
CREATE (d1:PackageDependency {
  uid: $dep1, package_id: $pkgAlpha, version_id: $verAlpha1, version: '1.0.0',
  dependency_ecosystem: 'npm', dependency_registry: $regPriv, dependency_namespace: '@acme',
  dependency_normalized: $nameBeta, dependency_purl: $pkgBeta, dependency_bom_ref: $pkgBeta,
  dependency_manager: 'npm', dependency_range: '^0.5.0', dependency_type: 'runtime',
  optional: false, excluded: false, source_confidence: 'high',
  collector_kind: 'package_registry', collector_instance_id: 'ci-1'
})
CREATE (d2:PackageDependency {
  uid: $dep2, package_id: $pkgAlpha, version_id: $verAlpha2, version: '2.0.0',
  dependency_ecosystem: 'pypi', dependency_registry: $regPypi, dependency_namespace: '',
  dependency_normalized: $nameGamma, dependency_purl: $pkgGamma, dependency_bom_ref: $pkgGamma,
  dependency_manager: 'pip', dependency_range: '>=1.0.0', dependency_type: 'dev',
  optional: true, excluded: false, source_confidence: 'medium',
  collector_kind: 'package_registry', collector_instance_id: 'ci-1'
})
CREATE (d1)-[:DEPENDS_ON_PACKAGE]->(pb)
CREATE (d2)-[:DEPENDS_ON_PACKAGE]->(pg)
CREATE (rg:Repository {id: $repoGraphOnlyID, name: $repoGraphOnlyName, evidence_source: 'projector/canonical'})`, params)

	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanCancel()
		statusGraphExec(cleanCtx, t, raw, `
MATCH (n)
WHERE n.uid IN [$pkgAlpha, $pkgBeta, $pkgGamma, $pkgEmpty, $verAlpha1, $verAlpha2, $verBeta1, $dep1, $dep2]
   OR n.id IN [$repoGraphOnlyID]
DETACH DELETE n`, params)
	})
}

// seedPackageRegistryPGLive plants repository catalog rows in
// ingestion_scopes, active/superseded/pending generations, active plus
// excluded correlation facts, and inactive collector_instances rows.
func seedPackageRegistryPGLive(t *testing.T, db *retireLiveDB, s *packageRegistryLiveSeed) {
	t.Helper()
	now := time.Now().UTC()

	insertRepoScope := func(scopeID, repoID, name, path string) {
		payload, err := json.Marshal(map[string]any{
			"repo_id": repoID, "id": repoID, "name": name, "repo_name": name, "path": path,
		})
		if err != nil {
			t.Fatalf("marshal repo catalog payload: %v", err)
		}
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
			partition_key, observed_at, ingested_at, status, active_generation_id, payload)
			VALUES ($1, 'repository', 'git', $1, 'git', $1, $2, $2, 'active', NULL, $3::jsonb)`, scopeID, now, string(payload))
	}
	insertRepoScope(s.scopePayments, s.repoPaymentsID, s.repoPaymentsName, "/src/"+s.repoPaymentsName)
	insertRepoScope(s.scopeBilling, s.repoBillingID, s.repoBillingName, "/src/"+s.repoBillingName)
	insertRepoScope(s.scopeQuiet, s.repoQuietID, s.repoQuietName, "/src/"+s.repoQuietName)

	// Reducer correlation scope with active + superseded generations.
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id)
		VALUES ($1, 'reducer', 'eshu', $1, 'reducer', $1, $2, $2, 'active', NULL)`, s.scopeCorr, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'active')`, s.genActive, s.scopeCorr, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'superseded')`, s.genStale, s.scopeCorr, now.Add(-time.Hour))
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, s.genActive, s.scopeCorr)

	// Scope whose active_generation_id points at a pending (non-active) generation.
	db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind,
		partition_key, observed_at, ingested_at, status, active_generation_id)
		VALUES ($1, 'reducer', 'eshu', $1, 'reducer', $1, $2, $2, 'active', NULL)`, s.scopePending, now)
	db.exec(t, `INSERT INTO scope_generations (generation_id, scope_id, trigger_kind, observed_at, ingested_at, status)
		VALUES ($1, $2, 'test', $3, $3, 'pending')`, s.genPending, s.scopePending, now)
	db.exec(t, `UPDATE ingestion_scopes SET active_generation_id = $1 WHERE scope_id = $2`, s.genPending, s.scopePending)

	insertFact := func(id, scopeID, genID, kind string, tombstone bool, payload map[string]any) {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal fact %s: %v", id, err)
		}
		db.exec(t, `INSERT INTO fact_records (fact_id, scope_id, generation_id, fact_kind, stable_fact_key, schema_version,
			source_system, source_fact_key, observed_at, ingested_at, is_tombstone, payload)
			VALUES ($1, $2, $3, $4, $1, '1.0.0', 'eshu', $1, $5, $5, $6, $7::jsonb)`,
			id, scopeID, genID, kind, now, tombstone, string(raw))
	}

	insertFact(s.factOwn, s.scopeCorr, s.genActive, pkgRegOwnershipKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "ownership",
		"repository_id": s.repoPaymentsID, "repository_name": s.repoPaymentsName,
		"source_url": "https://git.example/" + s.repoPaymentsName, "outcome": "exact",
		"evidence_fact_ids": []string{"ev-own-1"}, "canonical_writes": 1,
	})
	insertFact(s.factPub, s.scopeCorr, s.genActive, pkgRegPublicationKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "publication",
		"repository_id": s.repoPaymentsID, "repository_name": s.repoPaymentsName,
		"version_id": s.verAlpha1, "version": "1.0.0", "published_at": "2026-01-10T00:00:00Z",
		"outcome": "exact", "provenance_only": true, "canonical_writes": 0,
	})
	insertFact(s.factConsBill, s.scopeCorr, s.genActive, pkgRegConsumptionKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption",
		"repository_id": s.repoBillingID, "repository_name": s.repoBillingName,
		"ecosystem": "npm", "package_name": s.nameAlpha, "relative_path": "package.json",
		"manifest_section": "dependencies", "dependency_range": "^1.0.0",
		"outcome": "exact", "canonical_writes": 1,
	})
	insertFact(s.factConsGraph, s.scopeCorr, s.genActive, pkgRegConsumptionKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption",
		"repository_id": s.repoGraphOnlyID, "repository_name": s.repoGraphOnlyName,
		"ecosystem": "npm", "package_name": s.nameAlpha,
		"outcome": "derived", "reason": "lockfile_only", "provenance_only": true,
	})
	insertFact(s.factConsBeta, s.scopeCorr, s.genActive, pkgRegConsumptionKind, false, map[string]any{
		"package_id": s.pkgBeta, "relationship_kind": "consumption",
		"repository_id": s.repoBillingID, "repository_name": s.repoBillingName,
		"ecosystem": "npm", "package_name": s.nameBeta, "outcome": "exact", "canonical_writes": 1,
	})

	// Excluded facts: superseded generation, tombstone, non-active generation status, wrong fact_kind.
	insertFact(s.factStale, s.scopeCorr, s.genStale, pkgRegConsumptionKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption", "repository_id": s.repoBillingID, "outcome": "exact",
	})
	insertFact(s.factTomb, s.scopeCorr, s.genActive, pkgRegConsumptionKind, true, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption", "repository_id": s.repoBillingID, "outcome": "exact",
	})
	insertFact(s.factPending, s.scopePending, s.genPending, pkgRegConsumptionKind, false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption", "repository_id": s.repoBillingID, "outcome": "exact",
	})
	insertFact(s.factOtherKind, s.scopeCorr, s.genActive, "unrelated_package_fact", false, map[string]any{
		"package_id": s.pkgAlpha, "relationship_kind": "consumption", "repository_id": s.repoBillingID, "outcome": "exact",
	})

	// Non-qualifying collector_instances rows: disabled and deactivated must
	// still report not_configured until an enabled, active row is inserted.
	db.exec(t, `INSERT INTO collector_instances (instance_id, collector_kind, mode, enabled, last_observed_at, deactivated_at, created_at, updated_at)
		VALUES ('pr-disabled', 'package_registry', 'poll', FALSE, $1, NULL, $1, $1),
		       ('pr-deactivated', 'package_registry', 'poll', TRUE, $1, $1, $1, $1),
		       ('other-enabled', 'git', 'poll', TRUE, $1, NULL, $1, $1)`, now)
}

func packageRegistryLiveEnv(dsn, uri, user, pass string, on bool) map[string]string {
	flag := ""
	if on {
		flag = "true"
	}
	env := map[string]string{
		api.PackageRegistryComputeEnvVar: flag,
		packageregistryread.DSNEnv:       dsn,
		packageregistryread.MaxConnsEnv:  "",
		api.ImpactComputeEnvVar:          "",
		impactread.DSNEnv:                "",
		api.StatusComputeEnvVar:          "",
		statusread.DSNEnv:                "",
		api.SupplyChainComputeEnvVar:     "",
		supplyread.DSNEnv:                "",
		api.DocumentationComputeEnvVar:   "",
		api.SecretsIAMComputeEnvVar:      "",
		api.IaCComputeEnvVar:             "",
		api.IaCDeadComputeEnvVar:         "",
		findingsread.DSNEnv:              "",
		contentread.DSNEnv:               "",
		api.DeltaUnionComputeEnvVar:      "",
		"ESHU_API_AUTH_COMPUTE":          "",
		"ESHU_LOCAL_AUTH":                "",
		"ESHU_API_ADMIN_READ_DSN":        "",
		"ESHU_API_AUTH_READ_DSN":         "",
		ackFlag:                          "",
		retireFlag:                       "",
		scopedTokensFileEnv:              "",
	}
	for _, k := range api.ContentComputeEnvVars() {
		env[k] = ""
	}
	for k, v := range statusGraphGates(uri, user, pass) {
		env[k] = v
	}
	return env
}

// packageRegistryReferenceMux builds a direct coreserve.NewCoreServeMux over
// the live owner DB and live Neo4j QueryRunner for differential parity.
func packageRegistryReferenceMux(t *testing.T, ownerDB *sql.DB, uri, user, pass string) http.Handler {
	t.Helper()
	cfg, enabled, err := graphread.LoadConfig(func(key string) string {
		return map[string]string{
			graphread.EnvURI: uri, graphread.EnvUsername: user,
			graphread.EnvPassword: pass, graphread.EnvDatabase: "neo4j",
		}[key]
	}, graphread.RequiredBackend)
	if err != nil || !enabled {
		t.Fatalf("graphread.LoadConfig: (%v, %v)", enabled, err)
	}
	src, err := graphread.OpenSource(cfg)
	if err != nil {
		t.Fatalf("graphread.OpenSource: %v", err)
	}
	t.Cleanup(func() { _ = src.Close(context.Background()) })

	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        ownerDB,
		Graph:                     src.QueryRunner(),
		Getenv:                    func(string) string { return "" },
		APIKey:                    "key",
		AuthEnforcementConfigured: true,
		Profile:                   packageRegistryQueryProfile,
		GraphBackend:              packageRegistryGraphBackend,
	})
	if err != nil {
		t.Fatalf("reference NewCoreServeMux: %v", err)
	}
	return mux
}
