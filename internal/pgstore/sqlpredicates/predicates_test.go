// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sqlpredicates

import "testing"

func TestSQLPredicateConstantsExact(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "CloudResourceOwnerSearchPartialWhere",
			got:  CloudResourceOwnerSearchPartialWhere,
			want: "winning_row->>'resource_type' IS NOT NULL",
		},
		{
			name: "CloudResourceOwnerAttrsPartialWhere",
			got:  CloudResourceOwnerAttrsPartialWhere,
			want: "winning_row->>'resource_type' IS NOT NULL AND winning_row ? 'attributes'",
		},
		{
			name: "PackageManifestConsumptionKeyBackfillMarker",
			got:  PackageManifestConsumptionKeyBackfillMarker,
			want: "package_manifest_consumption_keys_v2",
		},
		{
			name: "NotCentralVersionDeclarationSQL",
			got:  NotCentralVersionDeclarationSQL,
			want: `COALESCE(LOWER(COALESCE(
        NULLIF(BTRIM(payload->>'central_version_declaration', E' \t\n\r\f\v'), ''),
        BTRIM(payload->'entity_metadata'->>'central_version_declaration', E' \t\n\r\f\v'))), '') <> 'true'`,
		},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s mismatch:\ngot:  %q\nwant: %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestCloudTFStatePredicateBuildersExact(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "CloudTFStateRawAttrSQL",
			got:  CloudTFStateRawAttrSQL("f"),
			want: "COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), ''))",
		},
		{
			name: "CloudTFStateNormalizedGCPSQL",
			got:  CloudTFStateNormalizedGCPSQL("f"),
			want: `regexp_replace(
    regexp_replace(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')), '^https://www\.googleapis\.com/([a-z0-9-]+)/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'),
    '^https://((?!www\.)[a-z0-9-]+)\.googleapis\.com/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'
  )`,
		},
		{
			name: "CloudTFStateIdentitySQL",
			got:  CloudTFStateIdentitySQL("f"),
			want: `CASE WHEN lower(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), ''))) LIKE '/subscriptions/%' THEN lower(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), ''))) ELSE regexp_replace(
    regexp_replace(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')), '^https://www\.googleapis\.com/([a-z0-9-]+)/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'),
    '^https://((?!www\.)[a-z0-9-]+)\.googleapis\.com/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'
  ) END`,
		},
		{
			name: "CloudTFStateScanKeySQL",
			got:  CloudTFStateScanKeySQL("f"),
			want: `CASE WHEN COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')) IS NULL THEN NULL
  WHEN lower(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), ''))) LIKE '/subscriptions/%' THEN lower(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')))
  WHEN COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')) LIKE 'https://www.googleapis.com/%' THEN regexp_replace(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')), '^https://www\.googleapis\.com/([a-z0-9-]+)/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2')
  WHEN COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')) LIKE 'https://%.googleapis.com/%' THEN regexp_replace(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')), '^https://([a-z0-9-]+)\.googleapis\.com/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2')
  ELSE COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')) END`,
		},
		{
			name: "CloudTFStateMultiCloudPredicateSQL",
			got:  CloudTFStateMultiCloudPredicateSQL("f"),
			want: `(lower(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), ''))) LIKE '/subscriptions/%' OR regexp_replace(
    regexp_replace(COALESCE(NULLIF(btrim(f.payload->'attributes'->>'arn'), ''), NULLIF(btrim(f.payload->'attributes'->>'self_link'), ''), NULLIF(btrim(f.payload->'attributes'->>'id'), '')), '^https://www\.googleapis\.com/([a-z0-9-]+)/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'),
    '^https://((?!www\.)[a-z0-9-]+)\.googleapis\.com/(?:v[0-9a-zA-Z_-]+|alpha|beta)/(.+)$', '//\1.googleapis.com/\2'
  ) LIKE '//%')`,
		},
		{
			name: "CloudTFStateConfigRepoSQL(unaliased)",
			got:  CloudTFStateConfigRepoSQL(""),
			want: "COALESCE(NULLIF(BTRIM(payload->>'config_repo_id'), ''), NULLIF(BTRIM(payload->>'repo_id'), ''), '')",
		},
		{
			name: "CloudTFStateConfigRepoSQL(aliased)",
			got:  CloudTFStateConfigRepoSQL("f."),
			want: "COALESCE(NULLIF(BTRIM(f.payload->>'config_repo_id'), ''), NULLIF(BTRIM(f.payload->>'repo_id'), ''), '')",
		},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s mismatch:\ngot:  %q\nwant: %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestCloudResourceAndContentPredicateBuildersExact(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		got  string
		want string
	}{
		{
			name: "CloudResourceOwnerSearchTextSQL(unaliased)",
			got:  CloudResourceOwnerSearchTextSQL(""),
			want: "lower(COALESCE(winning_row->>'name', '') || ' ' || uid || ' ' || COALESCE(winning_row->>'arn', '') || ' ' || COALESCE(winning_row->>'resource_type', '') || ' ' || COALESCE(winning_row->>'service_name', '') || ' ' || COALESCE(winning_row->>'service_kind', '') || ' ' || COALESCE(winning_row->>'region', '') || ' ' || COALESCE(winning_row->>'account_id', '') || ' ' || COALESCE(winning_row->>'state', ''))",
		},
		{
			name: "CloudResourceOwnerSearchTextSQL(aliased)",
			got:  CloudResourceOwnerSearchTextSQL("owner."),
			want: "lower(COALESCE(owner.winning_row->>'name', '') || ' ' || owner.uid || ' ' || COALESCE(owner.winning_row->>'arn', '') || ' ' || COALESCE(owner.winning_row->>'resource_type', '') || ' ' || COALESCE(owner.winning_row->>'service_name', '') || ' ' || COALESCE(owner.winning_row->>'service_kind', '') || ' ' || COALESCE(owner.winning_row->>'region', '') || ' ' || COALESCE(owner.winning_row->>'account_id', '') || ' ' || COALESCE(owner.winning_row->>'state', ''))",
		},
		{
			name: "CloudResourceOwnerSearchPartialWhereSQL(unaliased)",
			got:  CloudResourceOwnerSearchPartialWhereSQL(""),
			want: "winning_row->>'resource_type' IS NOT NULL",
		},
		{
			name: "CloudResourceOwnerSearchPartialWhereSQL(aliased)",
			got:  CloudResourceOwnerSearchPartialWhereSQL("owner."),
			want: "owner.winning_row->>'resource_type' IS NOT NULL",
		},
		{
			name: "CloudResourceOwnerAttrsPartialWhereSQL(unaliased)",
			got:  CloudResourceOwnerAttrsPartialWhereSQL(""),
			want: "winning_row->>'resource_type' IS NOT NULL AND winning_row ? 'attributes'",
		},
		{
			name: "CloudResourceOwnerAttrsPartialWhereSQL(aliased)",
			got:  CloudResourceOwnerAttrsPartialWhereSQL("owner."),
			want: "owner.winning_row->>'resource_type' IS NOT NULL AND owner.winning_row ? 'attributes'",
		},
		{
			name: "CloudResourceOwnerAttrsTextSQL(unaliased)",
			got:  CloudResourceOwnerAttrsTextSQL(""),
			want: "lower(winning_row->>'attributes')",
		},
		{
			name: "CloudResourceOwnerAttrsTextSQL(aliased)",
			got:  CloudResourceOwnerAttrsTextSQL("owner."),
			want: "lower(owner.winning_row->>'attributes')",
		},
		{
			name: "CloudResourceOwnerRawIdentitySQL(unaliased)",
			got:  CloudResourceOwnerRawIdentitySQL(""),
			want: "CASE WHEN lower(COALESCE(NULLIF(btrim(winning_row->>'arn'), ''), NULLIF(btrim(winning_row->>'resource_id'), ''))) LIKE '/subscriptions/%' THEN lower(COALESCE(NULLIF(btrim(winning_row->>'arn'), ''), NULLIF(btrim(winning_row->>'resource_id'), ''))) ELSE COALESCE(NULLIF(btrim(winning_row->>'arn'), ''), NULLIF(btrim(winning_row->>'resource_id'), '')) END",
		},
		{
			name: "CloudResourceOwnerRawIdentitySQL(aliased)",
			got:  CloudResourceOwnerRawIdentitySQL("owner."),
			want: "CASE WHEN lower(COALESCE(NULLIF(btrim(owner.winning_row->>'arn'), ''), NULLIF(btrim(owner.winning_row->>'resource_id'), ''))) LIKE '/subscriptions/%' THEN lower(COALESCE(NULLIF(btrim(owner.winning_row->>'arn'), ''), NULLIF(btrim(owner.winning_row->>'resource_id'), ''))) ELSE COALESCE(NULLIF(btrim(owner.winning_row->>'arn'), ''), NULLIF(btrim(owner.winning_row->>'resource_id'), '')) END",
		},
		{
			name: "CloudResourceIdentityRawIdentitySQL(unaliased)",
			got:  CloudResourceIdentityRawIdentitySQL(""),
			want: "CASE WHEN lower(NULLIF(btrim(payload->>'raw_identity'), '')) LIKE '/subscriptions/%' THEN lower(NULLIF(btrim(payload->>'raw_identity'), '')) ELSE NULLIF(btrim(payload->>'raw_identity'), '') END",
		},
		{
			name: "CloudResourceIdentityRawIdentitySQL(aliased)",
			got:  CloudResourceIdentityRawIdentitySQL("f."),
			want: "CASE WHEN lower(NULLIF(btrim(f.payload->>'raw_identity'), '')) LIKE '/subscriptions/%' THEN lower(NULLIF(btrim(f.payload->>'raw_identity'), '')) ELSE NULLIF(btrim(f.payload->>'raw_identity'), '') END",
		},
		{
			name: "ContentFilesSourceOnlyPredicateSQL(unaliased)",
			got:  ContentFilesSourceOnlyPredicateSQL(""),
			want: "relative_path NOT LIKE '%package-lock.json' AND relative_path NOT LIKE '%yarn.lock' AND relative_path NOT LIKE '%pnpm-lock.yaml' AND relative_path NOT LIKE '%composer.lock' AND relative_path NOT LIKE '%Cargo.lock' AND relative_path NOT LIKE '%poetry.lock' AND relative_path NOT LIKE '%Gemfile.lock' AND octet_length(content_lower) <= 262144",
		},
		{
			name: "ContentFilesSourceOnlyPredicateSQL(aliased)",
			got:  ContentFilesSourceOnlyPredicateSQL("content_files."),
			want: "content_files.relative_path NOT LIKE '%package-lock.json' AND content_files.relative_path NOT LIKE '%yarn.lock' AND content_files.relative_path NOT LIKE '%pnpm-lock.yaml' AND content_files.relative_path NOT LIKE '%composer.lock' AND content_files.relative_path NOT LIKE '%Cargo.lock' AND content_files.relative_path NOT LIKE '%poetry.lock' AND content_files.relative_path NOT LIKE '%Gemfile.lock' AND octet_length(content_files.content_lower) <= 262144",
		},
		{
			name: "ContentEntitiesNonLockfilePredicateSQL(unaliased)",
			got:  ContentEntitiesNonLockfilePredicateSQL(""),
			want: "COALESCE(metadata->>'lockfile', 'false') <> 'true'",
		},
		{
			name: "ContentEntitiesNonLockfilePredicateSQL(aliased)",
			got:  ContentEntitiesNonLockfilePredicateSQL("content_entities."),
			want: "COALESCE(content_entities.metadata->>'lockfile', 'false') <> 'true'",
		},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s mismatch:\ngot:  %q\nwant: %q", tc.name, tc.got, tc.want)
		}
	}
}
