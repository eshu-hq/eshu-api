// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// G6/G7 L0b (eshu-hq/eshu-api#592): the auth admin_write,
// provider_write, provider_read, provider_probe, saml_login, and
// oauth_login pools load and open (lazily, no dial) through the same boot
// seam as the other auth library pools. Nothing mounts them on this
// build; the auth-G6 and auth-G7 L1 leaves do.

// g6g7BootPool is one G6/G7 pool with its variables and the sentinel
// login its DSN carries.
type g6g7BootPool struct {
	pool   authwrite.Pool
	dsnEnv string
	maxEnv string
	login  string
}

// g6g7BootPools lists the six G6/G7 pools in the closed order, each on
// its own sentinel login.
var g6g7BootPools = []g6g7BootPool{
	{authwrite.AdminWrite, authwrite.AdminWriteDSNEnv, authwrite.AdminWriteMaxConnsEnv, "g6adminw7d"},
	{authwrite.ProviderWrite, authwrite.ProviderWriteDSNEnv, authwrite.ProviderWriteMaxConnsEnv, "g6provw7d"},
	{authwrite.ProviderRead, authwrite.ProviderReadDSNEnv, authwrite.ProviderReadMaxConnsEnv, "g6provr7d"},
	{authwrite.ProviderProbe, authwrite.ProviderProbeDSNEnv, authwrite.ProviderProbeMaxConnsEnv, "g6provp7d"},
	{authwrite.SAMLLogin, authwrite.SAMLLoginDSNEnv, authwrite.SAMLLoginMaxConnsEnv, "g7saml7d"},
	{authwrite.OAuthLogin, authwrite.OAuthLoginDSNEnv, authwrite.OAuthLoginMaxConnsEnv, "g7oauth7d"},
}

// g6g7AbsentAll is the boot line's rendering of all six G6/G7 pools
// absent, in the closed order.
const g6g7AbsentAll = "absent=\"[admin_write provider_write provider_read provider_probe saml_login oauth_login]\""

// twelveAuthPoolEnv sets the flag and all twelve auth library DSNs.
func twelveAuthPoolEnv() map[string]string {
	env := sixAuthPoolEnv()
	for _, gp := range g6g7BootPools {
		env[gp.dsnEnv] = strings.Replace(g2SentinelDSN, "g2user7d", gp.login, 1)
	}
	return env
}

// TestOpenAuthPoolsOpensG6G7Pools pins the configured case: flag on and
// all six G6/G7 DSNs set opens each pool at its default 2, and the boot
// line reports the new per-replica demand, 26, and the primary-line total
// 26 x (1 + 1) + 752 = 804.
func TestOpenAuthPoolsOpensG6G7Pools(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(twelveAuthPoolEnv()), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if len(*opened) != 1 {
		t.Fatalf("opens = %d, want 1", len(*opened))
	}
	for _, gp := range g6g7BootPools {
		if _, ok := pools.DB(gp.pool); !ok || pools.MaxConns(gp.pool) != 2 {
			t.Fatalf("pools = %v, want %s open at 2", pools, gp.pool)
		}
	}
	out := logs.String()
	for _, want := range []string{
		"configured=\"[session audit admin_read session_write identity_login identity_write " +
			"admin_write provider_write provider_read provider_probe saml_login oauth_login]\"",
		"absent=[]", "per_replica_conns=26", "primary_line_total=804",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q missing %s", out, want)
		}
	}
	leaks := []string{"g2user7d", "g3read7d", "g4write7d", "g5login7d", "g5ident7d", "g2pass7d", "g2host7d", "g2db7d"}
	for _, gp := range g6g7BootPools {
		leaks = append(leaks, gp.login)
	}
	for _, leak := range leaks {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}

// TestOpenAuthPoolsG6G7PoolsAbsentListed pins the absent case: with a
// G6/G7 DSN unset that pool is not opened and the boot line lists it
// absent; the boot does not refuse.
func TestOpenAuthPoolsG6G7PoolsAbsentListed(t *testing.T) {
	type absentCase struct {
		name  string
		unset []authwrite.Pool
		want  string
		conns string
	}
	all := make([]authwrite.Pool, 0, len(g6g7BootPools))
	for _, gp := range g6g7BootPools {
		all = append(all, gp.pool)
	}
	cases := []absentCase{{"all six", all, g6g7AbsentAll, "per_replica_conns=14"}}
	for _, gp := range g6g7BootPools {
		cases = append(cases, absentCase{
			string(gp.pool),
			[]authwrite.Pool{gp.pool},
			"absent=[" + string(gp.pool) + "]", "per_replica_conns=24",
		})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubAuthPoolOpen(t)
			env := twelveAuthPoolEnv()
			for _, p := range tc.unset {
				delete(env, p.DSNEnv())
			}
			var logs bytes.Buffer
			pools, err := openAuthPools(bootEnv(env), slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatalf("openAuthPools: %v", err)
			}
			t.Cleanup(func() { _ = pools.Close() })
			for _, p := range tc.unset {
				if _, ok := pools.DB(p); ok || pools.MaxConns(p) != 0 {
					t.Fatalf("an unset %s DSN must leave the pool unopened", p)
				}
			}
			if out := logs.String(); !strings.Contains(out, tc.want) || !strings.Contains(out, tc.conns) {
				t.Fatalf("log = %q, want %s and %s", out, tc.want, tc.conns)
			}
		})
	}
}

// TestOpenAuthPoolsG6G7OverShareRefusesBeforeOpen pins the budget
// through the boot: a G6/G7 ceiling that takes the auth demand past the
// 124-per-replica share refuses before any pool is built.
func TestOpenAuthPoolsG6G7OverShareRefusesBeforeOpen(t *testing.T) {
	for _, gp := range g6g7BootPools {
		t.Run(string(gp.pool), func(t *testing.T) {
			opened := stubAuthPoolOpen(t)
			env := twelveAuthPoolEnv()
			env[gp.maxEnv] = "101" // 26 - 2 + 101 = 125
			_, err := openAuthPools(bootEnv(env), nil)
			if err == nil || !strings.Contains(err.Error(), "budget") {
				t.Fatalf("err = %v, want a budget refusal", err)
			}
			if len(*opened) != 0 {
				t.Fatal("an over-budget boot must open nothing")
			}
			env[gp.maxEnv] = "100" // 124 fills the share
			pools, err := openAuthPools(bootEnv(env), nil)
			if err != nil {
				t.Fatalf("124 must pass: %v", err)
			}
			t.Cleanup(func() { _ = pools.Close() })
		})
	}
}

// TestValidatePrimaryLineCountsG6G7Pools pins the joint check with the
// admin mutation writer pools at the new auth demand of 26. One enabled
// lane's 4 makes 30 of the 124 share; 26 + 98 = 124 fills it, and 26 + 99 =
// 125 refuses and names both demands and the share.
func TestValidatePrimaryLineCountsG6G7Pools(t *testing.T) {
	if err := validatePrimaryLine(26, 4); err != nil {
		t.Fatalf("(26, 4) = 812 must pass: %v", err)
	}
	if spare := poolbudget.PrimaryPerReplicaShare() - 26 - 4; spare != 94 {
		t.Fatalf("share left after auth 26 + adminwrite 4 = %d, want 94", spare)
	}
	if err := validatePrimaryLine(26, 98); err != nil {
		t.Fatalf("(26, 98) = 1000 must pass: %v", err)
	}
	err := validatePrimaryLine(26, 99)
	if err == nil {
		t.Fatal("(26, 99) = 1002 must refuse")
	}
	for _, want := range []string{"auth 26 + adminwrite 99", "share 124"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must name %q", err, want)
		}
	}
}

// TestG6G7PoolsFlagOffReadsNothingAndKeepsGolden pins the dark default:
// with the flag off, the G6/G7 variables (bad ceilings included) are
// never read, no pool opens, and GET /metrics is the base golden byte
// for byte.
func TestG6G7PoolsFlagOffReadsNothingAndKeepsGolden(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	env := map[string]string{}
	for _, gp := range g6g7BootPools {
		env[gp.dsnEnv] = strings.Replace(g2SentinelDSN, "g2user7d", gp.login, 1)
		env[gp.maxEnv] = "lots"
	}
	spy := newEnvSpy(env)
	if pools, err := openAuthPools(spy.getenv, nil); err != nil || pools != nil {
		t.Fatalf("openAuthPools = (%v, %v), want (nil, nil) with the flag off", pools, err)
	}
	if keys := spy.keys(); len(keys) != 1 || keys[0] != api.AuthComputeEnvVar {
		t.Fatalf("flag off read %v, want only %s", keys, api.AuthComputeEnvVar)
	}

	want, err := os.ReadFile(metricsGolden)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	restoreOtelGlobal(t)
	bootFlag(t, false)
	t.Setenv(localAuthEnvVar, "")
	for k, v := range env {
		t.Setenv(k, v)
	}
	b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build(flag off) = %v", err)
	}
	t.Cleanup(func() { closePools(b.closers(), poolCloseTimeout, slog.New(slog.DiscardHandler)) })
	rec := httptest.NewRecorder()
	b.handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if body := rec.Body.String(); body != string(want) || b.authPools != nil || len(*opened) != 0 {
		t.Fatalf("flag-off GET /metrics differs from the golden (pools opened %d):\n%s", len(*opened), body)
	}
}
