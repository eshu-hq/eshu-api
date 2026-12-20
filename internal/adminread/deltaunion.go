// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"

	apilibadmin "github.com/eshu-hq/eshu/go/apilib/admin"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/storespans"
)

// Delta-union completeness ACTIVE-side reader (satellite
// eshu-hq/eshu-api#169, phase R2b). ReadDeltaUnionActive satisfies the
// pinned apilib DeltaUnionActiveSource port behind the flag-gated
// completeness lane. It reproduces core FactStore.ReadDeltaUnionActive
// at eshu 2d6bff99 (the go/apilib/v0.5.2 parent,
// go/internal/storage/postgres/delta_union_completeness.go): the four
// statements below are byte-identical to the core constants
// (TestDeltaUnionSQLMatchesUpstream parses the pinned copy in
// contracts/upstream), and the Go flow keeps the core order, the same
// wanted-list building, the same drop of rows with no repo_id, the
// same ignored path-JSON errors, and the same baseline lookup. Like
// core, the four reads are separate pool queries, not one
// transaction.
//
// Satellite-only guards, each stricter than core:
//
//   - an empty (or all-blank) filter is refused before any query, so
//     the core `$1 = true` fleet read can never run here;
//   - the reader is primary-only: the first statement is
//     `SELECT pg_is_in_recovery()`, and a hot standby answers
//     ErrDeltaUnionReplica, which the route serves as the permanent
//     unconfigured 503. The check compares ACTIVE facts with the
//     graph, and an unfenced replica can be arbitrarily stale (false
//     mismatches and false completes); core reads this route through
//     its writer handle;
//   - scope, repo, generation, status, kind, and path strings are
//     interned per call, so a wide read holds one copy of each;
//   - the facts scan is bounded by a fact-row cap (default
//     DefaultDeltaUnionFactRowCap): one row past it aborts the scan
//     with *apilibadmin.DeltaUnionCapError, which the route renders
//     as the narrow-the-filter 500. Core has no such bound
//     (eshu-hq/eshu#11734). At apilib v0.5.2 the error carries
//     AtLeast, and the active-generations list is likewise bounded
//     by a scope cap (default DefaultDeltaUnionScopeCap, core
//     #12300/#13051): the query asks for cap+1 rows and one row past
//     the cap fails closed with a scopes AtLeast cap error and no
//     snapshot, never a silently truncated scope list.
//
// Grant: the reader runs as the delta-union role, which holds the
// column-level grants in deltaunionread.ReadGrants: SELECT on the
// nine scope_generations columns and the six fact_records columns
// the four statements reference. Errors wrap in
// *DeltaUnionReadError, carrying a closed step label and the SQLSTATE;
// Unwrap keeps context errors visible. One postgresql/read store span
// is recorded per statement.

// deltaUnionPrimaryQuery is the satellite-only primary probe: true on
// a hot standby. It is the first statement of every read.
const deltaUnionPrimaryQuery = `SELECT pg_is_in_recovery()`

// deltaUnionActiveGenerationsQuery lists the active generation of every
// in-filter scope (both full-active and delta-active scopes): the generation
// the graph must reflect. For a delta it returns the commit its union base
// resolves at, the #8780 union-base commit COALESCEd to the baseline for a
// legacy delta, the same rule the union read applies. An empty filter covers
// every active scope in scope_generations; LIMIT $3 queries
// maxDeltaUnionActiveScopes+1 rows so ReadDeltaUnionActive fails closed when
// active scopes exceed the cap instead of silently truncating (#12300).
const deltaUnionActiveGenerationsQuery = `
SELECT scope_id, generation_id, is_delta,
       COALESCE(delta_union_base_commit_sha, delta_baseline_commit_sha, '')
FROM scope_generations
WHERE status = 'active'
  AND ($1 OR scope_id = ANY($2))
ORDER BY scope_id
LIMIT $3
`

// deltaUnionActiveBaseQuery resolves, for each delta-active scope, the same
// base the union read resolves: the newest projected full generation at the
// union-base commit (#8780), intact statuses first. It is a deliberate second spelling
// of the union's base rule (deltaUnionBaseQuery), never a call into it, so
// one bug cannot hide in both.
const deltaUnionActiveBaseQuery = `
SELECT DISTINCT ON (a.scope_id)
    a.scope_id, g.generation_id
FROM (SELECT unnest($1::text[]) AS scope_id, unnest($2::text[]) AS baseline) AS a
JOIN scope_generations AS g
  ON g.scope_id = a.scope_id
 AND g.is_delta = false
 AND g.activated_at IS NOT NULL
 AND g.status IN ('active', 'completed', 'superseded')
 AND g.source_commit_sha = a.baseline
ORDER BY a.scope_id, (g.status IN ('active', 'completed')) DESC, g.ingested_at DESC, g.generation_id DESC
`

// deltaUnionActiveFactsQuery reads every fact of the wanted generations with
// the per-row file attribution the assembly needs. Tombstones ride along
// with their flag; the assembly excludes them from both sides. The Entity
// flag counts only the entity types the graph readers count: both readers
// count (f)-[:CONTAINS]->(e:Function) nodes, and the projection writes only
// function/Function content_entity rows as :Function nodes under the file
// (Module, Parameter, and Variable skip the generic phase-E entity write),
// so flagging every content_entity row would read correct graphs as Drifted.
// Both payload casings ride along: collectors emit function and Function.
const deltaUnionActiveFactsQuery = `
SELECT fr.scope_id,
       NULLIF(fr.payload ->> 'repo_id', ''),
       fr.generation_id,
       g.status,
       g.is_delta,
       fr.fact_kind,
       fr.stable_fact_key,
       CASE WHEN fr.fact_kind IN ('file', 'content_entity', 'parsed_file_data') THEN COALESCE(fr.payload ->> 'relative_path', '')
            WHEN fr.fact_kind = 'content' THEN COALESCE(fr.payload ->> 'content_path', '')
            ELSE '' END,
       fr.is_tombstone,
       (fr.fact_kind = 'content_entity' AND COALESCE(fr.payload ->> 'entity_type', '') IN ('function', 'Function'))
FROM (SELECT unnest($1::text[]) AS scope_id, unnest($2::text[]) AS generation_id) AS wanted
JOIN scope_generations AS g USING (scope_id, generation_id)
JOIN fact_records AS fr USING (scope_id, generation_id)
LIMIT $3
`

// deltaUnionActiveDeltaRepoQuery reads the active deltas' repository facts,
// the independent source of their touched paths and baselines.
const deltaUnionActiveDeltaRepoQuery = `
SELECT fr.scope_id,
       fr.payload -> 'delta_relative_paths',
       fr.payload -> 'delta_deleted_relative_paths'
FROM (SELECT unnest($1::text[]) AS scope_id, unnest($2::text[]) AS generation_id) AS wanted
JOIN fact_records AS fr USING (scope_id, generation_id)
WHERE fr.fact_kind = 'repository'
  AND COALESCE(fr.payload ->> 'delta_generation', 'false') = 'true'
`

// Closed step labels carried on DeltaUnionReadError. They name the
// statement that failed and are the only detail the route logs beside
// the SQLSTATE.
const (
	// DeltaUnionStepPrimary is the pg_is_in_recovery probe.
	DeltaUnionStepPrimary = "primary_check"
	// DeltaUnionStepActiveGenerations is the active-generations read.
	DeltaUnionStepActiveGenerations = "active_generations"
	// DeltaUnionStepBaseGenerations is the union-base resolution.
	DeltaUnionStepBaseGenerations = "base_generations"
	// DeltaUnionStepFacts is the wanted-generation facts read.
	DeltaUnionStepFacts = "facts"
	// DeltaUnionStepDeltaPaths is the delta repository-paths read.
	DeltaUnionStepDeltaPaths = "delta_paths"
)

// DeltaUnionReadError is a failed ACTIVE-side read: the closed step
// label, the SQLSTATE when the server sent one, and the cause. Unwrap
// returns the cause, so context.Canceled and context.DeadlineExceeded
// stay visible to the route's 499 and fixed-500 mapping.
type DeltaUnionReadError struct {
	// Step is one of the DeltaUnionStep* labels.
	Step string
	// SQLStateCode is the five-character SQLSTATE, empty when the
	// failure was not a server error.
	SQLStateCode string
	// Err is the cause.
	Err error
}

// Error renders the step, the SQLSTATE, and the cause.
func (e *DeltaUnionReadError) Error() string {
	if e.SQLStateCode != "" {
		return fmt.Sprintf("adminread: read delta union %s (sqlstate %s): %v", e.Step, e.SQLStateCode, e.Err)
	}
	return fmt.Sprintf("adminread: read delta union %s: %v", e.Step, e.Err)
}

// Unwrap returns the cause.
func (e *DeltaUnionReadError) Unwrap() error { return e.Err }

// DeltaUnionStep returns the closed step label. The api package reads
// it through a structural interface, so it never imports this package
// or pgx.
func (e *DeltaUnionReadError) DeltaUnionStep() string { return e.Step }

// SQLState returns the SQLSTATE, empty when none was sent.
func (e *DeltaUnionReadError) SQLState() string { return e.SQLStateCode }

// deltaUnionReplicaError is the primary-only refusal.
type deltaUnionReplicaError struct{}

// Error renders the refusal without any connection detail.
func (deltaUnionReplicaError) Error() string {
	return "adminread: delta union completeness requires the primary; the reader DSN targets a hot standby"
}

// DeltaUnionUnconfigured reports that the lane is unconfigured on this
// instance: the route answers the permanent unconfigured 503.
func (deltaUnionReplicaError) DeltaUnionUnconfigured() bool { return true }

// ErrDeltaUnionReplica reports a read refused because the reader DSN
// targets a hot standby. It is wrapped in a DeltaUnionReadError for the
// primary_check step.
var ErrDeltaUnionReplica error = deltaUnionReplicaError{}

// Compile-time proof the store satisfies the pinned ACTIVE-side port.
var _ apilibadmin.DeltaUnionActiveSource = (*Store)(nil)

// deltaUnionActiveGen is one in-filter active generation.
type deltaUnionActiveGen struct {
	scope, generation, baseline string
	isDelta                     bool
}

// stepError wraps err for step with its SQLSTATE.
func stepError(step string, err error) error {
	readErr := &DeltaUnionReadError{Step: step, Err: err}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		readErr.SQLStateCode = pgErr.Code
	}
	return readErr
}

// recordDeltaSpan records one postgresql/read span for a statement.
func recordDeltaSpan(ctx context.Context, name string) {
	storespans.RecordStoreSpan(ctx, storespans.StoreSpan{
		System:    storespans.StoreSystemPostgreSQL,
		Operation: storespans.StoreOpRead,
		Name:      "admin delta-union " + name,
	})
}

// interner returns one canonical copy per distinct string.
type interner map[string]string

func (in interner) of(s string) string {
	if v, ok := in[s]; ok {
		return v
	}
	in[s] = s
	return s
}

// ReadDeltaUnionActive reads the ACTIVE side for the completeness
// check: for every in-filter scope, its active generation plus, when
// the active generation is a delta, the union's base full generation at
// its baseline. It follows the core flow statement for statement; see
// the file comment for the satellite-only guards.
func (s *Store) ReadDeltaUnionActive(ctx context.Context, scopeIDs []string) (apilibadmin.DeltaUnionActiveSnapshot, error) {
	if s == nil || s.pool == nil {
		return apilibadmin.DeltaUnionActiveSnapshot{}, fmt.Errorf("adminread: store is not configured")
	}
	nonBlank := 0
	for _, id := range scopeIDs {
		if strings.TrimSpace(id) != "" {
			nonBlank++
		}
	}
	if nonBlank == 0 {
		return apilibadmin.DeltaUnionActiveSnapshot{}, fmt.Errorf("adminread: %w", apilibadmin.ErrDeltaUnionScopeRequired)
	}
	if err := s.requirePrimary(ctx); err != nil {
		return apilibadmin.DeltaUnionActiveSnapshot{}, err
	}
	in := interner{}
	snapshot := apilibadmin.DeltaUnionActiveSnapshot{Deltas: make(map[string]apilibadmin.DeltaUnionDeltaPaths)}
	actives, err := s.readActiveGenerations(ctx, scopeIDs, in)
	if err != nil {
		return apilibadmin.DeltaUnionActiveSnapshot{}, err
	}
	if len(actives) == 0 {
		return snapshot, nil
	}
	wantedScopes := make([]string, 0, len(actives))
	wantedGens := make([]string, 0, len(actives))
	var deltaScopes, deltaBaselines []string
	for _, gen := range actives {
		wantedScopes = append(wantedScopes, gen.scope)
		wantedGens = append(wantedGens, gen.generation)
		if gen.isDelta && strings.TrimSpace(gen.baseline) != "" {
			deltaScopes = append(deltaScopes, gen.scope)
			deltaBaselines = append(deltaBaselines, strings.TrimSpace(gen.baseline))
		}
	}
	if len(deltaScopes) != 0 {
		wantedScopes, wantedGens, err = s.readBaseGenerations(ctx, deltaScopes, deltaBaselines, wantedScopes, wantedGens, in)
		if err != nil {
			return apilibadmin.DeltaUnionActiveSnapshot{}, err
		}
	}
	snapshot.Rows, err = s.readFacts(ctx, wantedScopes, wantedGens, in)
	if err != nil {
		return apilibadmin.DeltaUnionActiveSnapshot{}, err
	}
	if len(deltaScopes) != 0 {
		if err := s.readDeltaPaths(ctx, actives, deltaScopes, deltaBaselines, snapshot.Deltas, in); err != nil {
			return apilibadmin.DeltaUnionActiveSnapshot{}, err
		}
	}
	return snapshot, nil
}

// requirePrimary refuses a hot standby before any ACTIVE read. A standby
// refusal from the connect-time pin (a pooler repointing an open
// connection past the pin) is the same verdict as an in-recovery answer:
// the permanent unconfigured 503. Only ErrNotPrimary maps; superuser and
// read-only pin errors stay primary-step failures.
func (s *Store) requirePrimary(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, deltaUnionPrimaryQuery)
	if err != nil {
		if errors.Is(err, adminwrite.ErrNotPrimary) {
			return stepError(DeltaUnionStepPrimary, ErrDeltaUnionReplica)
		}
		return stepError(DeltaUnionStepPrimary, err)
	}
	defer rows.Close()
	inRecovery := false
	if rows.Next() {
		if err := rows.Scan(&inRecovery); err != nil {
			return stepError(DeltaUnionStepPrimary, err)
		}
	}
	if err := rows.Err(); err != nil {
		return stepError(DeltaUnionStepPrimary, err)
	}
	recordDeltaSpan(ctx, "primary-check")
	if inRecovery {
		return stepError(DeltaUnionStepPrimary, ErrDeltaUnionReplica)
	}
	return nil
}

// readActiveGenerations lists the in-filter active generations. The
// filter is never empty here, so $1 is always false (core passes
// len(scopeIDs) == 0). The query asks for scopeCap+1 rows; one row
// past the cap fails closed with a scopes AtLeast cap error and no
// snapshot (core #12300), never a silently truncated scope list.
func (s *Store) readActiveGenerations(ctx context.Context, scopeIDs []string, in interner) ([]deltaUnionActiveGen, error) {
	limit := s.scopeCap()
	rows, err := s.pool.Query(ctx, deltaUnionActiveGenerationsQuery, len(scopeIDs) == 0, scopeIDs, limit+1)
	if err != nil {
		return nil, stepError(DeltaUnionStepActiveGenerations, err)
	}
	defer rows.Close()
	var actives []deltaUnionActiveGen
	for rows.Next() {
		if len(actives) >= limit {
			return nil, stepError(DeltaUnionStepActiveGenerations, &apilibadmin.DeltaUnionCapError{
				Count: limit + 1, Limit: limit, Unit: DeltaUnionScopeCapUnit, AtLeast: true,
			})
		}
		var gen deltaUnionActiveGen
		if err := rows.Scan(&gen.scope, &gen.generation, &gen.isDelta, &gen.baseline); err != nil {
			return nil, stepError(DeltaUnionStepActiveGenerations, err)
		}
		gen.scope, gen.generation = in.of(gen.scope), in.of(gen.generation)
		actives = append(actives, gen)
	}
	if err := rows.Err(); err != nil {
		return nil, stepError(DeltaUnionStepActiveGenerations, err)
	}
	recordDeltaSpan(ctx, "active-generations")
	return actives, nil
}

// readBaseGenerations resolves each delta's union base and appends it
// to the wanted pairs, in core order.
func (s *Store) readBaseGenerations(ctx context.Context, deltaScopes, deltaBaselines, wantedScopes, wantedGens []string, in interner) ([]string, []string, error) {
	rows, err := s.pool.Query(ctx, deltaUnionActiveBaseQuery, deltaScopes, deltaBaselines)
	if err != nil {
		return nil, nil, stepError(DeltaUnionStepBaseGenerations, err)
	}
	defer rows.Close()
	for rows.Next() {
		var scope, generation string
		if err := rows.Scan(&scope, &generation); err != nil {
			return nil, nil, stepError(DeltaUnionStepBaseGenerations, err)
		}
		wantedScopes = append(wantedScopes, in.of(scope))
		wantedGens = append(wantedGens, in.of(generation))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, stepError(DeltaUnionStepBaseGenerations, err)
	}
	recordDeltaSpan(ctx, "base-generations")
	return wantedScopes, wantedGens, nil
}

// readFacts reads every fact of the wanted generations, dropping rows
// with no repo_id and aborting one row past the fact-row cap. The SQL
// LIMIT binds cap+1 so the database stops at the sentinel row (core
// #11734); the scan count past the cap raises the AtLeast cap error.
func (s *Store) readFacts(ctx context.Context, wantedScopes, wantedGens []string, in interner) ([]apilibadmin.DeltaUnionActiveRow, error) {
	limit := s.factRowCap()
	rows, err := s.pool.Query(ctx, deltaUnionActiveFactsQuery, wantedScopes, wantedGens, limit+1)
	if err != nil {
		return nil, stepError(DeltaUnionStepFacts, err)
	}
	defer rows.Close()
	scanned := 0
	var out []apilibadmin.DeltaUnionActiveRow
	for rows.Next() {
		scanned++
		if scanned > limit {
			return nil, stepError(DeltaUnionStepFacts, &apilibadmin.DeltaUnionCapError{
				Count: scanned, Limit: limit, Unit: DeltaUnionFactRowCapUnit, AtLeast: true,
			})
		}
		var (
			row    apilibadmin.DeltaUnionActiveRow
			repoID *string
		)
		if err := rows.Scan(&row.ScopeID, &repoID, &row.GenerationID, &row.GenerationStatus,
			&row.IsDelta, &row.Kind, &row.StableKey, &row.Path, &row.Tombstone, &row.Entity); err != nil {
			return nil, stepError(DeltaUnionStepFacts, err)
		}
		if repoID == nil || strings.TrimSpace(*repoID) == "" {
			continue
		}
		row.RepoID = in.of(strings.TrimSpace(*repoID))
		row.ScopeID, row.GenerationID = in.of(row.ScopeID), in.of(row.GenerationID)
		row.GenerationStatus, row.Kind, row.Path = in.of(row.GenerationStatus), in.of(row.Kind), in.of(row.Path)
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, stepError(DeltaUnionStepFacts, err)
	}
	recordDeltaSpan(ctx, "facts")
	return out, nil
}

// readDeltaPaths reads each active delta's touched paths and baseline,
// ignoring malformed path JSON exactly as core does.
func (s *Store) readDeltaPaths(ctx context.Context, actives []deltaUnionActiveGen, deltaScopes, deltaBaselines []string, out map[string]apilibadmin.DeltaUnionDeltaPaths, in interner) error {
	deltaGens := make([]string, 0, len(deltaScopes))
	byScope := make(map[string]deltaUnionActiveGen, len(actives))
	for _, gen := range actives {
		byScope[gen.scope] = gen
	}
	for _, scope := range deltaScopes {
		deltaGens = append(deltaGens, byScope[scope].generation)
	}
	rows, err := s.pool.Query(ctx, deltaUnionActiveDeltaRepoQuery, deltaScopes, deltaGens)
	if err != nil {
		return stepError(DeltaUnionStepDeltaPaths, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			scope      string
			changedRaw []byte
			deletedRaw []byte
		)
		if err := rows.Scan(&scope, &changedRaw, &deletedRaw); err != nil {
			return stepError(DeltaUnionStepDeltaPaths, err)
		}
		paths := apilibadmin.DeltaUnionDeltaPaths{}
		_ = json.Unmarshal(changedRaw, &paths.Changed)
		_ = json.Unmarshal(deletedRaw, &paths.Deleted)
		for i := range paths.Changed {
			paths.Changed[i] = in.of(paths.Changed[i])
		}
		for i := range paths.Deleted {
			paths.Deleted[i] = in.of(paths.Deleted[i])
		}
		for i := range deltaScopes {
			if deltaScopes[i] == scope {
				paths.BaselineCommit = deltaBaselines[i]
				break
			}
		}
		out[in.of(scope)] = paths
	}
	if err := rows.Err(); err != nil {
		return stepError(DeltaUnionStepDeltaPaths, err)
	}
	recordDeltaSpan(ctx, "delta-paths")
	return nil
}
