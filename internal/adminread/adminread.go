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
// lane (satellite eshu-hq/eshu-api#169, deltaunion.go). The
// collector-failures and acknowledgements reads (satellite
// eshu-hq/eshu-api#322 and #321) are not here: they serve through core's
// reader on their own pool and role (internal/failureread). It implements
// the pinned apilib WorkItemStore, DeadLetterStore, DecisionStore,
// InputInvalidStore, PoisonedLinkStore, ReplayEventStore, and
// MaintenanceStore ports and the DeltaUnionActiveSource port over
// bounded SELECTs, issuing no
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
//	CREATE ROLE eshu_api_read WITH LOGIN;
//	GRANT CONNECT ON DATABASE <core> TO eshu_api_read;
//	GRANT USAGE ON SCHEMA public TO eshu_api_read;
//	GRANT SELECT ON fact_work_items TO eshu_api_read;
//	GRANT SELECT ON ingestion_scopes TO eshu_api_read;
//	GRANT SELECT ON projection_decisions TO eshu_api_read;
//	GRANT SELECT ON projection_decision_evidence TO eshu_api_read;
//	GRANT SELECT ON reducer_input_invalid_facts TO eshu_api_read;
//	GRANT SELECT ON changed_since_scope_cursor TO eshu_api_read;
//	GRANT SELECT ON fact_replay_events TO eshu_api_read;
//	GRANT SELECT ON runtime_ingester_control TO eshu_api_read;
//	GRANT SELECT ON repository_reindex_requests TO eshu_api_read;
//	GRANT SELECT ON scope_generations TO eshu_api_read;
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
// grantable to a reader. The delta-union completeness lane (satellite
// eshu-hq/eshu-api#169) reads the same tables through its own role
// and pool (internal/deltaunionread, eshu_api_delta_union_read):
// its column-level grants live in deltaunionread.ReadGrants, and the
// census security checklist records them as revocable from this role
// wherever they were applied for #169. The ACTIVE-side reader in
// deltaunion.go is primary-only: it refuses a hot standby
// (pg_is_in_recovery), so its enablement needs a DSN on the primary
// and the primary-line budget re-size the census records.
//
// The serving pods authenticate AS that role with a per-role
// password granted via the secret store; the DSN travels by
// environment only (ESHU_API_READ_DSN (internal/pgpools, role eshu_api_read)), never by flag. Any future
// column that needs more than SELECT stops here and escalates —
// this package never takes writer credentials.
//
// Pool sizing is the census-recorded replica line at ops-qa scale
// (see docs/decisions/admin-p0-census.md #335): PerReplicaMaxConns
// (default 5) x (MaxReplicas 1 + SurgeReplicas 1) + CoreAPIBudget 0
// + Headroom 10 <= ServerMaxConnections 100. NewStore validates that
// arithmetic and fails closed on any violation, so an oversized
// ESHU_API_READ_MAX_CONNS refuses to start instead of overrunning
// the server ceiling.
package adminread

import (
	"context"
)

// Pool is the query surface Store reads through: the shared
// cohesive read pool (NewStoreFromSQLDB, #889) in production, fakes in unit tests. It mirrors the core reader seam
// (db.Queryer): the store owns the SQL, the pool owns the wire. It is
// exported so the zero-core proof can drive the real store read path
// over a fake pool without a live database.
type Pool interface {
	Query(ctx context.Context, sql string, args ...any) (Rows, error)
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
	// deltaUnionScopeCap overrides DefaultDeltaUnionScopeCap for the
	// delta-union ACTIVE read (deltaunion.go); zero keeps the default.
	// In-package tests lower it.
	deltaUnionScopeCap int
}

// newStore binds an open pool. Production binds the shared read
// pool through NewStoreFromSQLDB; the zero-core proof binds a fake pool through
// NewStoreFromPool to prove the real read path without a live
// database.
func newStore(p pool) *Store {
	return &Store{pool: p}
}

// NewStoreFromPool binds an already-open pool. Production binds
// through NewStoreFromSQLDB; the proof harness binds a fake pool here so
// the P-READ span evidence can only come from the real store read
// path, never from a fake WorkItemStore.
func NewStoreFromPool(p Pool) *Store {
	return newStore(p)
}

// Close drains the reader pool. The binary holds the store for the
// process lifetime, so this runs at shutdown only.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}
