// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terraformschema

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// expectedSDKSchemaEntries pins the exact sorted entry list bundled by
// github.com/eshu-hq/eshu-sdk/terraformschema v0.1.0 (33 provider bundles
// plus index.json), covering all 21 previously vendored providers plus newer
// major versions.
var expectedSDKSchemaEntries = []string{
	"aliyun.alicloud.v1.json.gz",
	"cloudflare.cloudflare.v4.json.gz",
	"cloudflare.cloudflare.v5.json.gz",
	"confluentinc.confluent.v2.json.gz",
	"cyrilgdn.rabbitmq.v1.json.gz",
	"datadog.datadog.v4.json.gz",
	"fastly.fastly.v10.json.gz",
	"grafana.grafana.v3.json.gz",
	"hashicorp.archive.v2.json.gz",
	"hashicorp.aws.v5.json.gz",
	"hashicorp.aws.v6.json.gz",
	"hashicorp.azurerm.v4.json.gz",
	"hashicorp.external.v2.json.gz",
	"hashicorp.google-beta.v8.json.gz",
	"hashicorp.google.v6.json.gz",
	"hashicorp.helm.v2.json.gz",
	"hashicorp.helm.v3.json.gz",
	"hashicorp.http.v3.json.gz",
	"hashicorp.kubernetes.v2.json.gz",
	"hashicorp.kubernetes.v3.json.gz",
	"hashicorp.local.v2.json.gz",
	"hashicorp.null.v3.json.gz",
	"hashicorp.random.v3.json.gz",
	"hashicorp.time.v0.json.gz",
	"hashicorp.tls.v4.json.gz",
	"hashicorp.vault.v5.json.gz",
	"index.json",
	"integrations.github.v6.json.gz",
	"mongodb.mongodbatlas.v2.json.gz",
	"okta.okta.v8.json.gz",
	"oracle.oci.v6.json.gz",
	"pagerduty.pagerduty.v3.json.gz",
	"petoju.mysql.v3.json.gz",
	"snowflakedb.snowflake.v2.json.gz",
}

func entryNames(entries []fs.DirEntry) []string {
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	slices.Sort(names)
	return names
}

func TestDefaultSchemaDirPrefersEnvironmentOverride(t *testing.T) {
	t.Setenv("ESHU_TERRAFORM_SCHEMA_DIR", filepath.Join(t.TempDir(), "schemas"))

	if got, want := DefaultSchemaDir(), os.Getenv("ESHU_TERRAFORM_SCHEMA_DIR"); got != want {
		t.Fatalf("DefaultSchemaDir() = %q, want %q", got, want)
	}
}

func TestDefaultSchemaDirUsesSDKPackagedSchemas(t *testing.T) {
	t.Setenv("ESHU_TERRAFORM_SCHEMA_DIR", "")

	got := filepath.ToSlash(DefaultSchemaDir())
	wantSuffix := "/schemas"
	if !strings.HasSuffix(got, wantSuffix) {
		t.Fatalf("DefaultSchemaDir() = %q, want suffix %q", got, wantSuffix)
	}
}

func TestDefaultSchemaDirContainsPackagedSchemas(t *testing.T) {
	t.Setenv("ESHU_TERRAFORM_SCHEMA_DIR", "")

	entries, err := os.ReadDir(DefaultSchemaDir())
	if err != nil {
		t.Fatalf("ReadDir(DefaultSchemaDir()) error = %v", err)
	}
	got := entryNames(entries)
	if !slices.Equal(got, expectedSDKSchemaEntries) {
		t.Fatalf("DefaultSchemaDir() entries drifted:\ngot:  %v\nwant: %v", got, expectedSDKSchemaEntries)
	}
}

func TestEmbeddedSchemasFSContainsPackagedSchemas(t *testing.T) {
	entries, err := fs.ReadDir(EmbeddedSchemasFS(), ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(EmbeddedSchemasFS()) error = %v", err)
	}
	got := entryNames(entries)
	if !slices.Equal(got, expectedSDKSchemaEntries) {
		t.Fatalf("EmbeddedSchemasFS() entries drifted:\ngot:  %v\nwant: %v", got, expectedSDKSchemaEntries)
	}
}
