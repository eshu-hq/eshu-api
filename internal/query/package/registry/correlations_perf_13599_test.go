// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

type captureCorrelationReader struct {
	sql  string
	args []any
}

type emptyCorrelationRows struct{}

func (emptyCorrelationRows) Next() bool        { return false }
func (emptyCorrelationRows) Scan(...any) error { return nil }
func (emptyCorrelationRows) Err() error        { return nil }
func (emptyCorrelationRows) Close() error      { return nil }

func (r *captureCorrelationReader) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	r.sql = query
	r.args = append([]any(nil), args...)
	return emptyCorrelationRows{}, nil
}

// TestPackageRegistryCorrelationsAvoidsGenericPlanCollapseAndNarrowsCollectorKind
// guards #13599: dependency-chain / correlation reads must use a literal closed
// fact_kind IN (...) list, narrow scope.collector_kind = 'package_registry', and
// build optional WHERE predicates dynamically without empty-string OR guards so
// PostgreSQL never collapses onto a generic plan scanning all 12k+ active scopes.
func TestPackageRegistryCorrelationsAvoidsGenericPlanCollapseAndNarrowsCollectorKind(t *testing.T) {
	t.Parallel()

	reader := &captureCorrelationReader{}
	store := NewPostgresCorrelationStoreWithReadStore(reader)
	_, err := store.ListPackageRegistryCorrelations(context.Background(), CorrelationFilter{
		RepositoryID: "repository:r_14e56a49",
		Limit:        10,
	})
	if err != nil {
		t.Fatalf("ListPackageRegistryCorrelations: %v", err)
	}

	if !strings.Contains(reader.sql, "scope.collector_kind IN ('package_registry', 'reducer')") {
		t.Fatalf("query must narrow scope.collector_kind to package_registry/reducer:\n%s", reader.sql)
	}
	if strings.Contains(reader.sql, "fact.fact_kind = ANY(") {
		t.Fatalf("query must use literal fact_kind IN (...) instead of ANY($1) to prevent generic-plan collapse:\n%s", reader.sql)
	}
	if !strings.Contains(reader.sql, "'reducer_package_ownership_correlation'") ||
		!strings.Contains(reader.sql, "'reducer_package_consumption_correlation'") ||
		!strings.Contains(reader.sql, "'reducer_package_publication_correlation'") {
		t.Fatalf("query missing literal package correlation fact_kinds:\n%s", reader.sql)
	}
	if strings.Contains(reader.sql, "= '' OR") || strings.Contains(reader.sql, "COALESCE(cardinality(") {
		t.Fatalf("query must omit unset optional filter predicates instead of using ($N = '' OR ...) / cardinality guards:\n%s", reader.sql)
	}
	if !strings.Contains(reader.sql, "fact.payload->>'repository_id' = $") {
		t.Fatalf("query missing dynamic repository_id equality predicate:\n%s", reader.sql)
	}
}
