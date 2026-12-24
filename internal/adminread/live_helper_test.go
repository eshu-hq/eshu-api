// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"

	"github.com/jackc/pgx/v5/pgxpool"
)

// newLiveStore opens the cohesive read pool (#889) over dsn through
// internal/pgpools and binds the store to it, mirroring production.
// The returned close func closes the pools.
func newLiveStore(t *testing.T, dsn string) (*Store, func()) {
	t.Helper()
	dsn = liveReaderDSN(t, dsn)
	cfg, err := pgpools.LoadConfig(func(key string) string {
		switch key {
		case pgpools.ReadDSNEnv:
			return dsn
		case pgpools.ReadMaxConnsEnv:
			return "4"
		}
		return ""
	})
	if err != nil {
		t.Fatalf("pgpools.LoadConfig: %v", err)
	}
	pools, err := pgpools.Open(cfg, pgpools.OpenOptions{})
	if err != nil {
		t.Fatalf("pgpools.Open: %v", err)
	}
	db, ok := pools.DB(pgpools.Read)
	if !ok {
		t.Fatal("pgpools: read pool not configured")
	}
	return NewStoreFromSQLDB(db), func() { _ = pools.Close() }
}

// liveReaderDSN creates a least-privilege login role in the
// scratch database dsn names (SELECT on its tables, nothing else)
// and returns that role's DSN: the pinned pgpools pool refuses the
// scratch owner, who is the fixture superuser (#889 Phase 3).
func liveReaderDSN(t *testing.T, dsn string) string {
	t.Helper()
	ctx := context.Background()
	owner, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("open scratch owner pool: %v", err)
	}
	defer owner.Close()
	role := fmt.Sprintf("live_reader_%d", time.Now().UTC().UnixNano())
	password := fmt.Sprintf("pw_%d", time.Now().UTC().UnixNano())
	var dbName string
	if err := owner.QueryRow(ctx, "SELECT current_database()").Scan(&dbName); err != nil {
		t.Fatalf("current_database: %v", err)
	}
	for _, stmt := range []string{
		fmt.Sprintf("CREATE ROLE %s LOGIN NOSUPERUSER PASSWORD '%s'", role, password),
		"GRANT CONNECT ON DATABASE " + dbName + " TO " + role,
		"GRANT USAGE ON SCHEMA public TO " + role,
		"GRANT SELECT ON ALL TABLES IN SCHEMA public TO " + role,
	} {
		if _, err := owner.Exec(ctx, stmt); err != nil {
			t.Fatalf("reader role setup %q: %v", stmt, err)
		}
	}
	t.Cleanup(func() {
		clean, err := pgxpool.New(ctx, dsn)
		if err != nil {
			t.Errorf("cleanup owner pool: %v", err)
			return
		}
		defer clean.Close()
		_, _ = clean.Exec(ctx, "DROP OWNED BY "+role)
		_, _ = clean.Exec(ctx, "DROP ROLE IF EXISTS "+role)
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse scratch DSN: %v", err)
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}
