// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut

import (
	"strings"
	"testing"
)

func TestExpectedMigrationsEmbeddedManifest(t *testing.T) {
	t.Parallel()

	entries := expectedMigrations()
	if got, want := len(entries), 33; got != want {
		t.Fatalf("len(expectedMigrations()) = %d, want %d", got, want)
	}
	for i, e := range entries {
		if !strings.HasPrefix(e.Path, "go/internal/storage/postgres/migrations/") || !strings.HasSuffix(e.Path, ".sql") || strings.HasSuffix(e.Path, ".deferred.sql") {
			t.Fatalf("entry[%d].Path = %q, want shipped migrations/*.sql path", i, e.Path)
		}
		if len(e.Checksum) != 64 {
			t.Fatalf("entry[%d].Checksum len = %d, want 64", i, len(e.Checksum))
		}
	}
}

func TestParseSchemaFloorManifestValidation(t *testing.T) {
	t.Parallel()

	valid := "# comment\n\ngo/internal/storage/postgres/migrations/001_a.sql\t" + strings.Repeat("a", 64) + "\n" +
		"go/internal/storage/postgres/migrations/002_b.sql\t" + strings.Repeat("b", 64) + "\n"
	got, err := parseSchemaFloorManifest(valid)
	if err != nil {
		t.Fatalf("parseSchemaFloorManifest(valid) error = %v", err)
	}
	if len(got) != 2 || got[0].Path != "go/internal/storage/postgres/migrations/001_a.sql" {
		t.Fatalf("parsed = %+v", got)
	}

	cases := []struct {
		name string
		raw  string
	}{
		{"empty", "# only comments\n\n"},
		{"no tab", "001_a.sql " + strings.Repeat("a", 64)},
		{"short checksum", "001_a.sql\tdeadbeef"},
		{"uppercase checksum", "001_a.sql\t" + strings.Repeat("A", 64)},
		{"invalid hex", "001_a.sql\t" + strings.Repeat("z", 64)},
		{"unsorted", "002_b.sql\t" + strings.Repeat("b", 64) + "\n001_a.sql\t" + strings.Repeat("a", 64)},
		{"duplicate", "001_a.sql\t" + strings.Repeat("a", 64) + "\n001_a.sql\t" + strings.Repeat("a", 64)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := parseSchemaFloorManifest(tc.raw); err == nil {
				t.Fatalf("parseSchemaFloorManifest(%s) succeeded, want error", tc.name)
			}
		})
	}
}
