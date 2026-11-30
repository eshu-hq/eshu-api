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

// G4 L0b (eshu-hq/eshu-api#568): the auth session_write pool loads and
// opens (lazily, no dial) through the same boot seam as the session,
// audit, and admin_read pools. Nothing mounts it on this build; the G4
// L1 leaf (#569) does.

// g4SessionWriteDSN is a sentinel DSN on its own login.
var g4SessionWriteDSN = strings.Replace(g2SentinelDSN, "g2user7d", "g4write7d", 1)

// fourAuthPoolEnv sets the flag and all four auth library DSNs.
func fourAuthPoolEnv() map[string]string {
	env := threeAuthPoolEnv()
	env[authwrite.SessionWriteDSNEnv] = g4SessionWriteDSN
	return env
}

// TestOpenAuthPoolsOpensSessionWrite pins the configured case: flag on
// and the session_write DSN set opens the pool at its default 2, and the
// boot line reports the new per-replica demand, 10, and the primary-line
// total (4 + 2 + 2 + 2) x (1 + 1) + 933 = 953.
func TestOpenAuthPoolsOpensSessionWrite(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(fourAuthPoolEnv()), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if _, ok := pools.DB(authwrite.SessionWrite); !ok || len(*opened) != 1 || pools.MaxConns(authwrite.SessionWrite) != 2 {
		t.Fatalf("pools = %v, opens = %d, want session_write open at 2", pools, len(*opened))
	}
	out := logs.String()
	for _, want := range []string{
		"configured=\"[session audit admin_read session_write]\"", "absent=\"[identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"",
		"per_replica_conns=10", "primary_line_total=953",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q missing %s", out, want)
		}
	}
	for _, leak := range []string{"g2user7d", "g3read7d", "g4write7d", "g2pass7d", "g2host7d", "g2db7d"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}

// TestOpenAuthPoolsSessionWriteAbsentListed pins the absent case: with
// the session_write DSN unset the pool is not opened and the boot line
// lists it absent; the boot does not refuse.
func TestOpenAuthPoolsSessionWriteAbsentListed(t *testing.T) {
	stubAuthPoolOpen(t)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(threeAuthPoolEnv()), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if _, ok := pools.DB(authwrite.SessionWrite); ok || pools.MaxConns(authwrite.SessionWrite) != 0 {
		t.Fatal("an unset session_write DSN must leave the pool unopened")
	}
	if out := logs.String(); !strings.Contains(out, "absent=\"[session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"") || !strings.Contains(out, "per_replica_conns=8") {
		t.Fatalf("log = %q, want session_write absent and 8 per replica", out)
	}
}

// TestOpenAuthPoolsSessionWriteOverShareRefusesBeforeOpen pins the
// budget through the boot: a session_write ceiling that takes the auth
// demand past the 33-per-replica share refuses before any pool is built.
func TestOpenAuthPoolsSessionWriteOverShareRefusesBeforeOpen(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	env := fourAuthPoolEnv()
	env[authwrite.SessionWriteMaxConnsEnv] = "26" // 4 + 2 + 2 + 26 = 34
	_, err := openAuthPools(bootEnv(env), nil)
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("err = %v, want a budget refusal", err)
	}
	if len(*opened) != 0 {
		t.Fatal("an over-budget boot must open nothing")
	}
}

// TestValidatePrimaryLineCountsSessionWrite pins the joint check with
// the adminwrite writer pools at the new auth demand of 10. A 22-
// connection adminwrite reservation (the admin-mutations writer pools)
// fits with 1 to spare, 10 + 23 = 33 fills the share, and 10 + 24 = 34
// refuses and names both demands and the share.
func TestValidatePrimaryLineCountsSessionWrite(t *testing.T) {
	if err := validatePrimaryLine(10, 22); err != nil {
		t.Fatalf("(10, 22) = 997 must pass: %v", err)
	}
	if spare := poolbudget.PrimaryPerReplicaShare() - 10 - 22; spare != 1 {
		t.Fatalf("share left after auth 10 + adminwrite 22 = %d, want 1", spare)
	}
	if err := validatePrimaryLine(10, 23); err != nil {
		t.Fatalf("(10, 23) = 999 must pass: %v", err)
	}
	err := validatePrimaryLine(10, 24)
	if err == nil {
		t.Fatal("(10, 24) = 1001 must refuse")
	}
	for _, want := range []string{"auth 10 + adminwrite 24", "share 33"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must name %q", err, want)
		}
	}
}

// TestSessionWriteFlagOffReadsNothingAndKeepsGolden pins the dark
// default: with the flag off, the session_write variables (a bad ceiling
// included) are never read, no pool opens, and GET /metrics is the base
// golden byte for byte.
func TestSessionWriteFlagOffReadsNothingAndKeepsGolden(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	spy := newEnvSpy(map[string]string{
		authwrite.SessionWriteDSNEnv:      g4SessionWriteDSN,
		authwrite.SessionWriteMaxConnsEnv: "lots",
	})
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
	t.Setenv(authwrite.SessionWriteDSNEnv, g4SessionWriteDSN)
	t.Setenv(authwrite.SessionWriteMaxConnsEnv, "lots")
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
