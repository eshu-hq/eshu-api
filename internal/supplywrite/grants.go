// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package supplywrite

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the L-SUPPRESS (#443) writer census of the suppression
// writer role, derived live from the Upsert transaction only —
// postgres.VulnerabilitySuppressionStore.Upsert and its helpers at
// the pinned parent (see grants_pin_test.go) — and settled column
// by column on a disposable PG18 running the real migrated schema
// (the live proof's necessity sweep re-proves every row: revoke
// one column privilege and the upsert degrades). coreserve v0.6.2
// exports no suppression-write manifest, so the rows are
// dest-authored — but in core's own grant vocabulary: rendering
// goes through coreserve.AdminMutationGrant.Statement, so no GRANT
// text is copied. The boot probe is dest-owned (probe.go).
//
// The transaction, statement by statement
// (vulnerability_suppression_store.go unless named):
//
//   - ensureVulnerabilitySuppressionScopeQuery: INSERT INTO
//     ingestion_scopes (12 columns) ON CONFLICT (scope_id) DO
//     NOTHING. The arbiter demands SELECT on scope_id (settled
//     live on the fences and work-item arbiters below; the lock
//     read needs the same column anyway).
//   - lockVulnerabilitySuppressionScopeQuery: SELECT scope_id ...
//     FOR UPDATE. The lock-read privilege form is settled live:
//     SELECT on scope_id alone is denied, and column-level UPDATE
//     on any one table column serves — there is no grantable
//     "SELECT FOR UPDATE" privilege (has_column_privilege rejects
//     the name). The touch UPDATE's three columns below carry
//     that UPDATE, so no extra row exists for the lock; the probe
//     judges the two privileges per row and their conjunction is
//     the lock capability.
//   - latestVulnerabilitySuppressionGenerationQuery: SELECT
//     generation_id, status, ingested_at FROM scope_generations
//     WHERE scope_id ... ORDER BY ingested_at, generation_id —
//     SELECT (generation_id, ingested_at, scope_id, status).
//   - listVulnerabilitySuppressionPayloadsQuery (the payload
//     reload): SELECT stable_fact_key, payload FROM fact_records
//     WHERE scope_id, generation_id, fact_kind, is_tombstone —
//     those six columns of the fact_records SELECT row.
//   - insertVulnerabilitySuppressionGeneration: INSERT INTO
//     scope_generations (12 columns).
//   - writeVulnerabilitySuppressionFacts → upsertStreamingFacts →
//     upsertFactBatchClassified (facts_streaming.go): INSERT INTO
//     fact_records (all 18 columns, including domain_family since
//     eshu#12863/#12871) ON CONFLICT (domain_family, fact_id) DO
//     UPDATE SET (the 14 non-key columns; domain_family is a pure
//     function of fact_kind and listed in factGuardKeyColumns, so
//     neither DO UPDATE SET nor the guard legs touch it) WHERE
//     fencing and owner guards plus the twelve IS DISTINCT FROM
//     legs, RETURNING fact_id. Settled live: the ON CONFLICT arbiter
//     demands SELECT on both domain_family and fact_id, the DO
//     UPDATE demands SELECT on every SET column (revoking SELECT on
//     observed_at or ingested_at — the two SET columns the payload
//     reload never reads — denies the statement), the guard legs
//     demand SELECT on the twelve compared columns plus scope_id
//     and generation_id, and RETURNING demands SELECT on fact_id;
//     the union is SELECT on all 18 columns. The RETURNING-absent
//     classifier (selectUnchangedFactIDs, unchanged_guard.go)
//     never executes on this path — fact ids are
//     generation-scoped hashes, so a fresh generation's batch is
//     always fully accepted — and its compare columns are a
//     subset of the SELECT row the guard and SET lists already
//     demand, so it adds no row either way.
//   - ProjectorQueue.Enqueue (projector_queue_sql.go,
//     enqueueProjectorWorkQuery): INSERT INTO fact_work_items
//     (18 columns) ON CONFLICT (work_item_id) DO NOTHING; the
//     arbiter demands SELECT on work_item_id (settled live).
//     Since the v0.8.1 parent, an Enqueue that inserts a row
//     then runs pg_notify on the eshu_work_wake_projector channel
//     inside the same transaction (wake/notify.go
//     NotifyProjector) and fails the upsert if it fails. That
//     call rides PostgreSQL's default PUBLIC EXECUTE on
//     pg_catalog.pg_notify, so it adds no row here; a cluster
//     that revokes that EXECUTE from PUBLIC breaks the lane.
//   - The scope touch: UPDATE ingestion_scopes SET observed_at,
//     ingested_at, status = CASE WHEN active_generation_id IS
//     NULL THEN 'pending' ELSE status END WHERE scope_id. UPDATE
//     on the three SET columns; the CASE and WHERE reads demand
//     SELECT on active_generation_id, status, and scope_id
//     (settled live: without the CASE columns the statement is
//     denied; SELECT on the two timestamp SET columns is not
//     demanded by a plain UPDATE and is not granted).
//
// Trigger-internal accesses, proven on the real migrated schema
// (every non-internal trigger on the four written tables was
// opened; only the ones that can fire on this transaction's
// statements matter):
//
//   - projector_scope_claim_fences_on_scope_insert (migration
//     130, invoker rights) fires on the ensure-scope INSERT when
//     the scope row is first created and runs INSERT INTO
//     projector_scope_claim_fences (scope_id, fence) ON CONFLICT
//     DO NOTHING as the writer role — INSERT (fence, scope_id)
//     plus the arbiter's SELECT (scope_id), both settled live
//     (INSERT alone is still denied inside the trigger).
//   - The remaining firing triggers need no row: the scanner
//     authority, winners-capture, and advisory-catalog capture
//     functions are SECURITY DEFINER (they run as their owner,
//     verified in pg_proc); the container-image scope-state
//     reset returns before any access on an INSERT with
//     active_generation_id NULL, which is the only shape this
//     transaction inserts, and its UPDATE form is OF
//     active_generation_id, which the touch never sets; the
//     legacy container-image statement guard reads only its
//     transition table for this fact kind; every other trigger
//     on the four tables is WHEN-gated to fact kinds, stages, or
//     status transitions this transaction never produces. The
//     foreign-key RI checks (scope_generations, fact_records,
//     and fact_work_items into ingestion_scopes and
//     scope_generations) demand no grant, settled live by the
//     upsert serving with exactly these rows. No sequence is
//     touched: none of the five tables carries a nextval default
//     (verified in information_schema at census time).
//
// No audit anything: the core write path appends no audit record
// (contracts/suppression-admission.md; the handler sets an OTEL
// outcome attribute only), so there is no audit pool, role, or row
// in this lane. The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants) in the live fixture
// exactly as the reader lane grants them — future-proofing only;
// the dest probe needs only USAGE.
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeInsert,
		Columns: []string{"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"collector_kind", "domain_family", "fact_id", "fact_kind", "fencing_token", "generation_id", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "scope_id", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_records", Privilege: coreserve.AdminMutationPrivilegeUpdate,
		Columns: []string{"collector_kind", "fact_kind", "fencing_token", "ingested_at", "is_tombstone", "observed_at", "payload", "schema_version", "source_confidence", "source_fact_key", "source_record_id", "source_system", "source_uri", "stable_fact_key"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_work_items", Privilege: coreserve.AdminMutationPrivilegeInsert,
		Columns: []string{"attempt_count", "claim_until", "created_at", "domain", "failure_class", "failure_details", "failure_message", "generation_id", "last_attempt_at", "lease_owner", "next_attempt_at", "payload", "scope_id", "stage", "status", "updated_at", "visible_at", "work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "fact_work_items", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"work_item_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeInsert,
		Columns: []string{"active_generation_id", "collector_kind", "ingested_at", "observed_at", "parent_scope_id", "partition_key", "payload", "scope_id", "scope_kind", "source_key", "source_system", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"active_generation_id", "scope_id", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeUpdate,
		Columns: []string{"ingested_at", "observed_at", "status"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "projector_scope_claim_fences", Privilege: coreserve.AdminMutationPrivilegeInsert,
		Columns: []string{"fence", "scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "projector_scope_claim_fences", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"scope_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeInsert,
		Columns: []string{"activated_at", "freshness_hint", "generation_id", "ingested_at", "is_delta", "observed_at", "payload", "scope_id", "source_commit_sha", "status", "superseded_at", "trigger_kind"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "scope_generations", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"generation_id", "ingested_at", "scope_id", "status"},
	},
}

// Grants returns the writer role's least-privilege manifest: USAGE
// on public plus the column-level SELECT, INSERT, and UPDATE rows
// the Upsert transaction executes (L-SUPPRESS #443). The boot
// probes the role against exactly these rows — Probe checks
// censusColumns (the table/column/privilege triples flattened from
// this manifest) and nothing else; the schema-probe rows the
// fixture also grants (AdminMutationSchemaProbeGrants) are not
// probed here. The live fixture builds the role from this manifest
// plus those probe rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
