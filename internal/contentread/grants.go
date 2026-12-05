// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package contentread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the grant census of the content reader role (epic
// eshu-hq/eshu-api#69 content section, #400-#406; record
// docs/decisions/content-census.md "Grant manifest"), taken from the
// store SQL the pinned coreserve.NewCoreServeMux runs for the seven
// content POSTs at the pinned parent (see grants_pin_test.go). The
// library builds the content reader and ContentHandler from
// CoreServeDeps.DB (internal/query/serve_router.go), and
// ContentHandler.Mount registers the seven paths
// (internal/query/contentread/content_handler.go). coreserve v0.8.2
// exports no content-read manifest, so the rows are dest-authored —
// in core's grant vocabulary: Statement renders each row, so no GRANT
// text is copied.
//
// The exact SELECT set (paths under internal/query/ at the pinned
// parent unless noted):
//
//   - files/read and files/lines (#404, #403): GetFileStatement
//     (internal/content/artifacts/statements.go) over content_files
//     (repo_id, relative_path, commit_sha, content, content_hash,
//     line_count, language, artifact_type); the line slice is Go.
//   - entities/read (#401): GetEntityContent
//     (content_reader_entity.go) over the ten content_entities
//     columns.
//   - files/search (#405): the scoped page and snippets
//     (content_reader_search_page.go, content_reader_search_snippets.go)
//     add content_lower to the file columns; the unscoped walk
//     (search/unscoped/) runs eshu_require_content_substring_indexes_ready()
//     and eshu_require_content_lower_trgm_index_ready() in a read-only
//     repeatable-read transaction over the same columns.
//   - entities/search (#402): content_reader_entity_search_page.go and
//     the unscoped walk, which calls only the substring readiness
//     function, over the ten content_entities columns.
//   - dockerfile-installs/search and php-config/search (#400, #406):
//     content_reader_dockerfile_install.go and
//     content_reader_php_config.go, subsets of the ten.
//   - Repository selectors (every op but entities/read):
//     MatchRepositories (content_reader_repository_catalog.go) over
//     ingestion_scopes (scope_id, scope_kind, payload).
//   - Readiness functions: all three are invoker-rights (no SECURITY
//     DEFINER). eshu_require_content_substring_indexes_ready (migration
//     057) reads content_substring_index_state (singleton, state) and
//     calls eshu_content_substring_indexes_valid (migration 135);
//     eshu_require_content_lower_trgm_index_ready (migration 176) and
//     the _valid helper read pg_catalog only.
//
// Function EXECUTE defaults to PUBLIC, so the function rows state
// intent; the probe judges EXECUTE on each, so a REVOKE ... FROM
// PUBLIC probes incompatible at boot (the local 503 on a flipped ON
// route) instead of
// failing at request time with the library's fixed 500.
//
// The role also holds the schema probe's own rows
// (coreserve.AdminMutationSchemaProbeGrants) only if an operator grants
// them; nothing on this lane reads eshu_schema_migrations, and the
// dest probe needs only USAGE (its presence reads ride pg_catalog).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_entities", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"end_line", "entity_id", "entity_name", "entity_type", "language", "metadata", "relative_path", "repo_id", "source_cache", "start_line"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"artifact_type", "commit_sha", "content", "content_hash", "content_lower", "language", "line_count", "relative_path", "repo_id"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_substring_index_state", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"singleton", "state"},
	},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "ingestion_scopes", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{"payload", "scope_id", "scope_kind"},
	},
	{Kind: coreserve.AdminMutationObjectFunction, Schema: "public", Table: "eshu_content_substring_indexes_valid", Privilege: coreserve.AdminMutationPrivilegeExecute},
	{Kind: coreserve.AdminMutationObjectFunction, Schema: "public", Table: "eshu_require_content_lower_trgm_index_ready", Privilege: coreserve.AdminMutationPrivilegeExecute},
	{Kind: coreserve.AdminMutationObjectFunction, Schema: "public", Table: "eshu_require_content_substring_indexes_ready", Privilege: coreserve.AdminMutationPrivilegeExecute},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public, one column-level SELECT row per table the content store SQL
// reads, and EXECUTE on the three readiness functions. The boot probes
// the role against exactly these rows (Probe), and the live fixture
// builds the role from exactly these rows. It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
