// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import "github.com/eshu-hq/eshu-api/internal/adminmut"

// CodeFlowReadGrants returns the Postgres privilege manifest for code-flow reads.
func CodeFlowReadGrants() []adminmut.Grant {
	return []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"active_generation_id", "scope_id"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "scope_generations", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"generation_id", "ingested_at", "scope_id", "status"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "fact_records", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"domain_family", "fact_id", "fact_kind", "generation_id", "is_tombstone",
				"observed_at", "payload", "scope_id", "stable_fact_key",
			},
		},
	}
}

// CodeContentReadGrants returns the Postgres privilege manifest for code-content reads.
func CodeContentReadGrants() []adminmut.Grant {
	return []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_entities", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"end_line", "entity_id", "entity_name", "entity_type", "indexed_at",
				"language", "metadata", "relative_path", "repo_id", "source_cache", "start_line",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_files", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"artifact_type", "commit_sha", "content", "content_hash", "content_lower",
				"indexed_at", "language", "line_count", "relative_path", "repo_id",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_file_secret_lines", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"finding_kind", "language", "line_number", "line_text",
				"relative_path", "repo_id", "suppressed",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_file_secret_lines_state", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"singleton", "state"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "code_function_fingerprint", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"entity_id", "fp_exact", "fp_renamed", "repo_id", "token_count"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "fact_records", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"domain_family", "fact_kind", "generation_id", "is_tombstone", "payload", "schema_version", "scope_id",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"active_generation_id", "payload", "scope_id", "scope_kind", "source_key"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "scope_generations", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"generation_id", "is_delta", "status"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "code_reachability_rows", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"confidence", "depth", "entity_id", "evidence", "generation_id",
				"min_resolution_method", "observed_at", "repository_id", "root_entity_id",
				"root_kinds", "scope_id", "state", "updated_at",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "code_root_verdicts", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"entity_id", "generation_id", "repository_id", "root_kind", "scope_id", "verdict"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "code_reachability_repository_watermarks", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"generation_id", "repository_id", "scope_id", "truncated", "verdict_schema_epoch"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "shared_projection_intents", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{
				"acceptance_unit_id", "completed_at", "generation_id", "is_refresh_intent", "payload",
				"projection_domain", "repository_id", "scope_id", "source_run_id",
			},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "shared_projection_acceptance", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"acceptance_unit_id", "generation_id", "scope_id", "source_run_id"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "fact_work_items", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"domain", "generation_id", "scope_id", "stage", "status"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"singleton", "state"},
		},
		{
			Kind: adminmut.ObjectFunction, Schema: "public", Table: "eshu_require_content_substring_indexes_ready", Privilege: adminmut.PrivilegeExecute,
		},
		{
			Kind: adminmut.ObjectFunction, Schema: "public", Table: "eshu_content_substring_indexes_valid", Privilege: adminmut.PrivilegeExecute,
		},
	}
}

// SecurityFindingsCoverageReadGrants returns the Postgres privilege manifest for security findings coverage reads.
func SecurityFindingsCoverageReadGrants() []adminmut.Grant {
	return []adminmut.Grant{
		{Kind: adminmut.ObjectSchema, Schema: "public", Privilege: adminmut.PrivilegeUsage},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"active_generation_id", "scope_id", "source_system", "status"},
		},
		{
			Kind: adminmut.ObjectTable, Schema: "public", Table: "fact_records", Privilege: adminmut.PrivilegeSelect,
			Columns: []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id"},
		},
	}
}
