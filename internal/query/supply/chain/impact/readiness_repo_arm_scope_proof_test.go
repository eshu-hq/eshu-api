// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"database/sql/driver"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/array"
)

// Helpers for the #7088 repository-arm proof in
// readiness_package_manifest_repo_scope_live_test.go. They live in a plain
// _test.go file so the live-test ledger keeps one row for the live proof.

// previousRepoArmManifestCTE and previousRepoArmGapCTE are the
// package_manifest_active and package_dependency_gap_active texts as they
// stood before #7088 (comments removed). The differential test splices them
// back into the shipped ListReadinessQuery, so everything except the two
// rewritten CTEs is derived from production and cannot drift.
const previousRepoArmManifestCTE = `package_manifest_active AS (
    SELECT fact.fact_id, fact.payload, fact.observed_at
    FROM fact_records AS fact
    JOIN ingestion_scopes AS scope
      ON scope.scope_id = fact.scope_id
     AND scope.active_generation_id = fact.generation_id
    JOIN scope_generations AS generation
      ON generation.scope_id = fact.scope_id
     AND generation.generation_id = fact.generation_id
    WHERE fact.fact_kind = 'content_entity'
      AND fact.source_system = 'git'
      AND fact.is_tombstone = FALSE
      AND generation.status = 'active'
      AND fact.payload->>'entity_type' = 'Variable'
      AND NULLIF(fact.payload->>'config_kind', '') IS NULL
      AND fact.payload->'entity_metadata'->>'config_kind' = 'dependency'
      AND ($11 = '' OR fact.payload->>'repo_id' = $11)
    UNION ALL
    SELECT fact.fact_id, fact.payload, fact.observed_at
    FROM fact_records AS fact
    JOIN ingestion_scopes AS scope
      ON scope.scope_id = fact.scope_id
     AND scope.active_generation_id = fact.generation_id
    JOIN scope_generations AS generation
      ON generation.scope_id = fact.scope_id
     AND generation.generation_id = fact.generation_id
    WHERE fact.fact_kind = 'content_entity'
      AND fact.source_system = 'git'
      AND fact.is_tombstone = FALSE
      AND generation.status = 'active'
      AND fact.payload->>'entity_type' = 'Variable'
      AND fact.payload->>'config_kind' = 'dependency'
      AND ($11 = '' OR fact.payload->>'repo_id' = $11)
),
`

const previousRepoArmGapCTE = `package_dependency_gap_active AS (
    SELECT fact.payload, fact.observed_at
    FROM fact_records AS fact
    JOIN ingestion_scopes AS scope
      ON scope.scope_id = fact.scope_id
     AND scope.active_generation_id = fact.generation_id
    JOIN scope_generations AS generation
      ON generation.scope_id = fact.scope_id
     AND generation.generation_id = fact.generation_id
    WHERE fact.fact_kind = 'content_entity'
      AND fact.source_system = 'git'
      AND fact.is_tombstone = FALSE
      AND generation.status = 'active'
      AND fact.payload->>'entity_type' = 'Variable'
      AND fact.payload->'entity_metadata'->>'config_kind' IN (
          'vcs_dependency',
          'path_dependency',
          'url_dependency',
          'editable_dependency',
          'unsupported_dependency'
      )
      AND $11 <> ''
      AND scope.source_key = $11
      AND fact.payload->>'repo_id' = $11
),
`

// previousRepoArmReadinessQuery rebuilds the pre-#7088 readiness statement by
// splicing the previous CTE texts over the current ones.
func previousRepoArmReadinessQuery(t *testing.T) string {
	t.Helper()
	query := spliceRepoArmCTE(t, ListReadinessQuery, "package_manifest_active AS (", "package_registry_active AS (", previousRepoArmManifestCTE)
	return spliceRepoArmCTE(t, query, "package_dependency_gap_active AS (", "unsupported_target_rows AS (", previousRepoArmGapCTE)
}

func spliceRepoArmCTE(t *testing.T, query, start, end, replacement string) string {
	t.Helper()
	i := strings.Index(query, start)
	j := strings.Index(query, end)
	if i < 0 || j < i || strings.Count(query, start) != 1 {
		t.Fatalf("splice markers %q..%q not found exactly once in readiness query", start, end)
	}
	return query[:i] + replacement + query[j:]
}

// TestPreviousRepoArmReadinessQuerySplicesOnlyTheTwoCTEs keeps the
// differential honest without a database: the spliced statement differs from
// production only inside the two rewritten CTEs.
func TestPreviousRepoArmReadinessQuerySplicesOnlyTheTwoCTEs(t *testing.T) {
	previous := previousRepoArmReadinessQuery(t)
	if !strings.Contains(previous, previousRepoArmManifestCTE) || !strings.Contains(previous, previousRepoArmGapCTE) {
		t.Fatal("previous readiness query is missing a spliced CTE")
	}
	prefix, _, foundPrefix := strings.Cut(ListReadinessQuery, "package_manifest_active AS (")
	_, rest, foundSuffix := strings.Cut(ListReadinessQuery, "unsupported_target_rows AS (")
	if !foundPrefix || !foundSuffix {
		t.Fatal("readiness query is missing a splice marker")
	}
	suffix := "unsupported_target_rows AS (" + rest
	if !strings.HasPrefix(previous, prefix) || !strings.HasSuffix(previous, suffix) {
		t.Fatal("previous readiness query diverges from production outside the rewritten CTEs")
	}
}

// readinessArgsForQuery returns the arguments readSupplyChainImpactReadiness
// binds for query with a target that resolved no package keys. Every proof
// builds its arguments here, so a new statement parameter reaches them all.
func readinessArgsForQuery(query ReadinessQuery) []any {
	return readinessArgsForTarget(readinessTarget{}, query)
}

// readinessArgsForTarget returns the production arguments for an explicit
// target, as resolveReadinessTarget would build it (the caller constructs the
// target, e.g. with packageidentity.ConsumptionKeys). It calls the production
// builder, readinessQueryArguments, with the default freshness cutoff, so the
// proofs cannot keep a private copy of the parameter list. A nil target slice
// stays NULL, as it does on the wire in production.
func readinessArgsForTarget(target readinessTarget, query ReadinessQuery) []any {
	return readinessQueryArguments(query, target, time.Now().UTC().Add(-supplyChainImpactReadinessFreshnessWindow))
}

// readinessPrepareStatement renders a SQL-level PREPARE of statement whose
// parameter types come from args, the same argument list the proof then
// renders with repoArmExecuteStatement. Deriving the types keeps the PREPARE
// in step with the production argument count.
func readinessPrepareStatement(t *testing.T, name, statement string, args []any) string {
	t.Helper()
	types := make([]string, 0, len(args))
	for index, arg := range args {
		switch arg.(type) {
		case string:
			types = append(types, "text")
		case bool:
			types = append(types, "boolean")
		case time.Time:
			types = append(types, "timestamptz")
		case *array.StringArray:
			types = append(types, "text[]")
		default:
			t.Fatalf("PREPARE argument $%d has unsupported type %T", index+1, arg)
		}
	}
	return "PREPARE " + name + "(" + strings.Join(types, ", ") + ") AS " + statement
}

// repoArmExecuteStatement renders an EXECUTE of the SQL-level prepared
// statement with literal arguments: the server reports no bind parameters
// for EXECUTE, so they cannot be sent as $n. Inputs are test constants.
func repoArmExecuteStatement(t *testing.T, name string, args []any) string {
	t.Helper()
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	literals := make([]string, 0, len(args))
	for _, arg := range args {
		switch v := arg.(type) {
		case string:
			literals = append(literals, quote(v))
		case bool:
			literals = append(literals, fmt.Sprintf("%t", v))
		case time.Time:
			literals = append(literals, quote(v.UTC().Format(time.RFC3339Nano)))
		case driver.Valuer:
			value, err := v.Value()
			if err != nil {
				t.Fatalf("render array argument: %v", err)
			}
			if value == nil {
				literals = append(literals, "NULL")
				continue
			}
			text, ok := value.(string)
			if !ok {
				t.Fatalf("array argument rendered as %T, want string", value)
			}
			literals = append(literals, quote(text))
		default:
			t.Fatalf("unsupported EXECUTE argument %T", arg)
		}
	}
	return "EXECUTE " + name + "(" + strings.Join(literals, ", ") + ")"
}
