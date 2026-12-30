// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"
)

// migrationPathPrefix is the ledger path prefix core records for each
// migration (the file's location in the core repository).
const migrationPathPrefix = "go/internal/storage/postgres/migrations/"

// migration is one ordered core bootstrap SQL payload.
type migration struct {
	// Path is the core repository path recorded in eshu_schema_migrations.
	Path string
	// SQL is the raw file text, executed as one message.
	SQL string
	// Checksum is the sha256 hex digest of the raw file bytes.
	Checksum string
}

// deferredBaselineName mirrors core migrations.DeferredBaselineName: the
// embedded deferred-variant file is part of the 001 baseline body, not a
// standalone migration definition.
const deferredBaselineName = "001_baseline.deferred.sql"

// loadMigrations mirrors core's migrations.BootstrapDefinitions: it reads the
// top-level *.sql files, skips names without an NNN_ style underscore and
// deferredBaselineName, rejects empty SQL and duplicate definition names, and
// orders by full path with plain string comparison (so 554_ sorts before 554a_).
func loadMigrations(fsys fs.FS) ([]migration, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("read migrations directory: %w", err)
	}
	seen := make(map[string]string, len(entries))
	migrations := make([]migration, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".sql") || name == deferredBaselineName {
			continue
		}
		parts := strings.SplitN(name, "_", 2)
		if len(parts) < 2 {
			continue
		}
		defName := strings.TrimSuffix(parts[1], ".sql")
		if previous, ok := seen[defName]; ok {
			return nil, fmt.Errorf("duplicate migration name %q in %s and %s", defName, previous, name)
		}
		seen[defName] = name
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("read migration %s: %w", name, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return nil, fmt.Errorf("migration %s has empty SQL", name)
		}
		sum := sha256.Sum256(data)
		migrations = append(migrations, migration{
			Path:     path.Join(migrationPathPrefix, name),
			SQL:      string(data),
			Checksum: hex.EncodeToString(sum[:]),
		})
	}
	if len(migrations) == 0 {
		return nil, fmt.Errorf("no migrations found")
	}
	sort.SliceStable(migrations, func(i, j int) bool { return migrations[i].Path < migrations[j].Path })
	return migrations, nil
}

// planMigrations returns the migrations not yet recorded in the ledger
// (recorded maps path to checksum for variant "full"). A recorded migration
// whose checksum differs fails closed, as core does.
func planMigrations(recorded map[string]string, all []migration) ([]migration, error) {
	pending := make([]migration, 0, len(all))
	for _, m := range all {
		checksum, ok := recorded[m.Path]
		if !ok {
			pending = append(pending, m)
			continue
		}
		if checksum != m.Checksum {
			return nil, fmt.Errorf("schema migration %q checksum changed: recorded %s, current %s",
				m.Path, checksum, m.Checksum)
		}
	}
	return pending, nil
}
