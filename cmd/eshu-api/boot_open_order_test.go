// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// bootOpenOrderRoleDSNs are the cohesive per-role DSNs with distinct
// login users: pgpools.LoadConfig refuses roles that share a login
// identity (#889).
var bootOpenOrderRoleDSNs = map[pgpools.Role]string{
	pgpools.Read:       pgReadDSN,
	pgpools.AuthWrite:  pgAuthDSN,
	pgpools.AdminWrite: pgAdminDSN,
	pgpools.AuditWrite: pgAuditDSN,
}

func setCohesiveDSNs(t *testing.T, ceilings map[pgpools.Role]string) {
	t.Helper()
	for _, role := range pgpools.AllRoles() {
		if ceiling, ok := ceilings[role]; ok {
			t.Setenv(role.DSNEnv(), bootOpenOrderRoleDSNs[role])
			t.Setenv(role.MaxConnsEnv(), ceiling)
		} else {
			t.Setenv(role.DSNEnv(), "")
			t.Setenv(role.MaxConnsEnv(), "")
		}
	}
}

// TestBootOpenOrderPinsPrimaryLineChecks pins the cohesive budget
// contract (#889): the per-lane primary-line pools are gone, so the
// summed ceilings of the four role pools are validated once in
// pgpools.LoadConfig when the pools open first in build(). Two
// adjacent roles at 63 connections each sum to 126, over the 124
// per-replica share, and the boot refuses before any lane opens.
func TestBootOpenOrderPinsPrimaryLineChecks(t *testing.T) {
	roles := pgpools.AllRoles()
	for i := 1; i < len(roles); i++ {
		earlier, later := roles[i-1], roles[i]
		t.Run(string(earlier)+" before "+string(later), func(t *testing.T) {
			setCohesiveDSNs(t, map[pgpools.Role]string{earlier: "63", later: "63"})
			srv := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil)))
			b, err := srv.build()
			if err == nil {
				closePools(b.closers(), poolCloseTimeout, nil)
				t.Fatalf("build() served %s 63 + %s 63 over the share; want the pg pools budget refusal", earlier, later)
			}
			if !strings.Contains(err.Error(), "pg pools") || strings.Contains(err.Error(), "pw@") {
				t.Fatalf("build() error = %v, want a pg pools refusal without DSN text", err)
			}
		})
	}

	t.Run("boundary sum at the share opens", func(t *testing.T) {
		swapPGSeams(t, compatibleProbe)
		srv := api.NewServer("key")
		b := &boot{api: srv}
		vars := map[string]string{
			pgpools.ReadDSNEnv:            pgReadDSN,
			pgpools.ReadMaxConnsEnv:       "62",
			pgpools.AuditWriteDSNEnv:      pgAuditDSN,
			pgpools.AuditWriteMaxConnsEnv: "62",
		}
		pg, err := openPGPools(b, srv, pgEnv(vars), nil)
		if err != nil || pg == nil {
			t.Fatalf("openPGPools(62+62) = (%v, %v), want pools at the share boundary", pg, err)
		}
		t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })
		if got := pg.PerReplicaConns(); got != 124 {
			t.Fatalf("PerReplicaConns = %d, want 124", got)
		}
	})
}

// TestBootOpenOrderPGPoolsOpenFirst pins the closer sequence: the pg
// pools open first in build() (one pg_pools closer plus the shared
// otel_providers), so they sit at the tail of the reverse-open-order
// closer list and every later lane closer closes before them.
func TestBootOpenOrderPGPoolsOpenFirst(t *testing.T) {
	swapPGSeams(t, compatibleProbe)
	setCohesiveDSNs(t, map[pgpools.Role]string{pgpools.Read: "4"})
	b, err := newServer("key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build() = %v, want a boot over the read pool", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, nil) })

	names := make([]string, 0, len(b.pools))
	pgCount := 0
	for _, c := range b.pools {
		names = append(names, c.name)
		if c.name == pgPoolsCloser {
			pgCount++
		}
	}
	if pgCount != 1 {
		t.Fatalf("pg_pools closers = %d in %v, want exactly 1", pgCount, names)
	}
	if len(names) < 2 || names[len(names)-1] != pgPoolsCloser || names[len(names)-2] != otelProvidersCloser {
		t.Fatalf("closers = %v, want tail [%s %s] (pg pools opened first)", names, otelProvidersCloser, pgPoolsCloser)
	}
}
