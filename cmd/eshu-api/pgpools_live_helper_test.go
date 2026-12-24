// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

// Cohesive-pool helpers for the live PostgreSQL proofs (#889 Phase
// 3): parse the frozen per-lane censuses and open primary-pinned
// role pools through internal/pgpools, replacing every retired
// internal/*read LoadConfig/Open pair.

import (
	"database/sql"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// laneGrants returns the frozen grant census of one retired lane.
func laneGrants(t *testing.T, name string) []coreserve.AdminMutationGrant {
	t.Helper()
	data, ok := laneGrantsData[name]
	if !ok {
		t.Fatalf("no frozen lane grants for %q", name)
	}
	var out []coreserve.AdminMutationGrant
	for line := range strings.Lines(data) {
		line = strings.TrimRight(line, "\n")
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		f := strings.Split(line, "|")
		if len(f) != 7 {
			t.Fatalf("lane %s grant line %q has %d fields, want 7", name, line, len(f))
		}
		g := coreserve.AdminMutationGrant{
			Kind:      coreserve.AdminMutationObjectKind(f[0]),
			Schema:    f[1],
			Table:     f[2],
			Privilege: coreserve.AdminMutationPrivilege(f[3]),
			Trigger:   f[4],
			RetiredBy: f[5],
		}
		if f[6] != "" {
			g.Columns = strings.Split(f[6], ",")
		}
		out = append(out, g)
	}
	return out
}

// openCohesivePool opens a primary-pinned pool for one cohesive
// role over getenv, mirroring the retired per-lane LoadConfig+Open
// pairs: lazy, superuser/standby/read-only refused at connect.
func openCohesivePool(t *testing.T, role pgpools.Role, getenv func(string) string) *sql.DB {
	t.Helper()
	cfg, err := pgpools.LoadConfig(getenv)
	if err != nil {
		t.Fatalf("pgpools.LoadConfig(%s): %v", role, err)
	}
	pools, err := pgpools.Open(cfg, pgpools.OpenOptions{})
	if err != nil {
		t.Fatalf("pgpools.Open(%s): %v", role, err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	db, ok := pools.DB(role)
	if !ok {
		t.Fatalf("pgpools pool %s not configured", role)
	}
	return db
}

// openCohesiveReadPool is openCohesivePool for the cohesive read role
// over a single DSN.
func openCohesiveReadPool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	return openCohesivePool(t, pgpools.Read, func(k string) string {
		if k == pgpools.ReadDSNEnv {
			return dsn
		}
		return ""
	})
}

// openCohesiveAdminPool is openCohesivePool for the cohesive admin
// writer role over a single DSN.
func openCohesiveAdminPool(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	return openCohesivePool(t, pgpools.AdminWrite, func(k string) string {
		if k == pgpools.AdminWriteDSNEnv {
			return dsn
		}
		return ""
	})
}

// stagePGPools opens the cohesive pools on a test-built boot the
// way boot.go does first in production (#889), so lane runtimes
// built over a bare &boot{} resolve their pools from getenv.
func stagePGPools(t *testing.T, b *boot, srv *api.Server, getenv func(string) string, log *slog.Logger) {
	t.Helper()
	pg, err := openPGPools(b, srv, getenv, log)
	if err != nil {
		t.Fatalf("openPGPools: %v", err)
	}
	b.pgPools = pg
}
