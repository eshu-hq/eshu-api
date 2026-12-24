// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// Staged cohesive-pool boots for unit tests (#889): the per-lane
// open/probe seams are gone, so lane tests stage the shared pools
// directly on the boot. A staged DB is ready unless staged unready
// with explicit missing pieces.

// stagedDB returns a scripted *sql.DB with the given ceiling.
func stagedDB(t *testing.T, maxConns int) *sql.DB {
	t.Helper()
	db := sql.OpenDB(&emptyRowsDB{})
	db.SetMaxOpenConns(maxConns)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// stagedPGRead stages a ready read pool over db.
func stagedPGRead(db *sql.DB) *pgPoolsBoot {
	return &pgPoolsBoot{readDB: db, readReady: true}
}

// stagedPGReadUnready stages a configured read pool whose boot
// probe failed with miss.
func stagedPGReadUnready(t *testing.T, miss []string) *pgPoolsBoot {
	t.Helper()
	return &pgPoolsBoot{readDB: stagedDB(t, 2), readReady: false, readMiss: miss}
}

// stagedPGWrite stages ready auth/admin/audit pools (nil leaves a
// role unconfigured).
func stagedPGWrite(auth, admin, audit *sql.DB) *pgPoolsBoot {
	p := &pgPoolsBoot{authDB: auth, adminDB: admin, auditDB: audit}
	p.authReady = auth != nil
	p.adminReady = admin != nil
	p.auditReady = audit != nil
	return p
}

// stagedPGFull stages every role ready over the given handles (nil
// leaves a role unconfigured).
func stagedPGFull(read, auth, admin, audit *sql.DB) *pgPoolsBoot {
	p := stagedPGWrite(auth, admin, audit)
	p.readDB = read
	p.readReady = read != nil
	return p
}

// stagedBootPG installs p on b and returns b.
func stagedBootPG(b *boot, p *pgPoolsBoot) *boot {
	b.pgPools = p
	if p != nil && p.authDB != nil {
		b.authPools = &authPools{pg: p}
	}
	return b
}

var _ = pgpools.Read
