// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

// G3 L0b (eshu-hq/eshu-api#556): the admin_read pool is the third
// closed pool, defined exactly as Session and Audit are.

// threePoolEnv sets the first three DSNs (session, audit, admin_read) on
// distinct logins.
func threePoolEnv() map[string]string {
	return map[string]string{
		SessionDSNEnv:   dsnFor("s"),
		AuditDSNEnv:     dsnFor("a"),
		AdminReadDSNEnv: dsnFor("r"),
	}
}

// TestAdminReadPoolConfigured pins the defaults with the first three set: the
// admin_read pool opens at 2, and the per-replica demand on the primary
// line rises from 6 to 8, (4 + 2 + 2) x (1 + 1) = 16 on top of the 933
// worst case.
func TestAdminReadPoolConfigured(t *testing.T) {
	cfg, err := LoadConfig(envMap(threePoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Configured(); !slices.Equal(got, []Pool{Session, Audit, AdminRead}) {
		t.Fatalf("Configured = %v, want [session audit admin_read]", got)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(AdminRead) != DefaultAdminReadMaxConns || DefaultAdminReadMaxConns != 2 {
		t.Fatalf("admin_read max = %d (default %d), want 2", cfg.MaxConns(AdminRead), DefaultAdminReadMaxConns)
	}
	if got := cfg.PerReplicaConns(); got != 8 {
		t.Fatalf("PerReplicaConns = %d, want 8", got)
	}
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 768 {
		t.Fatalf("primary line total = %d, want 768", got)
	}
}

// TestAdminReadPoolAbsent pins that an unset admin_read DSN leaves the
// pool absent, never refused, and adds nothing to the budget.
func TestAdminReadPoolAbsent(t *testing.T) {
	env := threePoolEnv()
	delete(env, AdminReadDSNEnv)
	cfg, err := LoadConfig(envMap(env))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(AdminRead, SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(AdminRead) != 0 || cfg.PerReplicaConns() != 6 {
		t.Fatalf("admin_read max = %d, per replica = %d, want 0 and 6", cfg.MaxConns(AdminRead), cfg.PerReplicaConns())
	}

	only, err := LoadConfig(envMap(map[string]string{AdminReadDSNEnv: dsnFor("r"), AdminReadMaxConnsEnv: " 3 "}))
	if err != nil {
		t.Fatalf("LoadConfig(admin_read only): %v", err)
	}
	if got := only.Absent(); !slices.Equal(got, withG6G7(Session, Audit, SessionWrite, IdentityLogin, IdentityWrite)) || only.MaxConns(AdminRead) != 3 {
		t.Fatalf("Absent = %v, admin_read max = %d, want [session audit session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login] and 3", got, only.MaxConns(AdminRead))
	}
}

// TestAdminReadPoolRefusals pins the MAX_CONNS bounds and the identity
// and parse refusals on the new pool. Each error names the variable.
func TestAdminReadPoolRefusals(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantEnv string
	}{
		{"max without dsn", map[string]string{AdminReadMaxConnsEnv: "3"}, AdminReadMaxConnsEnv},
		{"max not integer", map[string]string{AdminReadDSNEnv: dsnFor("r"), AdminReadMaxConnsEnv: "lots"}, AdminReadMaxConnsEnv},
		{"max below floor", map[string]string{AdminReadDSNEnv: dsnFor("r"), AdminReadMaxConnsEnv: "1"}, AdminReadMaxConnsEnv},
		{"max zero", map[string]string{AdminReadDSNEnv: dsnFor("r"), AdminReadMaxConnsEnv: "0"}, AdminReadMaxConnsEnv},
		{"max above server", map[string]string{AdminReadDSNEnv: dsnFor("r"), AdminReadMaxConnsEnv: "1001"}, AdminReadMaxConnsEnv},
		{"unparseable dsn", map[string]string{AdminReadDSNEnv: "postgres://u:p@h:notaport/db"}, AdminReadDSNEnv},
		{"same login as session", map[string]string{SessionDSNEnv: dsnFor("same"), AdminReadDSNEnv: dsnFor("same")}, ""},
		{"same login as audit", map[string]string{AuditDSNEnv: dsnFor("same"), AdminReadDSNEnv: dsnFor("same")}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := LoadConfig(envMap(tc.env))
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.HasPrefix(err.Error(), "authwrite: ") {
				t.Fatalf("error %q must carry the package prefix", err)
			}
			if tc.wantEnv != "" && !strings.Contains(err.Error(), tc.wantEnv) {
				t.Fatalf("error %q must name %s", err, tc.wantEnv)
			}
			if tc.wantEnv == "" && !strings.Contains(err.Error(), string(AdminRead)) {
				t.Fatalf("error %q must name the admin_read pool", err)
			}
		})
	}
}

// TestAdminReadPoolCountsAgainstTheShare drives the 124-per-replica
// primary-line share through the loader with the new pool: 120 + 2 + 2 =
// 124 passes (1000), and one more admin_read connection, 125, refuses
// (1002).
func TestAdminReadPoolCountsAgainstTheShare(t *testing.T) {
	env := threePoolEnv()
	env[SessionMaxConnsEnv] = "120"
	if _, err := LoadConfig(envMap(env)); err != nil {
		t.Fatalf("124 must pass: %v", err)
	}
	env[AdminReadMaxConnsEnv] = "3"
	_, err := LoadConfig(envMap(env))
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("125 must refuse with a budget error, got %v", err)
	}
}

// TestConnectObserverSeesAdminReadFailure pins that the generic observer
// seam (eshu-hq/eshu-api#523) covers the new pool: a failed admin_read
// connect reaches the observer once, labeled admin_read, while the
// healthy session and audit pools report nothing.
func TestConnectObserverSeesAdminReadFailure(t *testing.T) {
	refusing := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	healthy := newFakePG(t, "f", "off", "off")
	cfg, err := LoadConfig(envMap(map[string]string{
		SessionDSNEnv:   "postgres://u_obs_s:pw@/db?sslmode=disable&host=" + healthy.host(),
		AuditDSNEnv:     "postgres://u_obs_a:pw@/db?sslmode=disable&host=" + healthy.host(),
		AdminReadDSNEnv: "postgres://u_obs_r:pw@/db?sslmode=disable&host=" + refusing.host(),
	}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	var rec recorder
	pools.SetConnectObserver(rec.observe)

	for _, p := range []Pool{Session, Audit} {
		c, err := connect(t, mustDB(t, pools, p))
		if err != nil {
			t.Fatalf("%s connect: %v", p, err)
		}
		_ = c.Close()
	}
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("observations after healthy connects = %v, want none", got)
	}
	_, err = connect(t, mustDB(t, pools, AdminRead))
	var ce *ConnectError
	if err == nil || !errors.As(err, &ce) || ce.Pool() != AdminRead {
		t.Fatalf("admin_read connect err = %v, want an admin_read ConnectError", err)
	}
	if got := rec.all(); !slices.Equal(got, []observation{{AdminRead, adminwrite.ReasonAuth}}) || refusing.accepts.Load() != 1 {
		t.Fatalf("observations = %v, dials = %d, want one {admin_read auth}", got, refusing.accepts.Load())
	}
	if string(rec.all()[0].pool) != "admin_read" {
		t.Fatalf("observer pool label = %q, want admin_read", rec.all()[0].pool)
	}
}
