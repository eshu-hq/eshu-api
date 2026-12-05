// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package searchread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

const censusSchema = "public"

var censusGrants = []coreserve.AdminMutationGrant{
	{
		Kind:      coreserve.AdminMutationObjectSchema,
		Schema:    censusSchema,
		Privilege: coreserve.AdminMutationPrivilegeUsage,
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_index_documents",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"document", "document_id", "document_length", "generation_id", "repo_id", "scope_id", "source_kind"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_index_terms",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"document_id", "generation_id", "scope_id", "term", "term_frequency", "term_key"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_index_stats",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"average_document_length", "document_count", "generation_id", "scope_id"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "ingestion_scopes",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"active_generation_id", "observed_at", "payload", "scope_id", "scope_kind"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_document_projection_state",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"document_count", "generation_id", "projection_revision", "scope_id", "state"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_vector_scope_state",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"build_fence", "embedding_model_id", "generation_id", "projection_revision", "provider_profile_id", "scope_id", "source_class", "state", "vector_index_version"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "search_vector_build_materialization",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"embedding_model_id", "materialized_at", "provider_profile_id", "source_class", "vector_index_version"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "fact_records",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"fact_id", "fact_kind", "generation_id", "is_tombstone", "observed_at", "payload", "scope_id", "source_system"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_vector_metadata",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"build_state", "created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "failure_class", "generation_id", "last_success_at", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version"},
	},
	{
		Kind:      coreserve.AdminMutationObjectTable,
		Schema:    censusSchema,
		Table:     "eshu_search_vector_values",
		Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns:   []string{"created_at", "document_id", "embedding_content_hash", "embedding_dimensions", "embedding_model_id", "generation_id", "provider_profile_id", "scope_id", "source_class", "updated_at", "vector_index_version", "vector_values"},
	},
}

// Grants returns the semantic search reader role's least-privilege manifest:
// USAGE on public plus column-level SELECT across the 10 tables read by core's
// SemanticSearchHandler (lexical index, partition terms, stats, scopes,
// projection/vector state, materialization watermark, fact records, and vector
// metadata/values). It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(censusGrants))
	for i, g := range censusGrants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
