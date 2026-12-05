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

// G5 L0b (eshu-hq/eshu-api#579): the auth identity_login and
// identity_write pools load and open (lazily, no dial) through the same
// boot seam as the other auth library pools. Nothing mounts them on this
// build; the auth-G5a and auth-G5b L1 leaves do.

// g5IdentityLoginDSN and g5IdentityWriteDSN are sentinel DSNs on their
// own logins.
var (
	g5IdentityLoginDSN = strings.Replace(g2SentinelDSN, "g2user7d", "g5login7d", 1)
	g5IdentityWriteDSN = strings.Replace(g2SentinelDSN, "g2user7d", "g5ident7d", 1)
)

// sixAuthPoolEnv sets the flag and the first six auth library DSNs
// (session through identity_write).
func sixAuthPoolEnv() map[string]string {
	env := fourAuthPoolEnv()
	env[authwrite.IdentityLoginDSNEnv] = g5IdentityLoginDSN
	env[authwrite.IdentityWriteDSNEnv] = g5IdentityWriteDSN
	return env
}

// TestOpenAuthPoolsOpensIdentityPools pins the configured case: flag on
// and both identity DSNs set opens each pool at its default 2, and the
// boot line reports the new per-replica demand, 14, and the primary-line
// total (4 + 2 + 2 + 2 + 2 + 2) x (1 + 1) + 933 = 961.
func TestOpenAuthPoolsOpensIdentityPools(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(sixAuthPoolEnv()), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if len(*opened) != 1 {
		t.Fatalf("opens = %d, want 1", len(*opened))
	}
	for _, p := range []authwrite.Pool{authwrite.IdentityLogin, authwrite.IdentityWrite} {
		if _, ok := pools.DB(p); !ok || pools.MaxConns(p) != 2 {
			t.Fatalf("pools = %v, want %s open at 2", pools, p)
		}
	}
	out := logs.String()
	for _, want := range []string{
		"configured=\"[session audit admin_read session_write identity_login identity_write]\"",
		"absent=\"[admin_write provider_write provider_read provider_probe saml_login oauth_login]\"",
		"per_replica_conns=14", "primary_line_total=780",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q missing %s", out, want)
		}
	}
	for _, leak := range []string{"g2user7d", "g3read7d", "g4write7d", "g5login7d", "g5ident7d", "g2pass7d", "g2host7d", "g2db7d"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}

// TestOpenAuthPoolsIdentityPoolsAbsentListed pins the absent case: with
// an identity DSN unset that pool is not opened and the boot line lists
// it absent; the boot does not refuse.
func TestOpenAuthPoolsIdentityPoolsAbsentListed(t *testing.T) {
	cases := []struct {
		name   string
		unset  []string
		absent []authwrite.Pool
		want   string
		conns  string
	}{
		{
			"both",
			[]string{authwrite.IdentityLoginDSNEnv, authwrite.IdentityWriteDSNEnv},
			[]authwrite.Pool{authwrite.IdentityLogin, authwrite.IdentityWrite},
			"absent=\"[identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"", "per_replica_conns=10",
		},
		{
			"identity_login",
			[]string{authwrite.IdentityLoginDSNEnv},
			[]authwrite.Pool{authwrite.IdentityLogin},
			"absent=\"[identity_login admin_write provider_write provider_read provider_probe saml_login oauth_login]\"", "per_replica_conns=12",
		},
		{
			"identity_write",
			[]string{authwrite.IdentityWriteDSNEnv},
			[]authwrite.Pool{authwrite.IdentityWrite},
			"absent=\"[identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"", "per_replica_conns=12",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubAuthPoolOpen(t)
			env := sixAuthPoolEnv()
			for _, k := range tc.unset {
				delete(env, k)
			}
			var logs bytes.Buffer
			pools, err := openAuthPools(bootEnv(env), slog.New(slog.NewTextHandler(&logs, nil)))
			if err != nil {
				t.Fatalf("openAuthPools: %v", err)
			}
			t.Cleanup(func() { _ = pools.Close() })
			for _, p := range tc.absent {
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

// TestOpenAuthPoolsIdentityOverShareRefusesBeforeOpen pins the budget
// through the boot: an identity ceiling that takes the auth demand past
// the 124-per-replica share refuses before any pool is built.
func TestOpenAuthPoolsIdentityOverShareRefusesBeforeOpen(t *testing.T) {
	for _, maxEnv := range []string{authwrite.IdentityLoginMaxConnsEnv, authwrite.IdentityWriteMaxConnsEnv} {
		t.Run(maxEnv, func(t *testing.T) {
			opened := stubAuthPoolOpen(t)
			env := sixAuthPoolEnv()
			env[maxEnv] = "113" // 4 + 2 + 2 + 2 + 2 + 113 = 125
			_, err := openAuthPools(bootEnv(env), nil)
			if err == nil || !strings.Contains(err.Error(), "budget") {
				t.Fatalf("err = %v, want a budget refusal", err)
			}
			if len(*opened) != 0 {
				t.Fatal("an over-budget boot must open nothing")
			}
			env[maxEnv] = "112" // 124 fills the share
			pools, err := openAuthPools(bootEnv(env), nil)
			if err != nil {
				t.Fatalf("124 must pass: %v", err)
			}
			t.Cleanup(func() { _ = pools.Close() })
		})
	}
}

// TestValidatePrimaryLineCountsIdentityPools pins the joint check with
// the admin mutation writer pools at the new auth demand of 14. One
// enabled lane's 4 makes 18 of the 124 share; 14 + 110 = 124 fills it, and
// 14 + 111 = 125 refuses and names both demands and the share.
func TestValidatePrimaryLineCountsIdentityPools(t *testing.T) {
	if err := validatePrimaryLine(14, 4); err != nil {
		t.Fatalf("(14, 4) = 788 must pass: %v", err)
	}
	if spare := poolbudget.PrimaryPerReplicaShare() - 14 - 4; spare != 106 {
		t.Fatalf("share left after auth 14 + adminwrite 4 = %d, want 106", spare)
	}
	if err := validatePrimaryLine(14, 110); err != nil {
		t.Fatalf("(14, 110) = 1000 must pass: %v", err)
	}
	err := validatePrimaryLine(14, 111)
	if err == nil {
		t.Fatal("(14, 111) = 1002 must refuse")
	}
	for _, want := range []string{"auth 14 + adminwrite 111", "share 124"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must name %q", err, want)
		}
	}
}

// TestIdentityPoolsFlagOffReadsNothingAndKeepsGolden pins the dark
// default: with the flag off, the identity variables (bad ceilings
// included) are never read, no pool opens, and GET /metrics is the base
// golden byte for byte.
func TestIdentityPoolsFlagOffReadsNothingAndKeepsGolden(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	env := map[string]string{
		authwrite.IdentityLoginDSNEnv:      g5IdentityLoginDSN,
		authwrite.IdentityLoginMaxConnsEnv: "lots",
		authwrite.IdentityWriteDSNEnv:      g5IdentityWriteDSN,
		authwrite.IdentityWriteMaxConnsEnv: "lots",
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
