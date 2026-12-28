// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terraformschema

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	if len(entries) == 0 {
		t.Fatal("DefaultSchemaDir() contains no packaged schemas")
	}
}

func TestEmbeddedSchemasFSContainsPackagedSchemas(t *testing.T) {
	entries, err := fs.ReadDir(EmbeddedSchemasFS(), ".")
	if err != nil {
		t.Fatalf("fs.ReadDir(EmbeddedSchemasFS()) error = %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("EmbeddedSchemasFS() contains no packaged schemas")
	}
}
