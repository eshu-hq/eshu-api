// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Package-registry #250 scripted world (census
// docs/decisions/package-registry-census.md, #250 section). The pinned
// dependency-chains handler (internal/query/package/registry/
// dependency_chains_handler.go listDependencyChains) reads:
//
//   - the repository selector (selector.ResolveForRequestWithAccess),
//     the same Content catalog and graph legs as #248, served here by
//     the #248 correlations world's catalog arm and graph fake;
//   - the correlation store twice (dependency_chains.go): the
//     consumption page anchored on the resolved repository
//     (relationship_kind 'consumption', keyset cursor, limit+1), then
//     one batched publisher read over the distinct consumed package
//     ids (package_ids, relationship_kinds publication and ownership,
//     limit 201). Both run listPackageRegistryCorrelationsQuery.
//
// No collector readiness probe: the handler has no readiness caller.
// The world records every correlation read with its full filter so a
// test can assert which legs ran and with which arguments.

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Relationship kinds as the reducer writes them
// (reducer/packages/correlation/payloads.go).
const (
	chainsConsumption = "consumption"
	chainsPublication = "publication"
	chainsOwnership   = "ownership"
)

// packageRegistryChainsRead is one recorded correlation read.
type packageRegistryChainsRead struct {
	packageID, repositoryID, relationshipKind, after string
	limit                                            int
	packageIDs, relationshipKinds                    []string
	allowedRepos, allowedScopes                      []string
}

// publishers reports whether the read is the batched publisher leg.
func (r packageRegistryChainsRead) publishers() bool { return len(r.packageIDs) > 0 }

// packageRegistryChainsWorld scripts the dependency-chain facts over
// the #248 world, which keeps serving the Content catalog.
type packageRegistryChainsWorld struct {
	corr  *packageRegistryCorrelationsWorld
	facts []packageRegistryCorrelationFact

	mu sync.Mutex
	// consumptionErr fails the consumption page; publishersErr the
	// batched publisher read only.
	consumptionErr, publishersErr error
	reads                         []packageRegistryChainsRead
}

// newPackageRegistryChainsWorld builds the world with the default
// corpus. No collector is configured: the route never probes.
func newPackageRegistryChainsWorld() *packageRegistryChainsWorld {
	w := &packageRegistryChainsWorld{
		corr:  newPackageRegistryCorrelationsWorld(),
		facts: packageRegistryChainsCorpus(),
	}
	w.corr.pg.extra = w.serve
	return w
}

// withPopularPublishers adds n publication facts for left-pad from
// distinct repositories, so the batched publisher read overflows its
// 200-row cap.
func (w *packageRegistryChainsWorld) withPopularPublishers(n int) *packageRegistryChainsWorld {
	for i := 0; i < n; i++ {
		w.facts = append(w.facts, chainsFact(fmt.Sprintf("q-%04d", i), packageRegistryPublicationKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsPublication,
			"repository_id": fmt.Sprintf("repository:r_mirror_%04d", i), "provenance_only": true, "canonical_writes": 0,
		}))
	}
	return w
}

// correlationReads returns the recorded correlation reads.
func (w *packageRegistryChainsWorld) correlationReads() []packageRegistryChainsRead {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]packageRegistryChainsRead(nil), w.reads...)
}

// serve answers the correlation reads and hands every other statement
// (the catalog match, the probe) to the #248 world.
func (w *packageRegistryChainsWorld) serve(query string, args []driver.NamedValue) ([]string, [][]driver.Value, bool, error) {
	if !strings.Contains(query, packageRegistryCorrelationsFactsFragment) {
		return w.corr.serve(query, args)
	}
	read, err := chainsReadFrom(query, args)
	if err != nil {
		return nil, nil, true, err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reads = append(w.reads, read)
	switch {
	case read.publishers() && w.publishersErr != nil:
		return nil, nil, true, w.publishersErr
	case !read.publishers() && w.consumptionErr != nil:
		return nil, nil, true, w.consumptionErr
	}
	return []string{"fact_id", "fact_kind", "schema_version", "payload"}, w.rows(read), true, nil
}

var corrPlaceholderRe = regexp.MustCompile(`^(\d+)`)

func corrArgIndexForPrefix(query, prefix string) (int, bool) {
	idx := strings.Index(query, prefix)
	if idx < 0 {
		return -1, false
	}
	m := corrPlaceholderRe.FindStringSubmatch(query[idx+len(prefix):])
	if len(m) < 2 {
		return -1, false
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n < 1 {
		return -1, false
	}
	return n - 1, true
}

// chainsReadFrom decodes the dynamic buildListPackageRegistryCorrelationsQuery
// arguments by matching each emitted SQL predicate to its bound placeholder.
func chainsReadFrom(query string, args []driver.NamedValue) (packageRegistryChainsRead, error) {
	read := packageRegistryChainsRead{limit: -1}
	if idx, ok := corrArgIndexForPrefix(query, "fact.payload->>'package_id' = $"); ok {
		read.packageID = corrArgString(args, idx)
	}
	if idx, ok := corrArgIndexForPrefix(query, "fact.payload->>'repository_id' = $"); ok {
		read.repositoryID = corrArgString(args, idx)
	}
	if idx, ok := corrArgIndexForPrefix(query, "fact.payload->>'relationship_kind' = $"); ok {
		read.relationshipKind = corrArgString(args, idx)
	}
	if idx, ok := corrArgIndexForPrefix(query, "fact.fact_id > $"); ok {
		read.after = corrArgString(args, idx)
	}
	if idx, ok := corrArgIndexForPrefix(query, "LIMIT $"); ok {
		read.limit = corrArgInt(args, idx)
	}
	for prefix, dst := range map[string]*[]string{
		"fact.payload->>'repository_id' = ANY($":     &read.allowedRepos,
		"fact.scope_id = ANY($":                      &read.allowedScopes,
		"fact.payload->>'package_id' = ANY($":        &read.packageIDs,
		"fact.payload->>'relationship_kind' = ANY($": &read.relationshipKinds,
	} {
		idx, ok := corrArgIndexForPrefix(query, prefix)
		if !ok {
			continue
		}
		if idx >= len(args) {
			return packageRegistryChainsRead{}, fmt.Errorf("chains world: placeholder %d out of range (%d args)", idx+1, len(args))
		}
		values, err := chainsArgStrings(args[idx].Value)
		if err != nil {
			return packageRegistryChainsRead{}, fmt.Errorf("chains world: arg %d: %w", idx+1, err)
		}
		*dst = values
	}
	return read, nil
}

// chainsArgStrings reads a text[] argument: the store passes a pointer
// to a named []string (array.Of), nil-valued when the slice is nil.
func chainsArgStrings(value any) ([]string, error) {
	v := reflect.ValueOf(value)
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil, nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Slice || v.Type().Elem().Kind() != reflect.String {
		return nil, fmt.Errorf("unexpected array argument %T", value)
	}
	out := make([]string, v.Len())
	for i := range out {
		out[i] = v.Index(i).String()
	}
	return out, nil
}

// rows emulates listPackageRegistryCorrelationsQuery for the
// all-scopes caller: scalar and array filters, keyset, fact_id order,
// LIMIT.
func (w *packageRegistryChainsWorld) rows(read packageRegistryChainsRead) [][]driver.Value {
	var out [][]driver.Value
	for _, fact := range w.facts {
		pkg, _ := fact.payload["package_id"].(string)
		repo, _ := fact.payload["repository_id"].(string)
		kind, _ := fact.payload["relationship_kind"].(string)
		if (read.packageID != "" && pkg != read.packageID) || (read.repositoryID != "" && repo != read.repositoryID) ||
			(read.relationshipKind != "" && kind != read.relationshipKind) || (read.after != "" && fact.factID <= read.after) ||
			(len(read.packageIDs) > 0 && !slices.Contains(read.packageIDs, pkg)) ||
			(len(read.relationshipKinds) > 0 && !slices.Contains(read.relationshipKinds, kind)) {
			continue
		}
		payload, _ := json.Marshal(fact.payload)
		out = append(out, []driver.Value{fact.factID, fact.kind, "1.0.0", payload})
	}
	sort.Slice(out, func(i, j int) bool { return out[i][0].(string) < out[j][0].(string) })
	if read.limit >= 0 && len(out) > read.limit {
		out = out[:read.limit]
	}
	return out
}

func chainsFact(id, kind string, payload map[string]any) packageRegistryCorrelationFact {
	return packageRegistryCorrelationFact{factID: id, kind: kind, payload: payload}
}

// packageRegistryChainsCorpus is the fact world. billing consumes
// left-pad (published and owned by payments), @acme/ui (owned by two
// repositories: ambiguous), and requests (no publisher with a
// repository); one billing consumption has no package_id (the typed
// decode drops it). legacy (graph-only) consumes left-pad; payments
// consumes left-pad itself (self-reference, never its own publisher).
// other's consumption of left-pad must never reach a publisher read.
func packageRegistryChainsCorpus() []packageRegistryCorrelationFact {
	return []packageRegistryCorrelationFact{
		chainsFact("c-001", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsConsumption, "repository_id": "repository:r_billing",
			"repository_name": "billing", "ecosystem": "npm", "package_name": "left-pad",
			"dependency_range": "^1.3.0", "outcome": "exact", "canonical_writes": 1,
		}),
		chainsFact("c-002", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/@acme/ui", "relationship_kind": chainsConsumption, "repository_id": "repository:r_billing",
			"ecosystem": "npm", "package_name": "@acme/ui", "dependency_range": "2.x", "outcome": "exact", "canonical_writes": 1,
		}),
		chainsFact("c-003", packageRegistryConsumptionKind, map[string]any{
			"relationship_kind": chainsConsumption, "repository_id": "repository:r_billing", "outcome": "exact",
		}),
		chainsFact("c-004", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:pypi/requests", "relationship_kind": chainsConsumption, "repository_id": "repository:r_billing",
			"ecosystem": "pypi", "package_name": "requests", "outcome": "exact", "canonical_writes": 1,
		}),
		chainsFact("c-005", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsConsumption, "repository_id": "repository:r_legacy",
			"repository_name": "legacy", "outcome": "derived", "reason": "lockfile_only", "provenance_only": true,
		}),
		chainsFact("c-006", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsConsumption, "repository_id": "repository:r_payments",
			"outcome": "exact", "canonical_writes": 2,
		}),
		chainsFact("c-007", packageRegistryConsumptionKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsConsumption, "repository_id": "repository:r_other",
			"outcome": "exact", "canonical_writes": 1,
		}),
		chainsFact("p-001", packageRegistryPublicationKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsPublication, "repository_id": "repository:r_payments",
			"repository_name": "payments", "source_url": "https://git.example/payments", "version": "1.3.0",
			"outcome": "exact", "provenance_only": true, "canonical_writes": 0,
		}),
		chainsFact("p-002", packageRegistryOwnershipKind, map[string]any{
			"package_id": "pkg:npm/left-pad", "relationship_kind": chainsOwnership, "repository_id": "repository:r_payments",
			"outcome": "exact", "provenance_only": true,
		}),
		chainsFact("p-003", packageRegistryOwnershipKind, map[string]any{
			"package_id": "pkg:npm/@acme/ui", "relationship_kind": chainsOwnership, "repository_id": "repository:r_design",
			"repository_name": "design", "outcome": "ambiguous", "reason": "multiple_candidates", "provenance_only": true,
		}),
		chainsFact("p-004", packageRegistryOwnershipKind, map[string]any{
			"package_id": "pkg:npm/@acme/ui", "relationship_kind": chainsOwnership, "repository_id": "repository:r_platform",
			"outcome": "ambiguous", "provenance_only": true,
		}),
		chainsFact("p-005", packageRegistryPublicationKind, map[string]any{
			"package_id": "pkg:pypi/requests", "relationship_kind": chainsPublication, "outcome": "unresolved",
		}),
	}
}
