// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package adminread is the satellite reader-role PG store behind the
// work-items query native lane (satellite eshu-hq/eshu-api#335), the
// dead-letters query native lane (satellite eshu-hq/eshu-api#324),
// the decisions query native lane (satellite eshu-hq/eshu-api#325),
// the input-invalid-facts query native lane (satellite
// eshu-hq/eshu-api#326), the poisoned-links query native lane
// (satellite eshu-hq/eshu-api#319), the replay-events query native
// lane (satellite eshu-hq/eshu-api#332), and the reindex-progress
// read native lane (satellite eshu-hq/eshu-api#170), plus the
// ACTIVE-side reader behind the flag-gated delta-union completeness
// lane (satellite eshu-hq/eshu-api#169, deltaunion.go), plus the
// collector-failures discovery reader (satellite eshu-hq/eshu-api#322,
// collectorfailures.go) and the acknowledgements reader (satellite
// eshu-hq/eshu-api#321, collectoracks.go). Those two are the
// differential oracle, not wired: since #322 PR 1 both lanes serve
// through core's reader (internal/failureread) on their own pool, and
// the follow-up removes these readers. It implements
// the pinned apilib WorkItemStore, DeadLetterStore, DecisionStore,
// InputInvalidStore, PoisonedLinkStore, ReplayEventStore, and
// MaintenanceStore ports, the DeltaUnionActiveSource port, the
// CollectorFailureStore port, and the TerminalFailureAckReader port
// over bounded SELECTs, issuing no
// writes, no DDL, and no lock or advisory calls — every query is
// grantable to a read-only role, which is the constraint this package
// exists to hold (work-items lane, in workitems.go; the dead-letters lane documents
// its own contract in deadletters.go, the decisions lane in
// decisions.go, the input-invalid-facts lane in inputinvalid.go, the
// poisoned-links lane in poisonedlinks.go, the replay-events lane
// in replayevents.go, and the reindex-progress lane in
// reindexprogress.go):
//
//   - the only table touched is fact_work_items, SELECT only;
//   - the only columns read are work_item_id, scope_id,
//     generation_id, stage, domain, status, attempt_count,
//     replay_attempt_baseline, lease_owner, failure_class,
//     failure_message, created_at, updated_at, visible_at, and
//     failure_details — every one a plain column SELECT, grantable
//     to a reader with GRANT SELECT ON fact_work_items;
//   - the operator_note/prior_failure fold re-derives from
//     failure_details in Go (mirroring core
//     applyWorkItemDetails), so no JSONB operator or stored
//     function enters the grant surface.
//
// Reader wiring (out-of-band, never in serving pods):
//
//	CREATE ROLE eshu_api_admin_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_admin_read;
//	GRANT USAGE ON SCHEMA public TO eshu_api_admin_read;
//	GRANT SELECT ON fact_work_items TO eshu_api_admin_read;
//	GRANT SELECT ON ingestion_scopes TO eshu_api_admin_read;
//	GRANT SELECT ON projection_decisions TO eshu_api_admin_read;
//	GRANT SELECT ON projection_decision_evidence TO eshu_api_admin_read;
//	GRANT SELECT ON reducer_input_invalid_facts TO eshu_api_admin_read;
//	GRANT SELECT ON changed_since_scope_cursor TO eshu_api_admin_read;
//	GRANT SELECT ON fact_replay_events TO eshu_api_admin_read;
//	GRANT SELECT ON runtime_ingester_control TO eshu_api_admin_read;
//	GRANT SELECT ON repository_reindex_requests TO eshu_api_admin_read;
//	GRANT SELECT ON scope_generations TO eshu_api_admin_read;
//	GRANT SELECT (scope_id, generation_id, fact_kind, stable_fact_key, is_tombstone, payload) ON fact_records TO eshu_api_admin_read;
//	GRANT SELECT (instance_id, collector_kind, enabled, deactivated_at, extension_hosted, scan_interval_ns, projection_current) ON collector_instances TO eshu_api_admin_read;
//	GRANT SELECT (work_item_id, collector_kind, collector_instance_id, scope_id, status, updated_at, last_failure_class, last_failure_operation) ON workflow_work_items TO eshu_api_admin_read;
//	GRANT SELECT (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, acknowledged_at) ON collector_terminal_failure_acknowledgements TO eshu_api_admin_read;
//	GRANT SELECT (collector_kind, collector_instance_id, scope_id, failure_class, failure_at, work_item_id, reason, actor_class, correlation_id, acknowledged_at) ON collector_terminal_failure_acknowledgements TO eshu_api_admin_read;
//	GRANT SELECT (instance_id, collector_kind, extension_hosted, projection_current) ON collector_instances TO eshu_api_admin_read;
//
// The ingestion_scopes grant serves only the dead-letters lane
// (satellite eshu-hq/eshu-api#324), which joins it for the collector
// kind: still SELECT-only, still grantable to a reader. The
// projection_decisions and projection_decision_evidence grants serve
// only the decisions lane (satellite eshu-hq/eshu-api#325), which
// reads the pair plus the per-decision fan-out: still SELECT-only,
// still grantable to a reader. The reducer_input_invalid_facts grant
// serves only the input-invalid-facts lane (satellite
// eshu-hq/eshu-api#326), which reads the quarantine join to the
// already-granted ingestion_scopes: still SELECT-only, still
// grantable to a reader. The changed_since_scope_cursor grant serves
// only the poisoned-links lane (satellite eshu-hq/eshu-api#319),
// which reads the cursor join to the already-granted
// ingestion_scopes: still SELECT-only, still grantable to a reader.
// The fact_replay_events grant serves only the replay-events lane
// (satellite eshu-hq/eshu-api#332): still SELECT-only, still
// grantable to a reader. The runtime_ingester_control,
// repository_reindex_requests, and
// scope_generations grants serve only the reindex-progress lane
// (satellite eshu-hq/eshu-api#170): still SELECT-only, still
// grantable to a reader. The column-level fact_records grant serves
// only the delta-union completeness lane (satellite
// eshu-hq/eshu-api#169), which also reads the already-granted
// scope_generations: still SELECT-only, and narrower than the
// table-level sibling grants, but payload is the whole JSONB column,
// so the role can read every fact payload (a column grant cannot
// narrow JSON keys). That residual is accepted for ops-qa only and is
// recorded in the census security checklist and on #169. The lane is
// primary-only: it refuses a hot standby (pg_is_in_recovery), so its
// enablement needs a DSN on the primary and the primary-line budget
// re-size the census records.
//
// The five collector-failure grant lines below are the oracle readers'
// manifests (differential oracle, not wired, removed in the follow-up):
// the served lanes use the dedicated reader role holding
// coreserve.CollectorFailureReadGrants instead (internal/failureread).
//
// The three column-level grants on collector_instances,
// workflow_work_items, and collector_terminal_failure_acknowledgements
// serve only the flag-gated collector-failures query lane (satellite
// eshu-hq/eshu-api#322, collectorfailures.go). They are exactly core's
// manifest (CollectorFailuresGrants, derived from the pinned core doc):
// the role is never granted collector_instances.configuration (free
// JSONB that can hold secret material), the projection digest or
// version, last_failure_message, or last_failure_status_code, and that
// manifest alone grants no acknowledgement reason, actor_class,
// actor_id_hash, correlation_id, or work_item_id column, so a SELECT of
// any of them, a SELECT *, a whole-row reference, or row_to_json fails
// with 42501. The lane reads the typed #11715 projection (core
// migration 367) instead of configuration, and fails closed on a row
// whose projection is not current. Like the delta-union lane it is
// primary-only, with the same enablement precondition.
//
// The last two column-level grants serve only the flag-gated
// acknowledgements query lane (satellite eshu-hq/eshu-api#321,
// collectoracks.go; CollectorAcksGrants). The acknowledgement grant is
// core's ten-column select list, because core's response carries
// reason, actor_class, correlation_id, and work_item_id; the instance
// grant is the four projection columns the lane's targeted instance
// read selects. Once both manifests are applied, the shared role can
// read those four acknowledgement columns, so the #322 42501 probes on
// reason and work_item_id hold for the #322 manifest alone.
// actor_id_hash, configuration, the projection digest and version, and
// every workflow_work_items column outside the #322 grant stay
// ungranted under the union. Primary-only, same precondition.
//
// The serving pods authenticate AS that role with a per-role
// password granted via the secret store; the DSN travels by
// environment only (ESHU_API_ADMIN_READ_DSN), never by flag. Any future
// column that needs more than SELECT stops here and escalates —
// this package never takes writer credentials.
//
// Pool sizing is the census-recorded replica line at ops-qa scale
// (see docs/decisions/admin-p0-census.md #335): PerReplicaMaxConns
// (default 5) x (MaxReplicas 1 + SurgeReplicas 1) + CoreAPIBudget 0
// + Headroom 10 <= ServerMaxConnections 100. NewStore validates that
// arithmetic and fails closed on any violation, so an oversized
// ESHU_API_ADMIN_READ_MAX_CONNS refuses to start instead of overrunning
// the server ceiling.
package adminread

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// Environment inputs for the reader-role DSN config. The DSN travels
// by environment only (secretKeyRef-mounted, never a flag or a
// default); an empty value fails closed and the lane answers the
// local 503 until the operator mounts it.
const (
	// AdminReadDSNEnv names the reader-role DSN variable.
	AdminReadDSNEnv = "ESHU_API_ADMIN_READ_DSN"
	// AdminReadMaxConnsEnv optionally overrides the per-replica pool
	// ceiling. Empty keeps DefaultMaxConns; any other value must
	// parse to a positive integer inside the census budget.
	AdminReadMaxConnsEnv = "ESHU_API_ADMIN_READ_MAX_CONNS"
)

// DefaultMaxConns is the per-replica reader-pool ceiling the census
// budget sizes: 5 x (1 + 1) + 0 + 10 = 20 <= 100 at ops-qa scale.
const DefaultMaxConns = 5

// Census-pinned replica-line budget inputs (ops-qa scale, carried
// from the sessionstore 002 worked example: replicas=1, surge=1, no
// HPA; the reader line carries no standing core-api budget because it
// rides the read replica, and keeps the same ops headroom of 10).
const (
	budgetServerMaxConns = 100
	budgetCoreAPIBudget  = 0
	budgetHeadroom       = 10
	budgetMaxReplicas    = 1
	budgetSurgeReplicas  = 1
)

// openTimeout bounds pool establishment at startup: a hanging
// database must fail the boot fast, not stall the serving pod.
const openTimeout = 5 * time.Second

// Config is the bounded reader-role DSN config. DSN authenticates as
// the SELECT-only role; MaxConns of 0 keeps DefaultMaxConns.
type Config struct {
	DSN      string
	MaxConns int32
}

// LoadConfigFromEnv reads the reader-role DSN config from the
// environment. An empty DSN fails closed; an explicit MaxConns must
// parse to a positive integer inside the census budget — anything
// else fails closed instead of starting an unbounded or oversized
// pool.
func LoadConfigFromEnv(getenv func(string) string) (Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	dsn := strings.TrimSpace(getenv(AdminReadDSNEnv))
	if dsn == "" {
		return Config{}, fmt.Errorf("adminread: credential %s unset, refusing to start", AdminReadDSNEnv)
	}
	maxConns := int32(DefaultMaxConns)
	if raw := strings.TrimSpace(getenv(AdminReadMaxConnsEnv)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 {
			return Config{}, fmt.Errorf("adminread: %s = %q is not a positive integer, refusing to start", AdminReadMaxConnsEnv, raw)
		}
		maxConns = int32(parsed)
	}
	cfg := Config{DSN: dsn, MaxConns: maxConns}
	if err := ReaderBudget(int(maxConns)).Validate(); err != nil {
		return Config{}, fmt.Errorf("adminread: %w", err)
	}
	return cfg, nil
}

// ReaderBudget builds the census-recorded replica-line budget for a
// per-replica ceiling: the same global arithmetic poolbudget
// Budget enforces, with the census-pinned inputs above.
func ReaderBudget(maxConns int) poolbudget.Budget {
	return poolbudget.Budget{
		ServerMaxConnections: budgetServerMaxConns,
		CoreAPIBudget:        budgetCoreAPIBudget,
		Headroom:             budgetHeadroom,
		MaxReplicas:          budgetMaxReplicas,
		SurgeReplicas:        budgetSurgeReplicas,
		PerReplicaMaxConns:   maxConns,
	}
}

// Pool is the query surface Store reads through: *pgxpool.Pool in
// production, fakes in unit tests. It mirrors the core reader seam
// (db.Queryer): the store owns the SQL, the pool owns the wire. It is
// exported so the zero-core proof can drive the real store read path
// over a fake pool without a live database.
type Pool interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Close()
}

// pool is the pre-export name kept as an alias so existing call sites
// read unchanged.
type pool = Pool

// Store is the reader-role PG WorkItemStore: one pool authenticated
// as the SELECT-only role, serving the bounded work-items list. It
// satisfies apilibadmin.WorkItemStore.
type Store struct {
	pool pool
	// deltaUnionFactRowCap overrides DefaultDeltaUnionFactRowCap for
	// the delta-union ACTIVE read (deltaunion.go); zero keeps the
	// default. In-package tests lower it.
	deltaUnionFactRowCap int
	// now is the clock the collector-failures read sizes its window
	// from (collectorfailures.go); nil keeps the UTC wall clock. Core
	// sizes the same window from its process clock. In-package tests
	// inject it.
	now func() time.Time
}

// newStore binds an open pool. Production opens its pool through
// NewStore; the zero-core proof binds a fake pool through
// NewStoreFromPool to prove the real read path without a live
// database.
func newStore(p pool) *Store {
	return &Store{pool: p}
}

// NewStoreFromPool binds an already-open pool. Production opens its
// pool through NewStore; the proof harness binds a fake pool here so
// the P-READ span evidence can only come from the real store read
// path, never from a fake WorkItemStore.
func NewStoreFromPool(p Pool) *Store {
	return newStore(p)
}

// NewStore opens the reader pool and fails closed on any sizing,
// parse, dial, or ping failure. The pool authenticates as the
// SELECT-only role from cfg; MaxConns of 0 keeps DefaultMaxConns.
func NewStore(ctx context.Context, cfg Config) (*Store, error) {
	if strings.TrimSpace(cfg.DSN) == "" {
		return nil, fmt.Errorf("adminread: reader DSN is unset, refusing to start (set %s)", AdminReadDSNEnv)
	}
	maxConns := cfg.MaxConns
	if maxConns == 0 {
		maxConns = DefaultMaxConns
	}
	if err := ReaderBudget(int(maxConns)).Validate(); err != nil {
		return nil, fmt.Errorf("adminread: %w", err)
	}
	poolCfg, err := pgxpool.ParseConfig(cfg.DSN)
	if err != nil {
		return nil, fmt.Errorf("adminread: parse reader DSN: %w", err)
	}
	poolCfg.MaxConns = maxConns
	opened, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("adminread: open reader pool: %w", err)
	}
	openCtx, cancel := context.WithTimeout(ctx, openTimeout)
	defer cancel()
	if err := opened.Ping(openCtx); err != nil {
		opened.Close()
		return nil, fmt.Errorf("adminread: ping reader pool: %w", err)
	}
	return newStore(opened), nil
}

// Close drains the reader pool. The binary holds the store for the
// process lifetime, so this runs at shutdown only.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}
