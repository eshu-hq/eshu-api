// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rulepack

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	queryrulepack "github.com/eshu-hq/eshu-api/internal/query/rulepack"
)

// Store serves rule-pack reads from PostgreSQL using only SELECT queries and
// READ ONLY ISOLATION LEVEL REPEATABLE READ snapshot transactions.
type Store struct {
	database db.Queryer
}

// NewStore constructs a PostgreSQL rule-pack store over a read-only SQL
// adapter. Passing nil returns an untyped nil queryrulepack.Store so handlers
// fail closed with 503.
func NewStore(database db.Queryer) queryrulepack.Store {
	if database == nil {
		return nil
	}
	return &Store{database: database}
}

const listRulePacksCountSQL = `
SELECT COUNT(*)
FROM rule_pack_registry
WHERE ($1 = '' OR source = $1)
  AND ($2 = '' OR domain = $2)
  AND ($3 = '' OR status = $3)
`

const listRulePacksPageSQL = `
SELECT name, domain, source, version, pack_digest, evidence_source,
       worker_lane, provenance_prefix, granted_outputs, pack_metadata, status,
       registered_at, updated_at, retired_at
FROM rule_pack_registry
WHERE ($1 = '' OR source = $1)
  AND ($2 = '' OR domain = $2)
  AND ($3 = '' OR status = $3)
ORDER BY name ASC
LIMIT $4 OFFSET $5
`

const getRulePackSQL = `
SELECT name, domain, source, version, pack_digest, evidence_source,
       worker_lane, provenance_prefix, granted_outputs, pack_metadata, status,
       registered_at, updated_at, retired_at
FROM rule_pack_registry
WHERE name = $1
`

const decisionCountsByDomainSQL = `
SELECT d.state, COUNT(*)
FROM admission_decisions AS d
LEFT JOIN ingestion_scopes AS s
  ON s.scope_id = d.scope_id
WHERE d.domain = $1
  AND (NOT $2::boolean OR ((s.scope_kind = 'repository' AND s.source_key = ANY($3::text[])) OR d.scope_id = ANY($4::text[])))
GROUP BY d.state
ORDER BY d.state ASC
`

// ListRulePacks returns a bounded, deterministically ordered page of registered
// rule packs along with the exact filtered total count.
func (s *Store) ListRulePacks(ctx context.Context, filter queryrulepack.ListFilter) ([]queryrulepack.RegistryRow, int, error) {
	if s == nil || s.database == nil {
		return nil, 0, fmt.Errorf("rule-pack store is not configured")
	}
	var total int
	var list []queryrulepack.RegistryRow
	err := runInReadOnlySnapshot(ctx, s.database, func(q db.Queryer) error {
		var countErr error
		total, countErr = countRulePacks(ctx, q, filter)
		if countErr != nil {
			return countErr
		}
		var pageErr error
		list, pageErr = listRulePacksPage(ctx, q, filter)
		return pageErr
	})
	if err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

func countRulePacks(ctx context.Context, q db.Queryer, filter queryrulepack.ListFilter) (int, error) {
	countRows, err := q.QueryContext(ctx, listRulePacksCountSQL, filter.Source, filter.Domain, filter.Status)
	if err != nil {
		return 0, fmt.Errorf("count rule packs: %w", err)
	}
	defer func() { _ = countRows.Close() }()
	var total int
	if countRows.Next() {
		if err := countRows.Scan(&total); err != nil {
			return 0, fmt.Errorf("scan rule pack count: %w", err)
		}
	}
	if err := countRows.Err(); err != nil {
		return 0, fmt.Errorf("iterate rule pack count: %w", err)
	}
	return total, nil
}

func listRulePacksPage(ctx context.Context, q db.Queryer, filter queryrulepack.ListFilter) ([]queryrulepack.RegistryRow, error) {
	pageRows, err := q.QueryContext(ctx, listRulePacksPageSQL,
		filter.Source, filter.Domain, filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return nil, fmt.Errorf("list rule packs: %w", err)
	}
	defer func() { _ = pageRows.Close() }()
	var list []queryrulepack.RegistryRow
	for pageRows.Next() {
		row, scanErr := scanRegistryRow(pageRows)
		if scanErr != nil {
			return nil, scanErr
		}
		list = append(list, row)
	}
	if err := pageRows.Err(); err != nil {
		return nil, fmt.Errorf("iterate rule packs: %w", err)
	}
	return list, nil
}

// GetRulePack looks up one rule pack by name.
func (s *Store) GetRulePack(ctx context.Context, name string) (queryrulepack.RegistryRow, bool, error) {
	if s == nil || s.database == nil {
		return queryrulepack.RegistryRow{}, false, fmt.Errorf("rule-pack store is not configured")
	}
	rows, err := s.database.QueryContext(ctx, getRulePackSQL, name)
	if err != nil {
		return queryrulepack.RegistryRow{}, false, fmt.Errorf("get rule pack %q: %w", name, err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return queryrulepack.RegistryRow{}, false, fmt.Errorf("get rule pack %q: %w", name, err)
		}
		return queryrulepack.RegistryRow{}, false, nil
	}
	row, err := scanRegistryRow(rows)
	if err != nil {
		return queryrulepack.RegistryRow{}, false, err
	}
	return row, true, nil
}

// DecisionCountsByDomain aggregates admission_decisions rows by state for one
// reducer domain, restricted to the caller's granted scopes when access is
// scoped. An empty access grant short-circuits with zero database queries.
func (s *Store) DecisionCountsByDomain(
	ctx context.Context,
	domain string,
	access querycontract.RepositoryAccessFilter,
) (map[string]int, error) {
	if s == nil || s.database == nil || strings.TrimSpace(domain) == "" || access.Empty() {
		return map[string]int{}, nil
	}
	allowedScopes, allowedRepos, scoped := scopedAccessGrants(access)
	if scoped && len(allowedScopes) == 0 && len(allowedRepos) == 0 {
		return map[string]int{}, nil
	}
	rows, err := s.database.QueryContext(ctx, decisionCountsByDomainSQL, domain, scoped, allowedRepos, allowedScopes)
	if err != nil {
		return nil, fmt.Errorf("decision counts for domain %q: %w", domain, err)
	}
	defer func() { _ = rows.Close() }()
	counts := map[string]int{}
	for rows.Next() {
		var state string
		var count int
		if err := rows.Scan(&state, &count); err != nil {
			return nil, fmt.Errorf("scan decision count: %w", err)
		}
		if state != "" {
			counts[state] = count
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate decision counts: %w", err)
	}
	return counts, nil
}

func scanRegistryRow(rows db.Rows) (queryrulepack.RegistryRow, error) {
	var (
		row          queryrulepack.RegistryRow
		registeredAt sql.NullTime
		updatedAt    sql.NullTime
		retiredAt    sql.NullTime
	)
	if err := rows.Scan(
		&row.Name,
		&row.Domain,
		&row.Source,
		&row.Version,
		&row.PackDigest,
		&row.EvidenceSource,
		&row.WorkerLane,
		&row.ProvenancePrefix,
		&row.GrantedOutputs,
		&row.PackMetadata,
		&row.Status,
		&registeredAt,
		&updatedAt,
		&retiredAt,
	); err != nil {
		return queryrulepack.RegistryRow{}, fmt.Errorf("scan rule_pack_registry row: %w", err)
	}
	if registeredAt.Valid {
		t := registeredAt.Time.UTC()
		row.RegisteredAt = &t
	}
	if updatedAt.Valid {
		t := updatedAt.Time.UTC()
		row.UpdatedAt = &t
	}
	if retiredAt.Valid {
		t := retiredAt.Time.UTC()
		row.RetiredAt = &t
	}
	return row, nil
}
