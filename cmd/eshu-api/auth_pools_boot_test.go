// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// Issue #512 boot seam: the auth library session and audit pools load
// and open (lazily, no dial) only with ESHU_API_AUTH_COMPUTE on. Nothing
// mounts them on this build.

const g2SentinelDSN = "postgres://g2user7d:g2pass7d@g2host7d.invalid:5432/g2db7d?sslmode=disable"

// stubAuthPoolOpen swaps the pool constructor for the test and records
// each call and the pools it built.
func stubAuthPoolOpen(t *testing.T) *[]*authwrite.Pools {
	t.Helper()
	var opened []*authwrite.Pools
	prev := openAuthWritePools
	openAuthWritePools = func(cfg authwrite.Config) (*authwrite.Pools, error) {
		p, err := authwrite.Open(cfg)
		if err == nil {
			opened = append(opened, p)
		}
		return p, err
	}
	t.Cleanup(func() { openAuthWritePools = prev })
	return &opened
}

func TestOpenAuthPoolsFlagOffReadsNothing(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	spy := newEnvSpy(map[string]string{
		authwrite.SessionDSNEnv:      g2SentinelDSN,
		authwrite.SessionMaxConnsEnv: "lots",
		localAuthEnvVar:              "1",
	})
	pools, err := openAuthPools(spy.getenv, nil)
	if err != nil || pools != nil {
		t.Fatalf("openAuthPools = (%v, %v), want (nil, nil) with the flag off", pools, err)
	}
	if keys := spy.keys(); len(keys) != 1 || keys[0] != api.AuthComputeEnvVar {
		t.Fatalf("flag off read %v, want only %s", keys, api.AuthComputeEnvVar)
	}
	if len(*opened) != 0 {
		t.Fatal("flag off must open nothing")
	}
}

// TestOpenAuthPoolsRefusesLocalAuthConflict pins the conflict: the N3
// front and the library pools never run together. The error names the
// variables and never a value.
func TestOpenAuthPoolsRefusesLocalAuthConflict(t *testing.T) {
	for name, dsnEnv := range map[string]string{
		"session":        authwrite.SessionDSNEnv,
		"audit":          authwrite.AuditDSNEnv,
		"admin_read":     authwrite.AdminReadDSNEnv,
		"session_write":  authwrite.SessionWriteDSNEnv,
		"identity_login": authwrite.IdentityLoginDSNEnv,
		"identity_write": authwrite.IdentityWriteDSNEnv,
		"admin_write":    authwrite.AdminWriteDSNEnv,
		"provider_write": authwrite.ProviderWriteDSNEnv,
		"provider_read":  authwrite.ProviderReadDSNEnv,
		"provider_probe": authwrite.ProviderProbeDSNEnv,
		"saml_login":     authwrite.SAMLLoginDSNEnv,
		"oauth_login":    authwrite.OAuthLoginDSNEnv,
	} {
		t.Run(name, func(t *testing.T) {
			opened := stubAuthPoolOpen(t)
			env := bootEnv(map[string]string{
				api.AuthComputeEnvVar: "1",
				localAuthEnvVar:       "true",
				dsnEnv:                g2SentinelDSN,
			})
			_, err := openAuthPools(env, nil)
			if err == nil {
				t.Fatal("want a conflict refusal")
			}
			for _, want := range []string{localAuthEnvVar, dsnEnv, api.AuthComputeEnvVar} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q must name %s", err, want)
				}
			}
			for _, leak := range []string{"g2user7d", "g2pass7d", "g2host7d", "g2db7d"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error leaks %q: %s", leak, err)
				}
			}
			if len(*opened) != 0 {
				t.Fatal("a refused boot must open nothing")
			}
		})
	}
}

// TestOpenAuthPoolsLocalAuthWithoutDSNsPasses pins the shared flag: the
// G1 state (flag on, local auth on, no G2 DSN) still boots.
func TestOpenAuthPoolsLocalAuthWithoutDSNsPasses(t *testing.T) {
	stubAuthPoolOpen(t)
	var logs bytes.Buffer
	env := bootEnv(map[string]string{api.AuthComputeEnvVar: "1", localAuthEnvVar: "1"})
	pools, err := openAuthPools(env, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil || pools != nil {
		t.Fatalf("openAuthPools = (%v, %v), want (nil, nil)", pools, err)
	}
	out := logs.String()
	if !strings.Contains(out, "level=INFO") || !strings.Contains(out, "absent=\"[session audit admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"") {
		t.Fatalf("log = %q, want one info line listing every pool absent", out)
	}
}

func TestOpenAuthPoolsOpensLazilyAndLogs(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	var logs bytes.Buffer
	env := bootEnv(map[string]string{
		api.AuthComputeEnvVar:   "1",
		authwrite.SessionDSNEnv: g2SentinelDSN,
		authwrite.AuditDSNEnv:   strings.Replace(g2SentinelDSN, "g2user7d", "g2audit7d", 1),
	})
	pools, err := openAuthPools(env, slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if len(*opened) != 1 || pools.MaxConns(authwrite.Session) != 4 || pools.MaxConns(authwrite.Audit) != 2 {
		t.Fatalf("pools = %v, opens = %d", pools, len(*opened))
	}
	out := logs.String()
	for _, want := range []string{"level=INFO", "configured=\"[session audit]\"", "per_replica_conns=6", "primary_line_total=764"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q missing %s", out, want)
		}
	}
	for _, leak := range []string{"g2user7d", "g2pass7d", "g2host7d", "g2db7d"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}

// TestOpenAuthPoolsOverBudgetRefusesBeforeOpen pins that an oversized
// ceiling refuses the boot before any pool is built, so nothing can dial.
func TestOpenAuthPoolsOverBudgetRefusesBeforeOpen(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	env := bootEnv(map[string]string{
		api.AuthComputeEnvVar:        "1",
		authwrite.SessionDSNEnv:      g2SentinelDSN,
		authwrite.SessionMaxConnsEnv: "130",
	})
	_, err := openAuthPools(env, nil)
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("err = %v, want a budget refusal", err)
	}
	if len(*opened) != 0 {
		t.Fatal("an over-budget boot must open nothing")
	}
}

func TestValidatePrimaryLine(t *testing.T) {
	if err := validatePrimaryLine(6, 22); err != nil {
		t.Fatalf("(6, 22) = 808 must pass: %v", err)
	}
	if err := validatePrimaryLine(0, 0); err != nil {
		t.Fatalf("(0, 0) opens nothing and must pass: %v", err)
	}
	err := validatePrimaryLine(6, 119)
	if err == nil {
		t.Fatal("(6, 119) = 1002 must refuse")
	}
	if !strings.Contains(err.Error(), "auth 6 + adminwrite 119") {
		t.Fatalf("error %q must name both demands", err)
	}
}

// TestBootFlagOffIgnoresAuthPoolInputs pins the dark default through the
// whole boot: flag off, the G2 DSNs, a bad ceiling, and ESHU_LOCAL_AUTH
// together boot unchanged and open no pool.
func TestBootFlagOffIgnoresAuthPoolInputs(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv("ESHU_API_DELTA_UNION_COMPUTE", "")
	t.Setenv(api.AuthComputeEnvVar, "")
	t.Setenv(localAuthEnvVar, "1")
	t.Setenv(authwrite.SessionDSNEnv, "not a dsn")
	t.Setenv(authwrite.SessionMaxConnsEnv, "lots")
	t.Setenv(authwrite.AuditDSNEnv, g2SentinelDSN)
	b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err != nil {
		t.Fatalf("build() = %v, want a boot", err)
	}
	if b.authPools != nil || len(b.pools) != 0 || len(*opened) != 0 {
		t.Fatalf("flag off: authPools=%v pools=%d opens=%d, want none", b.authPools, len(b.pools), len(*opened))
	}
}

// TestBootConflictRefusesWithFlagOn pins the conflict through the boot.
func TestBootConflictRefusesWithFlagOn(t *testing.T) {
	stubAuthPoolOpen(t)
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv(localAuthEnvVar, "1")
	t.Setenv(authwrite.SessionDSNEnv, g2SentinelDSN)
	_, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build()
	if err == nil || !strings.Contains(err.Error(), localAuthEnvVar) {
		t.Fatalf("build() err = %v, want the local-auth conflict refusal", err)
	}
}

// TestBootAuthPoolsCloseOnLaterFailure pins the unwind: a step after the
// auth pools opened refuses the boot, and the pools are closed.
func TestBootAuthPoolsCloseOnLaterFailure(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv(localAuthEnvVar, "")
	t.Setenv(api.AuthComputeEnvVar, "1")
	t.Setenv(api.BootstrapModeEnvVar, "bogus") // applyAuthCompute refuses after the pools open
	t.Setenv(authwrite.SessionDSNEnv, g2SentinelDSN)
	if b, err := newServer("https://core:8443", "key", slog.New(slog.NewTextHandler(io.Discard, nil))).build(); err == nil {
		t.Fatalf("build() = %v, want a boot refusal", b)
	}
	if len(*opened) != 1 {
		t.Fatalf("opens = %d, want 1", len(*opened))
	}
	db, ok := (*opened)[0].DB(authwrite.Session)
	if !ok {
		t.Fatal("session pool missing")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := db.Conn(ctx); err == nil || !strings.Contains(err.Error(), "database is closed") {
		t.Fatalf("db.Conn after the failed boot = %v, want the closed-pool error", err)
	}
}

// TestValidatePrimaryLineNeverWraps pins that two family demands whose
// naive sum wraps negative still refuse (#518).
func TestValidatePrimaryLineNeverWraps(t *testing.T) {
	for _, tc := range [][2]int{
		{math.MaxInt, math.MaxInt},
		{math.MaxInt/2 + 1, math.MaxInt/2 + 1},
		{math.MaxInt, 1},
		{math.MaxInt / 2, 0},
	} {
		if err := validatePrimaryLine(tc[0], tc[1]); err == nil {
			t.Fatalf("validatePrimaryLine(%d, %d) must refuse", tc[0], tc[1])
		}
	}
}
