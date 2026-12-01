// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package deltaunionread

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// openLoaded opens the pool over dsn for the pool contract tests. The DSN
// never resolves: Open never dials.
func openLoaded(t *testing.T, dsn string, maxConns string) *pgxpool.Pool {
	t.Helper()

	vars := map[string]string{DSNEnv: dsn}
	if maxConns != "" {
		vars[MaxConnsEnv] = maxConns
	}
	cfg, err := LoadConfig(envOf(vars))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestOpenRefusesAnAbsentConfig(t *testing.T) {
	t.Parallel()

	if pool, err := Open(Config{}); err == nil || pool != nil {
		t.Fatalf("Open(absent) = (%v, %v), want a refusal", pool, err)
	}
}

// TestOpenIsLazyPinnedAndSized pins the pool contract: Open never dials,
// the ceiling applies, the connect configuration carries the primary pin
// (a validator is installed), the startup message holds exactly one
// search_path=public, and the DSN-supplied application_name survives while
// an absent one takes the lane default.
func TestOpenIsLazyPinnedAndSized(t *testing.T) {
	t.Parallel()

	pool := openLoaded(t, "postgres://sentuser:sentpass@senthost.invalid:5432/sentdb?sslmode=disable", "3")
	if got := pool.Config().MaxConns; got != 3 {
		t.Fatalf("MaxConns = %d, want 3", got)
	}
	pinned := pool.Config().ConnConfig.ValidateConnect
	if pinned == nil {
		t.Fatal("ValidateConnect is nil, want the adminwrite primary pin")
	}
	params := pool.Config().ConnConfig.RuntimeParams
	if got := params["search_path"]; got != "public" {
		t.Fatalf("search_path = %q, want public", got)
	}
	folds := 0
	for k := range params {
		if strings.EqualFold(k, "search_path") {
			folds++
		}
	}
	if folds != 1 {
		t.Fatalf("%d runtime params fold to search_path, want exactly one", folds)
	}
	if got := params["application_name"]; got != appName {
		t.Fatalf("application_name = %q, want the lane default %q", got, appName)
	}
	stats := pool.Stat()
	if stats.MaxConns() != 3 || stats.TotalConns() != 0 {
		t.Fatalf("stats = max %d total %d, want ceiling 3 and no connection at open", stats.MaxConns(), stats.TotalConns())
	}
}

func TestOpenPreservesADNSApplicationName(t *testing.T) {
	t.Parallel()

	pool := openLoaded(t, "postgres://sentuser:sentpass@senthost.invalid:5432/sentdb?sslmode=disable&application_name=custom-app", "")
	if got := pool.Config().ConnConfig.RuntimeParams["application_name"]; got != "custom-app" {
		t.Fatalf("application_name = %q, want the DSN value", got)
	}
}

// TestOpenForcesSearchPathOverAHostileDSN pins that a DSN-supplied
// search_path under any key case cannot survive the pin: the startup
// message carries exactly the forced public value.
func TestOpenForcesSearchPathOverAHostileDSN(t *testing.T) {
	t.Parallel()

	pool := openLoaded(t, "postgres://sentuser:sentpass@senthost.invalid:5432/sentdb?sslmode=disable&options=-c%20search_path%3Dattacker", "")
	params := pool.Config().ConnConfig.RuntimeParams
	var folds []string
	for k, v := range params {
		if strings.EqualFold(k, "search_path") {
			folds = append(folds, k+"="+v)
		}
	}
	if !slices.Equal(folds, []string{"search_path=public"}) {
		t.Fatalf("search_path params = %q, want exactly [search_path=public]", folds)
	}
}

// TestOpenNeverDials proves laziness against an unroutable host: Open
// returns without error and Acquire is the first call that can fail.
func TestOpenNeverDials(t *testing.T) {
	t.Parallel()

	pool := openLoaded(t, "postgres://sentuser:sentpass@127.0.0.1:1/sentdb?sslmode=disable&connect_timeout=1", "")
	ctx := context.Background()
	if err := pool.Ping(ctx); err == nil {
		t.Fatal("Ping to an unroutable host must fail: the pool is lazy, not connected")
	}
	if got := pool.Stat().TotalConns(); got != 0 {
		t.Fatalf("total connections = %d after a failed ping, want 0", got)
	}
}
