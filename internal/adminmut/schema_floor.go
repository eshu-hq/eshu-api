// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut

import (
	_ "embed"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
)

//go:embed schema_floor_manifest.txt
var schemaFloorManifestRaw string

// expectedMigration is one minimum-floor migration path and its shipped
// SHA-256 checksum as recorded in eshu_schema_migrations.
type expectedMigration struct {
	Path     string
	Checksum string
}

// expectedMigrations parses the embedded zero-DDL schema-floor manifest once.
// Callers must not modify the returned slice.
var expectedMigrations = sync.OnceValue(func() []expectedMigration {
	entries, err := parseSchemaFloorManifest(schemaFloorManifestRaw)
	if err != nil {
		panic("adminmut: invalid embedded schema_floor_manifest.txt: " + err.Error())
	}
	return entries
})

// parseSchemaFloorManifest parses and validates a newline-delimited manifest
// of `<path>\t<sha256-hex>` lines (ignoring blank lines and `#` comments).
// Entries must be strictly sorted by path and carry 64-char lowercase hex
// SHA-256 digests.
func parseSchemaFloorManifest(raw string) ([]expectedMigration, error) {
	lines := strings.Split(raw, "\n")
	out := make([]expectedMigration, 0, len(lines))
	prevPath := ""
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		path, sum, ok := strings.Cut(trimmed, "\t")
		if !ok || path == "" || strings.ContainsAny(path, " \t") {
			return nil, fmt.Errorf("line %d: malformed manifest entry", i+1)
		}
		if len(sum) != 64 || sum != strings.ToLower(sum) {
			return nil, fmt.Errorf("line %d (%s): checksum must be 64 lowercase hex chars", i+1, path)
		}
		if _, err := hex.DecodeString(sum); err != nil {
			return nil, fmt.Errorf("line %d (%s): invalid hex checksum: %w", i+1, path, err)
		}
		if prevPath != "" && path <= prevPath {
			return nil, fmt.Errorf("line %d (%s): manifest paths must be strictly sorted (previous %q)", i+1, path, prevPath)
		}
		prevPath = path
		out = append(out, expectedMigration{Path: path, Checksum: sum})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("manifest contains no migration entries")
	}
	return out, nil
}
