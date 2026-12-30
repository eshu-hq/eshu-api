// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #248 scripted world (census
// docs/decisions/package-registry-census.md, #248 section). The pinned
// correlations handler (internal/query/package/registry/
// correlation_handler.go listCorrelations) reads three stores, and this
// file scripts each one hermetically so both parity legs run the same
// library over the same world:
//
//   - the repository selector (selector.ResolveExactForAccess): a
//     canonical id (repo://, repo-, repository:) reads nothing; any
//     other selector reads the Content catalog first
//     (content_reader_repository_catalog.go MatchRepositories over
//     ingestion_scopes) and falls back to the graph (:Repository)
//     lookup only when the catalog matched nothing;
//   - the correlation store (correlations.go
//     listPackageRegistryCorrelationsQuery over fact_records,
//     ingestion_scopes, and scope_generations);
//   - the collector readiness probe on an empty page (the shared PG
//     world's built-in arm).
//
// Every scripted arm records what it served, so a test can assert
// which legs a selector form actually reached.

import (
	"database/sql/driver"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

const (
	// packageRegistryCorrelationsFactsFragment identifies the
	// correlation store read.
	packageRegistryCorrelationsFactsFragment = "JOIN scope_generations AS generation"
	// packageRegistryCorrelationsCatalogFragment identifies the
	// Content catalog match (MatchRepositories).
	packageRegistryCorrelationsCatalogFragment = "payload->>'repo_name' = $1"
	// packageRegistryCorrelationsGraphFragment identifies both graph
	// repository selector reads.
	packageRegistryCorrelationsGraphFragment = "MATCH (r:Repository)"
)

// packageRegistryCorrelationFact is one reducer correlation fact row.
type packageRegistryCorrelationFact struct {
	factID  string
	kind    string
	payload map[string]any
}

// packageRegistryCatalogEntry is one ingestion_scopes repository row
// as MatchRepositories projects it.
type packageRegistryCatalogEntry struct {
	id, name, path, scopeID string
}

// packageRegistryCorrelationsWorld scripts the correlation facts, the
// Content catalog, and per-leg failures over one shared PG world.
type packageRegistryCorrelationsWorld struct {
	pg      *packageRegistryPGWorld
	facts   []packageRegistryCorrelationFact
	catalog []packageRegistryCatalogEntry

	mu sync.Mutex
	// factsErr fails the correlation read; catalogErr the catalog
	// match; probeErr the collector readiness probe only.
	factsErr, catalogErr, probeErr error
	// catalogSelectors records every catalog match argument.
	catalogSelectors []string
	// factFilters records every correlation read's (package_id,
	// repository_id, relationship_kind, after) arguments.
	factFilters [][4]string
}

// newPackageRegistryCorrelationsWorld builds the world over the given
// collector-configured kinds with the default corpus.
func newPackageRegistryCorrelationsWorld(configuredKinds ...string) *packageRegistryCorrelationsWorld {
	w := &packageRegistryCorrelationsWorld{
		pg:      newPackageRegistryPGWorld(configuredKinds...),
		facts:   packageRegistryCorrelationsCorpus(),
		catalog: packageRegistryCorrelationsCatalog(),
	}
	w.pg.extra = w.serve
	return w
}

// catalogReads returns the recorded catalog selectors.
func (w *packageRegistryCorrelationsWorld) catalogReads() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.catalogSelectors...)
}

// factReads returns the recorded correlation read filters.
func (w *packageRegistryCorrelationsWorld) factReads() [][4]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([][4]string(nil), w.factFilters...)
}

// serve is the PG world's extra hook.
func (w *packageRegistryCorrelationsWorld) serve(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case strings.Contains(query, packageRegistryCorrelationsFactsFragment):
		read, err := chainsReadFrom(query, args)
		if err != nil {
			return nil, nil, true, err
		}
		filter := [4]string{read.packageID, read.repositoryID, read.relationshipKind, read.after}
		w.factFilters = append(w.factFilters, filter)
		if w.factsErr != nil {
			return nil, nil, true, w.factsErr
		}
		return []string{"fact_id", "fact_kind", "schema_version", "payload"}, w.factRows(filter, read.limit), true, nil
	case strings.Contains(query, packageRegistryCorrelationsCatalogFragment):
		selector := corrArgString(args, 0)
		w.catalogSelectors = append(w.catalogSelectors, selector)
		if w.catalogErr != nil {
			return nil, nil, true, w.catalogErr
		}
		return []string{"id", "name", "path", "local_path", "remote_url", "repo_slug", "has_remote", "scope_id"}, w.catalogRows(selector), true, nil
	case strings.Contains(query, packageRegistryCollectorProbeFragment) && w.probeErr != nil:
		return nil, nil, true, w.probeErr
	}
	return nil, nil, false, nil
}

// factRows emulates listPackageRegistryCorrelationsQuery for the
// all-scopes caller: kind-bound, optional package, repository,
// relationship-kind and keyset filters, fact_id order, LIMIT.
//
// This fake is not SQL proof. It ignores generation, tombstone and the
// scope arrays: the active-generation join, is_tombstone filtering and
// scope array filters are NOT emulated here and are covered by the
// escrowed live proof.
func (w *packageRegistryCorrelationsWorld) factRows(filter [4]string, limit int) [][]driver.Value {
	var out [][]driver.Value
	for _, fact := range w.facts {
		pkg, _ := fact.payload["package_id"].(string)
		repo, _ := fact.payload["repository_id"].(string)
		kind, _ := fact.payload["relationship_kind"].(string)
		if (filter[0] != "" && pkg != filter[0]) || (filter[1] != "" && repo != filter[1]) ||
			(filter[2] != "" && kind != filter[2]) || (filter[3] != "" && fact.factID <= filter[3]) {
			continue
		}
		payload, _ := json.Marshal(fact.payload)
		out = append(out, []driver.Value{fact.factID, fact.kind, "1.0.0", payload})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].(string) < out[j][0].(string) })
	if limit >= 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// catalogRows emulates MatchRepositories: exact match on the id,
// scope_id, name, or path, ordered by scope_id.
func (w *packageRegistryCorrelationsWorld) catalogRows(selector string) [][]driver.Value {
	var out [][]driver.Value
	for _, e := range w.catalog {
		if selector != e.id && selector != e.scopeID && selector != e.name && selector != e.path {
			continue
		}
		out = append(out, []driver.Value{e.id, e.name, e.path, e.path, "", "", false, e.scopeID})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][7].(string) < out[j][7].(string) })
	return out
}

func corrArgString(args []driver.NamedValue, i int) string {
	if i >= len(args) {
		return ""
	}
	s, _ := args[i].Value.(string)
	return s
}

func corrArgInt(args []driver.NamedValue, i int) int {
	if i >= len(args) {
		return -1
	}
	switch v := args[i].Value.(type) {
	case int:
		return v
	case int64:
		return int(v)
	}
	return -1
}

// Correlation fact kinds as the pinned store binds them.
const (
	packageRegistryOwnershipKind   = "reducer_package_ownership_correlation"
	packageRegistryConsumptionKind = "reducer_package_consumption_correlation"
	packageRegistryPublicationKind = "reducer_package_publication_correlation"
)

// packageRegistryCorrelationsCorpus is the fact world: left-pad owned
// and published by payments and consumed by billing, legacy (a
// graph-only repository), and payments; one consumption fact with no
// package_id (the typed decode drops it); a pypi ownership with
// candidate repositories.
func packageRegistryCorrelationsCorpus() []packageRegistryCorrelationFact {
	fact := func(id, kind string, payload map[string]any) packageRegistryCorrelationFact {
		return packageRegistryCorrelationFact{factID: id, kind: kind, payload: payload}
	}
	return []packageRegistryCorrelationFact{
		fact("fact-001", packageRegistryOwnershipKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": "owns", "repository_id": "repository:r_payments",
			"repository_name": "payments", "source_url": "https://git.example/payments", "outcome": "exact",
			"evidence_fact_ids": []string{"ev-1", "ev-2"},
		}),
		fact("fact-002", packageRegistryPublicationKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": "publishes", "repository_id": "repository:r_payments",
			"version_id": "pkg:npm/left-pad@1.3.0", "version": "1.3.0", "published_at": "2026-01-02T03:04:05Z",
			"outcome": "exact", "canonical_writes": 1,
		}),
		fact("fact-003", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": "consumes", "repository_id": "repository:r_billing",
			"repository_name": "billing", "ecosystem": "npm", "package_name": "left-pad",
			"relative_path": "package.json", "manifest_section": "dependencies", "dependency_range": "^1.3.0",
			"outcome": "exact",
		}),
		fact("fact-004", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": "consumes", "repository_id": "repository:r_legacy",
			"repository_name": "legacy", "outcome": "derived", "reason": "lockfile_only", "provenance_only": true,
		}),
		fact("fact-005", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/@acme/ui", "relationship_kind": "consumes", "repository_id": "repository:r_payments",
			"ecosystem": "npm", "package_name": "@acme/ui", "outcome": "exact",
		}),
		fact("fact-006", packageRegistryConsumptionKind, map[string]any{
			"relationship_kind": "consumes", "repository_id": "repository:r_payments", "outcome": "exact",
		}),
		fact("fact-007", packageRegistryOwnershipKind, map[string]any{
			"package_id": "pkg:pypi/requests", "relationship_kind": "owns", "repository_id": "repository:r_billing",
			"candidate_repository_ids": []string{"repository:r_billing", "repository:r_payments"}, "outcome": "ambiguous",
		}),
		fact("fact-008", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": "consumes", "repository_id": "repository:r_payments",
			"outcome": "exact", "canonical_writes": 2,
		}),
	}
}

// packageRegistryCorrelationsCatalog is the Content catalog: payments
// and billing (selectable by name, scope id, or path), quiet (no
// facts), and two rows named "shared" (a catalog ambiguity). legacy,
// orphan, and dup live only in the graph.
func packageRegistryCorrelationsCatalog() []packageRegistryCatalogEntry {
	return []packageRegistryCatalogEntry{
		{id: "repository:r_payments", name: "payments", path: "/src/payments", scopeID: "scope-payments"},
		{id: "repository:r_billing", name: "billing", path: "/src/billing", scopeID: "scope-billing"},
		{id: "repository:r_quiet", name: "quiet", path: "/src/quiet", scopeID: "scope-quiet"},
		{id: "repository:r_shared_a", name: "shared", path: "/src/shared-a", scopeID: "scope-shared-a"},
		{id: "repository:r_shared_b", name: "shared", path: "/src/shared-b", scopeID: "scope-shared-b"},
	}
}

// packageRegistryCorrelationsGraphRepos are the (:Repository) nodes
// the graph fallback sees: legacy and orphan (no facts) resolve
// uniquely, dup is a graph ambiguity.
var packageRegistryCorrelationsGraphRepos = []map[string]string{
	{"id": "repository:r_legacy", "name": "legacy"},
	{"id": "repository:r_orphan", "name": "orphan"},
	{"id": "repository:r_dup_a", "name": "dup"},
	{"id": "repository:r_dup_b", "name": "dup"},
}

// newPackageRegistryCorrelationsGraph serves the two selector graph
// reads (the multi-row match with match_basis, then the RunSingle
// recheck) from packageRegistryCorrelationsGraphRepos. Any other
// statement fails closed in the shared fake.
func newPackageRegistryCorrelationsGraph() *packageRegistryFakeGraph {
	fake := newPackageRegistryFakeGraph(nil)
	fake.extra = func(cypher string, params map[string]any) ([]map[string]any, bool) {
		if !strings.Contains(cypher, packageRegistryCorrelationsGraphFragment) {
			return nil, false
		}
		selector, _ := params["repo_selector"].(string)
		var rows []map[string]any
		for _, repo := range packageRegistryCorrelationsGraphRepos {
			basis := ""
			switch selector {
			case repo["id"]:
				basis = "id"
			case repo["name"]:
				basis = "name"
			default:
				continue
			}
			row := map[string]any{"id": repo["id"]}
			if strings.Contains(cypher, "match_basis") {
				row["name"], row["match_basis"] = repo["name"], basis
			}
			rows = append(rows, row)
		}
		return rows, true
	}
	return fake
}
