// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package compareread

import (
	"slices"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"
)

// grants is the least-privilege grant census of the compare reader role
// (epic eshu-hq/eshu-api#69, issue #399, Option A), taken from the two
// autocommit SELECT statements the pinned coreserve mux runs inside
// (*Handler).loadServiceEvidence -> service.LoadServiceQueryEvidence
// (pin paths are under internal/ at the pinned parent; see
// grants_pin_test.go):
//
//   - ListStatement (content/artifacts/statements.go, via
//     ContentReader.ListRepoFiles): reads repo_id, relative_path,
//     commit_sha, content_hash, line_count, language, artifact_type
//     from public.content_files.
//   - GetFileStatement (content/artifacts/statements.go, via
//     ContentReader.GetFileContent): reads repo_id, relative_path,
//     commit_sha, content, content_hash, line_count, language,
//     artifact_type from public.content_files.
//
// Total: USAGE on public plus 8 column SELECT grants on
// public.content_files (explicitly omitting content_lower and every
// other table) and 0 SQL functions (built-in coalesce only). Probe
// semantics are at-least only on sufficiency, not on destructive
// or uncensused privilege (#709).
var grants = []coreserve.AdminMutationGrant{
	{Kind: coreserve.AdminMutationObjectSchema, Schema: "public", Privilege: coreserve.AdminMutationPrivilegeUsage},
	{
		Kind: coreserve.AdminMutationObjectTable, Schema: "public", Table: "content_files", Privilege: coreserve.AdminMutationPrivilegeSelect,
		Columns: []string{
			"artifact_type",
			"commit_sha",
			"content",
			"content_hash",
			"language",
			"line_count",
			"relative_path",
			"repo_id",
		},
	},
}

// Grants returns the reader role's least-privilege manifest: USAGE on
// public plus the 8 column-level SELECT grants on public.content_files
// that ListStatement and GetFileStatement read (omitting
// content_lower). The boot probes the role against exactly these rows.
// It returns a deep copy.
func Grants() []coreserve.AdminMutationGrant {
	out := make([]coreserve.AdminMutationGrant, len(grants))
	for i, g := range grants {
		g.Columns = slices.Clone(g.Columns)
		out[i] = g
	}
	return out
}
