// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impactread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the grant census of the impact reader role (epic
// eshu-hq/eshu-api#69 leaf L5 head; arbiter ruling Q2.4), taken
// from the store SQL the pinned coreserve mux runs for the impact
// handlers' Postgres legs at the pinned parent (see
// grants_pin_test.go): the ContentReader methods the change-surface
// quartet (#417/#423/#420) and the exposure anchor (#426) reach.
// The fact-table legs the dual-pin pair (#419/#425) reaches through
// the Postgres K8s pod-template and ECS task stores are L7 legs:
// censused below, recorded as REQUIRED-at-L7 in doc.go, and
// deliberately not granted here. coreserve v0.7.0 exports no
// impact-read manifest, so the rows are dest-authored — but in
// core's own grant vocabulary: rendering goes through
// coreserve.AdminMutationGrant.Statement, so no GRANT text is
// copied. The boot probe is dest-owned (probe.go): the pinned
// coreserve probe refuses these columns as unshaped input.
//
// The exact SELECT set, per store (pin paths are under
// internal/query/ at the pinned parent):
//
//   - ContentReader entity reads — InvestigateCodeTopic's entity
//     probe (content_reader_code_topic.go, codetopicparallel/
//     reader.go ProbeSQL: e.repo_id, e.relative_path, e.entity_id,
//     e.entity_name, e.entity_type, e.language, e.start_line,
//     e.end_line projected; e.entity_name and e.source_cache in the
//     name/source pool predicates), ListRepoEntitiesByPaths
//     (content_reader_entities_by_paths.go), GetEntityContent
//     (content_reader_entity.go), SearchEntitiesByName
//     (content_reader.go), SearchEntitiesByExactNameAnyRepo
//     (content_reader_names.go searchEntitiesByExactName),
//     ListRepoEntities (content_reader.go),
//     ListRepoEntitiesByType (content_reader_by_type.go),
//     ListRepoEntitiesByIDs (content_reader_entities_by_ids.go),
//     and ListRepoK8sSelectCandidates
//     (content_reader_k8s_select_candidates.go: entity_id,
//     entity_name, and metadata subfields projected; repo_id,
//     entity_type predicates; relative_path, start_line ordering).
//     Every wide read projects the same ten content_entities
//     columns (entity_id, repo_id, relative_path, entity_type,
//     entity_name, start_line, end_line, language, source_cache,
//     metadata); the topic filters (content_reader_search_page.go
//     codeTopicFilters) add only repo_id and language predicates,
//     and the entity-type filter (elixir_semantic_types.go
//     contentEntityTypeFilter) reads entity_type and, for Elixir
//     semantic types, metadata — all inside the ten. The narrow
//     K8s candidate read is a subset. Union: content_entities
//     (end_line, entity_id, entity_name, entity_type, language,
//     metadata, relative_path, repo_id, source_cache, start_line).
//     The codetopicparallel ProbeSQL leg named above is unreachable
//     via the library mux at this pin (its sqlReadStore offers no
//     BeginReadOnlySnapshotSet, so the single-statement path always
//     runs); its columns are identical to the single-statement
//     probe's, so pinning its source is a harmless over-pin.
//   - InvestigateCodeTopic's file probe (content_reader.go
//     scopedCodeTopicFileBranch and codetopicparallel/reader.go
//     FileBranch/ScopedFileBranch, byte-identical pool accounting:
//     f.repo_id, f.relative_path, f.language, f.line_count
//     projected; f.relative_path and f.content in the path/content
//     pool predicates; the shared topic filters add repo_id and
//     language): content_files (content, language, line_count,
//     relative_path, repo_id). A corpus-wide topic read (no
//     explicit repo) evaluates
//     eshu_require_content_substring_indexes_ready() in the same
//     statement (codeTopicFilters); the function is
//     security-invoker (migration 057 declares no SECURITY
//     DEFINER), so the calling role reads its state table:
//     content_substring_index_state (singleton, state). Function
//     EXECUTE defaults to PUBLIC and needs no row here; the probe
//     still judges EXECUTE on both readiness functions
//     (censusFunctions in probe.go), so a REVOKE from PUBLIC probes
//     incompatible at boot instead of failing at request time.
//
// Censused but NOT granted here (L7 legs, #425; recorded as
// REQUIRED-at-L7 in doc.go with these exact columns):
//
//   - ECS task reads, ListRunningTasks (impact/deployment/
//     ecs_task_store.go: the service CTE, the running-task
//     lateral, and the image-reference read): fact_records
//     (fact_id, fact_kind, generation_id, is_tombstone, payload,
//     scope_id), ingestion_scopes (active_generation_id,
//     scope_id), scope_generations (generation_id, scope_id,
//     status).
//   - Live pod-template identity reads, HasLiveIdentityMatch and
//     ListLiveIdentityMatches in both anchor kinds
//     (impact/deployment/live_evidence_store.go and
//     live_evidence_store_declared.go): the same fact/scope/
//     generation join, projecting only payload subfields — a
//     subset of the ECS rows above, so no further table joins.
//
// Those three fact-table rows were granted here ahead of L7 in the
// first census; that widening is removed. Every row below belongs
// to a leg this leaf serves; the fact-table grants land at L7, when
// #425 flips, in exactly the columns censused above. The
// TraceContext/Entity-pin surface (#419/#425) beyond them stays
// deliberately absent: see the REQUIRED note in doc.go.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants: USAGE plus SELECT on
// eshu_schema_migrations), granted by the live fixture exactly as
// the sibling reader lanes grant them. That last row is
// future-proofing only — nothing on this lane reads
// eshu_schema_migrations; it is held so a later pin whose probe
// shapes these columns can adopt core's probe without
// re-provisioning. The dest probe itself needs only USAGE (its
// presence reads ride pg_catalog).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"content", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus one column-level SELECT row per table the impact store
// SQL reads. The boot probes the role against exactly these rows —
// Probe checks censusColumns (the table/column pairs flattened from
// this manifest) and nothing else; the schema-probe rows the fixture
// also grants (AdminMutationSchemaProbeGrants) are not probed here.
// The live fixture builds the role from this manifest plus those
// probe rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
