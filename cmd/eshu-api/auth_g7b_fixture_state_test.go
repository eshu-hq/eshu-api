// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// TestFixture_AuthG7bStateConsumedOnce pins the state store's exactly-once
// semantics on the oauth_login role, egress-free, on the library's own SQL
// text: the OIDC and GitHub creates write their rows (upserting the
// provider config as the FINDING documents), the first consume returns the
// row, the second consume returns zero rows, an expired state never
// consumes, and the grant-resolution probe resolves the seeded mapping.
// A closed handle errors promptly (store down), and the 2x32 consume race
// across two same-DB pools leaves exactly one winner with no deadlock
// (40P01) and no 5xx-shaped surprise: every loser is a clean zero-row
// consume.
func TestFixture_AuthG7bStateConsumedOnce(t *testing.T) {
	f := newG7bFixture(t)
	ctx := context.Background()
	db := g7bRoleDB(t, f.oauthDSN)
	now := g7bNow(t)
	issued, expires := now, now.Add(time.Hour)

	// The library create carries no RETURNING: the write proves itself on
	// the consume leg and the row counts below.
	if res, err := db.ExecContext(ctx, g7bCreateOIDCState,
		"st-g7b-oidc-1", "nh-g7b-oidc-1", "pc-g7b-oidc-1", "pkh-1", "iss-1", "cid-1",
		"t-active", "w-1", "rh-1", "/after-login", issued, expires, now); err != nil {
		t.Fatalf("oidc create: %v", err)
	} else if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("oidc create rows = %d, want 1", n)
	}
	var gotPC, gotTenant string
	if err := db.QueryRowContext(ctx, g7bConsumeOIDCState, "st-g7b-oidc-1", now).Scan(
		new(string), new(string), &gotPC, &gotTenant, new(string), new(string), new(string),
		new(time.Time), new(time.Time), new(time.Time)); err != nil {
		t.Fatalf("oidc first consume: %v", err)
	}
	if gotPC != "pc-g7b-oidc-1" || gotTenant != "t-active" {
		t.Fatalf("oidc consume = %s/%s, want pc-g7b-oidc-1/t-active", gotPC, gotTenant)
	}
	if err := db.QueryRowContext(ctx, g7bConsumeOIDCState, "st-g7b-oidc-1", now).Scan(
		new(string), new(string), new(string), new(string), new(string), new(string), new(string),
		new(time.Time), new(time.Time), new(time.Time)); err != sql.ErrNoRows {
		t.Fatalf("oidc second consume = %v, want exactly no rows", err)
	}

	if res, err := db.ExecContext(ctx, g7bCreateGitHubState,
		"st-g7b-gh-1", "pc-g7b-gh-1", "pkh-1", "iss-1", "cid-1",
		"t-active", "w-1", "rh-1", "", issued, expires); err != nil {
		t.Fatalf("github create: %v", err)
	} else if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("github create rows = %d, want 1", n)
	}
	var pc string
	var ghState, ghTenant string
	if err := db.QueryRowContext(ctx, g7bConsumeGitHubState, "st-g7b-gh-1", now).Scan(
		&ghState, &pc, &ghTenant, new(string), new(string), new(string),
		new(time.Time), new(time.Time), new(time.Time)); err != nil {
		t.Fatalf("github first consume: %v", err)
	}
	if ghState != "st-g7b-gh-1" || ghTenant != "t-active" {
		t.Fatalf("github consume = %s/%s, want st-g7b-gh-1/t-active", ghState, ghTenant)
	}

	past := now.Add(-2 * time.Hour)
	if _, err := db.ExecContext(ctx, g7bCreateOIDCState,
		"st-g7b-expired", "nh-exp", "pc-g7b-oidc-1", "pkh-1", "iss-1", "cid-1",
		"t-active", "w-1", "rh-1", "", past, past.Add(time.Hour), past); err != nil {
		t.Fatalf("expired create: %v", err)
	}
	if err := db.QueryRowContext(ctx, g7bConsumeOIDCState, "st-g7b-expired", now).Scan(
		new(string), new(string), new(string), new(string), new(string), new(string), new(string),
		new(time.Time), new(time.Time), new(time.Time)); err != sql.ErrNoRows {
		t.Fatalf("expired consume = %v, want exactly no rows", err)
	}

	rows, err := db.QueryContext(ctx, g7bResolveGroupRoles,
		"t-active", "w-1", g7bSeedProvider, now, []string{g7bGroupHash, "grp-other"}, 10)
	if err != nil {
		t.Fatalf("group resolution: %v", err)
	}
	defer func() { _ = rows.Close() }()
	var roles []string
	for rows.Next() {
		var role, rev string
		if err := rows.Scan(&role, &rev); err != nil {
			t.Fatalf("group resolution scan: %v", err)
		}
		roles = append(roles, role)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("group resolution rows: %v", err)
	}
	if len(roles) != 1 || roles[0] != "r-reader" {
		t.Fatalf("group resolution = %v, want [r-reader]", roles)
	}

	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM identity_oidc_login_states WHERE consumed_at IS NOT NULL`); n != 1 {
		t.Errorf("consumed oidc states = %d, want 1", n)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM identity_github_login_states WHERE consumed_at IS NOT NULL`); n != 1 {
		t.Errorf("consumed github states = %d, want 1", n)
	}
	if n := g4Scalar(t, f.owner, `SELECT count(*) FROM identity_provider_configs WHERE provider_config_id IN ('pc-g7b-oidc-1','pc-g7b-gh-1') AND status = 'active'`); n != 2 {
		t.Errorf("upserted provider configs active = %d, want 2 (the login-start FINDING upsert)", n)
	}
}

// TestFixture_AuthG7bStoreDown pins the fail-closed store: a handle that
// cannot reach PostgreSQL errors promptly on the consume path instead of
// hanging or answering a row.
func TestFixture_AuthG7bStoreDown(t *testing.T) {
	f := newG7bFixture(t)
	ctx := context.Background()
	dead := dsnWith(t, f.base, f.scratch+"-absent", f.oauthRole, g2FixturePassword)
	db, err := sql.Open("pgx", dead)
	if err != nil {
		t.Fatalf("open dead store: %v", err)
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := db.ExecContext(ctx, g7bConsumeOIDCState, "st-down", g7bNow(t)); err == nil {
		t.Fatal("consume on a down store = nil, want an error")
	} else if msg := err.Error(); strings.Contains(msg, "st-down-closed") {
		t.Fatalf("down-store error carries a marker: %v", err)
	}
}

// TestFixture_AuthG7bStateContention runs the ruling's contention leg for
// the state store: two same-DB pools (start on one replica, callback on
// the other) with 32 parallel consumers each on one unconsumed OIDC state
// and one unconsumed GitHub state. Exactly one consumer per state wins; no
// consumer errors (in particular no 40P01 deadlock); the losers are clean
// zero-row consumes.
func TestFixture_AuthG7bStateContention(t *testing.T) {
	f := newG7bFixture(t)
	ctx := context.Background()
	owner := f.owner
	now := g7bNow(t)
	issued, expires := now, now.Add(time.Hour)
	mustExec(t, owner, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind,
provider_key_hash, status, created_at, updated_at) VALUES ('pc-g7b-race', 't-active', 'external_oidc', 'pkh-race',
'active', $1, $1) ON CONFLICT DO NOTHING`, now)
	for _, st := range []struct {
		table, hash string
		create      string
		args        []any
		consume     string
		cols        int
	}{
		{
			"identity_oidc_login_states", "st-g7b-race-oidc", g7bCreateOIDCState,
			[]any{
				"st-g7b-race-oidc", "nh-race", "pc-g7b-race", "pkh-race", "iss-race", "cid-race",
				"t-active", "w-1", "rh-race", "", issued, expires, now,
			},
			g7bConsumeOIDCState, 10,
		},
		{
			"identity_github_login_states", "st-g7b-race-gh", g7bCreateGitHubState,
			[]any{
				"st-g7b-race-gh", "pc-g7b-race-gh", "pkh-race", "iss-race", "cid-race",
				"t-active", "w-1", "rh-race", "", issued, expires,
			},
			g7bConsumeGitHubState, 9,
		},
	} {
		poolA, poolB := g7bRoleDSNs(t, f.oauthDSN)
		args := append([]any{}, st.args...)
		if res, err := poolA.ExecContext(ctx, st.create, args...); err != nil {
			t.Fatalf("%s race create: %v", st.table, err)
		} else if n, _ := res.RowsAffected(); n != 1 {
			t.Fatalf("%s race create rows = %d, want 1", st.table, n)
		}
		var wins atomic.Int64
		var errs atomic.Int64
		var deadlock atomic.Int64
		var wg sync.WaitGroup
		for i := 0; i < 64; i++ {
			wg.Add(1)
			pool := poolA
			if i%2 == 1 {
				pool = poolB
			}
			go func() {
				defer wg.Done()
				// Classify: one row wins, no rows is the clean loser, any
				// error (in particular 40P01) fails the leg.
				dest := make([]any, st.cols)
				for i := range dest {
					dest[i] = new(any)
				}
				qerr := pool.QueryRowContext(ctx, st.consume, st.hash, g7bNow(t)).Scan(dest...)
				switch qerr {
				case nil:
					wins.Add(1)
				case sql.ErrNoRows:
				default:
					errs.Add(1)
					if strings.Contains(qerr.Error(), "40P01") {
						deadlock.Add(1)
					}
				}
			}()
		}
		wg.Wait()
		if got := wins.Load(); got != 1 {
			t.Errorf("%s race winners = %d, want exactly 1", st.table, got)
		}
		if got := errs.Load(); got != 0 {
			t.Errorf("%s race errored consumes = %d, want 0", st.table, got)
		}
		if got := deadlock.Load(); got != 0 {
			t.Errorf("%s race deadlocks (40P01) = %d, want 0", st.table, got)
		}
	}
}
