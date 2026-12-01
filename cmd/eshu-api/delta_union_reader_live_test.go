// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/adminread"
	"github.com/eshu-hq/eshu-api/internal/authread"
	"github.com/eshu-hq/eshu-api/internal/deltaunionread"
	"github.com/eshu-hq/eshu-api/internal/graphread"
)

// TestDeltaUnionReaderLive is the #169 reader lane's live proof through
// the real build(): a scratch database bootstrapped by core at the pinned
// parent and one login role R holding only deltaunionread.ReadGrants.
// The role session proves current_user, search_path=public over a hostile
// DSN value, and pg_is_in_recovery()=false; a superuser DSN is refused at
// the lane (the fixed 500, never a wired 200); and the flag-ON build over
// R wires the lane, serving the empty fleet locally as a 200 skipped
// report with no core contact. It needs ESHU_TEST_PG_DSN naming a
// superuser on a throwaway cluster; the live-postgres CI job runs it and
// fails on a skip.
func TestDeltaUnionReaderLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the delta-union reader proof needs a live database")
	}
	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "dur", deltaunionread.ReadGrants())

	t.Run("identity", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// Every session below runs through the pinned pool: the pin,
		// not the DSN, owns search_path.
		pinned := func(t *testing.T, dsn string) *pgxpool.Pool {
			t.Helper()
			cfg, err := deltaunionread.LoadConfig(func(k string) string {
				if k == deltaunionread.DSNEnv {
					return dsn
				}
				return ""
			})
			if err != nil {
				t.Fatalf("load reader config: %v", err)
			}
			pool, err := deltaunionread.Open(cfg)
			if err != nil {
				t.Fatalf("Open is lazy and must not refuse: %v", err)
			}
			t.Cleanup(pool.Close)
			return pool
		}
		queryRow := func(t *testing.T, pool *pgxpool.Pool, sql string, dest ...any) {
			t.Helper()
			conn, err := pool.Acquire(ctx)
			if err != nil {
				t.Fatalf("acquire: %v", err)
			}
			defer conn.Release()
			if err := conn.QueryRow(ctx, sql).Scan(dest...); err != nil {
				t.Fatalf("query %.40q: %v", sql, err)
			}
		}
		pool := pinned(t, db.roleDSN(role, "auto"))
		var user, searchPath string
		var inRecovery bool
		queryRow(t, pool, `SELECT current_user, current_setting('search_path'), pg_is_in_recovery()`, &user, &searchPath, &inRecovery)
		if user != role.name {
			t.Errorf("current_user = %q, want the role %q", user, role.name)
		}
		if searchPath != "public" {
			t.Errorf("search_path = %q, want the forced public", searchPath)
		}
		if inRecovery {
			t.Error("pg_is_in_recovery() = true, want the primary")
		}

		// A DSN-supplied search_path under options loses to the forced
		// startup parameter. The space is percent-encoded: pgx keeps a
		// literal + inside the options value.
		hostile := db.roleDSN(role, "auto") + "&options=-c%20search_path%3Dattacker"
		queryRow(t, pinned(t, hostile), `SELECT current_setting('search_path')`, &searchPath)
		if searchPath != "public" {
			t.Errorf("hostile search_path = %q, want the forced public", searchPath)
		}
	})

	t.Run("superuser refused", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cfg, err := deltaunionread.LoadConfig(func(k string) string {
			if k == deltaunionread.DSNEnv {
				return db.dsn("", "", map[string]string{"sslmode": "disable"})
			}
			return ""
		})
		if err != nil {
			t.Fatalf("load superuser config: %v", err)
		}
		pool, err := deltaunionread.Open(cfg)
		if err != nil {
			t.Fatalf("Open is lazy and must not refuse: %v", err)
		}
		defer pool.Close()
		conn, err := pool.Acquire(ctx)
		if err == nil {
			conn.Release()
			t.Fatal("Acquire as superuser succeeded, want the pin refusal")
		}

		core := screamingCore(t)
		defer core.Close()
		superEnv := deltaLiveEnv(db.dsn("", "", map[string]string{"sslmode": "disable"}))
		superBoot, _ := bootRetireLane(t, core.URL, superEnv)
		req := httptest.NewRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		superBoot.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusInternalServerError {
			t.Errorf("superuser lane = %d %s, want the primary-step 500 (refused, never wired)", rec.Code, rec.Body.String())
		}
	})

	t.Run("wired lane serves locally", func(t *testing.T) {
		core := screamingCore(t)
		defer core.Close()
		b, logs := bootRetireLane(t, core.URL, deltaLiveEnv(db.roleDSN(role, "auto")))
		if got := logs.String(); !strings.Contains(got, `"msg":"delta-union reader pool configured"`) ||
			!strings.Contains(got, `"msg":"delta-union compute lane wired"`) {
			t.Fatalf("logs lack the reader pool and wired lane lines:\n%s", got)
		}
		if closers := strings.Join(closerNames(b), ","); !strings.Contains(closers, deltaUnionReadPoolCloser+",") &&
			!strings.Contains(closers, ","+deltaUnionReadPoolCloser) {
			t.Fatalf("closers = %s, want the delta pool on the drain list", closers)
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v0/admin/delta-union/completeness?scope=s1", nil)
		req.Header.Set("Authorization", "Bearer key")
		rec := httptest.NewRecorder()
		b.handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outcome":"skipped"`) {
			t.Errorf("wired = %d %s, want the local skipped report (empty fleet, no graph read, no core forward)", rec.Code, rec.Body.String())
		}
	})
}

// deltaLiveEnv is the flag-ON lane environment over one delta-reader
// DSN. Every other lane stays dark.
func deltaLiveEnv(deltaDSN string) map[string]string {
	return map[string]string{
		api.DeltaUnionComputeEnvVar:             "true",
		deltaunionread.DSNEnv:                   deltaDSN,
		deltaunionread.MaxConnsEnv:              "",
		graphBackendEnvVar:                      "neo4j",
		graphread.EnvURI:                        "bolt://127.0.0.1:1",
		graphread.EnvUsername:                   "reader",
		graphread.EnvPassword:                   "pw",
		graphread.EnvDatabase:                   "neo4j",
		graphread.EnvMaxConns:                   "",
		adminread.AdminReadDSNEnv:               "",
		authread.AuthReadDSNEnv:                 "",
		api.AuthComputeEnvVar:                   "",
		api.CollectorFailuresQueryComputeEnvVar: "",
		api.CollectorAcksQueryComputeEnvVar:     "",
		"ESHU_LOCAL_AUTH":                       "",
	}
}
