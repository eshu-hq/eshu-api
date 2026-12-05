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
)

// G3 L0b (eshu-hq/eshu-api#556): the auth admin_read pool loads and opens
// (lazily, no dial) through the same boot seam as the session and audit
// pools. Nothing mounts it on this build; the G3 L1 leaf (#557) does.

// g3AdminReadDSN is a sentinel DSN on its own login.
var g3AdminReadDSN = strings.Replace(g2SentinelDSN, "g2user7d", "g3read7d", 1)

// threeAuthPoolEnv sets the flag and all three auth library DSNs.
func threeAuthPoolEnv() map[string]string {
	return map[string]string{
		api.AuthComputeEnvVar:     "1",
		authwrite.SessionDSNEnv:   g2SentinelDSN,
		authwrite.AuditDSNEnv:     strings.Replace(g2SentinelDSN, "g2user7d", "g2audit7d", 1),
		authwrite.AdminReadDSNEnv: g3AdminReadDSN,
	}
}

// TestOpenAuthPoolsOpensAdminRead pins the configured case: flag on and
// the admin_read DSN set opens the pool at its default 2, and the boot
// line reports the new per-replica demand, 8, and the primary-line total
// (4 + 2 + 2) x (1 + 1) + 933 = 949.
func TestOpenAuthPoolsOpensAdminRead(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(threeAuthPoolEnv()), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if _, ok := pools.DB(authwrite.AdminRead); !ok || len(*opened) != 1 || pools.MaxConns(authwrite.AdminRead) != 2 {
		t.Fatalf("pools = %v, opens = %d, want admin_read open at 2", pools, len(*opened))
	}
	out := logs.String()
	for _, want := range []string{"configured=\"[session audit admin_read]\"", "absent=\"[session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"", "per_replica_conns=8", "primary_line_total=768"} {
		if !strings.Contains(out, want) {
			t.Errorf("log %q missing %s", out, want)
		}
	}
	for _, leak := range []string{"g2user7d", "g3read7d", "g2pass7d", "g2host7d", "g2db7d"} {
		if strings.Contains(out, leak) {
			t.Errorf("log leaks %q: %s", leak, out)
		}
	}
}

// TestOpenAuthPoolsAdminReadAbsentListed pins the absent case: with the
// admin_read DSN unset the pool is not opened and the boot line lists it
// absent; the boot does not refuse.
func TestOpenAuthPoolsAdminReadAbsentListed(t *testing.T) {
	stubAuthPoolOpen(t)
	env := threeAuthPoolEnv()
	delete(env, authwrite.AdminReadDSNEnv)
	var logs bytes.Buffer
	pools, err := openAuthPools(bootEnv(env), slog.New(slog.NewTextHandler(&logs, nil)))
	if err != nil {
		t.Fatalf("openAuthPools: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	if _, ok := pools.DB(authwrite.AdminRead); ok || pools.MaxConns(authwrite.AdminRead) != 0 {
		t.Fatal("an unset admin_read DSN must leave the pool unopened")
	}
	if out := logs.String(); !strings.Contains(out, "absent=\"[admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]\"") || !strings.Contains(out, "per_replica_conns=6") {
		t.Fatalf("log = %q, want admin_read absent and 6 per replica", out)
	}
}

// TestOpenAuthPoolsAdminReadOverShareRefusesBeforeOpen pins the budget
// through the boot: an admin_read ceiling that takes the auth demand past
// the 124-per-replica share refuses before any pool is built.
func TestOpenAuthPoolsAdminReadOverShareRefusesBeforeOpen(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	env := threeAuthPoolEnv()
	env[authwrite.AdminReadMaxConnsEnv] = "119" // 4 + 2 + 119 = 125
	_, err := openAuthPools(bootEnv(env), nil)
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("err = %v, want a budget refusal", err)
	}
	if len(*opened) != 0 {
		t.Fatal("an over-budget boot must open nothing")
	}
}

// TestValidatePrimaryLineCountsAdminRead pins the joint check with the
// adminwrite writer pools at the new auth demand of 8: 8 + 116 = 124 fits
// the share, 8 + 117 = 125 refuses and names both demands and the share.
func TestValidatePrimaryLineCountsAdminRead(t *testing.T) {
	if err := validatePrimaryLine(8, 116); err != nil {
		t.Fatalf("(8, 116) = 1000 must pass: %v", err)
	}
	err := validatePrimaryLine(8, 117)
	if err == nil {
		t.Fatal("(8, 117) = 1002 must refuse")
	}
	for _, want := range []string{"auth 8 + adminwrite 117", "share 124"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q must name %q", err, want)
		}
	}
}

// TestAdminReadFlagOffReadsNothingAndKeepsGolden pins the dark default:
// with the flag off, the admin_read variables (a bad ceiling included)
// are never read, no pool opens, and GET /metrics is the base golden
// byte for byte.
func TestAdminReadFlagOffReadsNothingAndKeepsGolden(t *testing.T) {
	opened := stubAuthPoolOpen(t)
	spy := newEnvSpy(map[string]string{
		authwrite.AdminReadDSNEnv:      g3AdminReadDSN,
		authwrite.AdminReadMaxConnsEnv: "lots",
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
	t.Setenv(authwrite.AdminReadDSNEnv, g3AdminReadDSN)
	t.Setenv(authwrite.AdminReadMaxConnsEnv, "lots")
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
