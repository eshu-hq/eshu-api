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

// G4 L0b (eshu-hq/eshu-api#568): the session_write pool is the fourth
// closed pool, defined exactly as Session, Audit, and AdminRead are.

// fourPoolEnv sets the first four DSNs (session through session_write) on
// distinct logins.
func fourPoolEnv() map[string]string {
	env := threePoolEnv()
	env[SessionWriteDSNEnv] = dsnFor("w")
	return env
}

// TestSessionWritePoolContract pins the new pool's names: pool value,
// environment variables, default ceiling, and application_name.
func TestSessionWritePoolContract(t *testing.T) {
	if SessionWrite != "session_write" || !SessionWrite.Valid() {
		t.Fatalf("SessionWrite = %q (valid %v), want a valid session_write", SessionWrite, SessionWrite.Valid())
	}
	if SessionWrite.DSNEnv() != "ESHU_API_AUTH_SESSION_WRITE_DSN" ||
		SessionWrite.MaxConnsEnv() != "ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS" ||
		SessionWrite.DefaultMaxConns() != 2 || DefaultSessionWriteMaxConns != 2 ||
		SessionWrite.AppName() != "eshu-api-authlib-session_write" {
		t.Fatalf("session_write contract = %s %s %d %s", SessionWrite.DSNEnv(), SessionWrite.MaxConnsEnv(),
			SessionWrite.DefaultMaxConns(), SessionWrite.AppName())
	}
}

// TestSessionWritePoolConfigured pins the defaults with the first four set:
// the session_write pool opens at 2, and the per-replica demand on the
// primary line rises from 8 to 10, (4 + 2 + 2 + 2) x (1 + 1) = 20 on
// top of the 933 worst case.
func TestSessionWritePoolConfigured(t *testing.T) {
	cfg, err := LoadConfig(envMap(fourPoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Configured(); !slices.Equal(got, []Pool{Session, Audit, AdminRead, SessionWrite}) {
		t.Fatalf("Configured = %v, want [session audit admin_read session_write]", got)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(SessionWrite) != 2 {
		t.Fatalf("session_write max = %d, want 2", cfg.MaxConns(SessionWrite))
	}
	if got := cfg.PerReplicaConns(); got != 10 {
		t.Fatalf("PerReplicaConns = %d, want 10", got)
	}
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 772 {
		t.Fatalf("primary line total = %d, want 772", got)
	}
}

// TestSessionWritePoolAbsent pins that an unset session_write DSN leaves
// the pool absent, never refused, and adds nothing to the budget.
func TestSessionWritePoolAbsent(t *testing.T) {
	cfg, err := LoadConfig(envMap(threePoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(SessionWrite) != 0 || cfg.PerReplicaConns() != 8 {
		t.Fatalf("session_write max = %d, per replica = %d, want 0 and 8", cfg.MaxConns(SessionWrite), cfg.PerReplicaConns())
	}

	only, err := LoadConfig(envMap(map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: " 3 "}))
	if err != nil {
		t.Fatalf("LoadConfig(session_write only): %v", err)
	}
	if got := only.Absent(); !slices.Equal(got, withG6G7(Session, Audit, AdminRead, IdentityLogin, IdentityWrite)) || only.MaxConns(SessionWrite) != 3 {
		t.Fatalf("Absent = %v, session_write max = %d, want [session audit admin_read identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login] and 3", got, only.MaxConns(SessionWrite))
	}
}

// TestSessionWritePoolRefusals pins the MAX_CONNS bounds (2..1000) and
// the identity and parse refusals on the new pool. Each error names the
// variable, or the pool for an identity clash.
func TestSessionWritePoolRefusals(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantEnv string
	}{
		{"max without dsn", map[string]string{SessionWriteMaxConnsEnv: "3"}, SessionWriteMaxConnsEnv},
		{"max not integer", map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: "lots"}, SessionWriteMaxConnsEnv},
		{"max below floor", map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: "1"}, SessionWriteMaxConnsEnv},
		{"max zero", map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: "0"}, SessionWriteMaxConnsEnv},
		{"max above server", map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: "1001"}, SessionWriteMaxConnsEnv},
		{"unparseable dsn", map[string]string{SessionWriteDSNEnv: "postgres://u:p@h:notaport/db"}, SessionWriteDSNEnv},
		{"same login as session", map[string]string{SessionDSNEnv: dsnFor("same"), SessionWriteDSNEnv: dsnFor("same")}, ""},
		{"same login as audit", map[string]string{AuditDSNEnv: dsnFor("same"), SessionWriteDSNEnv: dsnFor("same")}, ""},
		{"same login as admin_read", map[string]string{AdminReadDSNEnv: dsnFor("same"), SessionWriteDSNEnv: dsnFor("same")}, ""},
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
			if tc.wantEnv == "" && !strings.Contains(err.Error(), string(SessionWrite)) {
				t.Fatalf("error %q must name the session_write pool", err)
			}
		})
	}
	// The bounds themselves pass: 2 and 1000 parse, and only the budget
	// can refuse 1000.
	for _, raw := range []string{"2", "1000"} {
		_, err := LoadConfig(envMap(map[string]string{SessionWriteDSNEnv: dsnFor("w"), SessionWriteMaxConnsEnv: raw}))
		if err != nil && strings.Contains(err.Error(), SessionWriteMaxConnsEnv) {
			t.Fatalf("MAX_CONNS %s is in bounds, got %v", raw, err)
		}
	}
}

// TestSessionWritePoolCountsAgainstTheShare drives the 124-per-replica
// primary-line share through the loader with the new pool: 118 + 2 + 2 +
// 2 = 124 passes (1000), and one more session_write connection, 125,
// refuses (1002).
func TestSessionWritePoolCountsAgainstTheShare(t *testing.T) {
	env := fourPoolEnv()
	env[SessionMaxConnsEnv] = "118"
	if _, err := LoadConfig(envMap(env)); err != nil {
		t.Fatalf("124 must pass: %v", err)
	}
	env[SessionWriteMaxConnsEnv] = "3"
	_, err := LoadConfig(envMap(env))
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("125 must refuse with a budget error, got %v", err)
	}
}

// TestConnectObserverSeesSessionWriteFailure pins that the generic
// observer seam (eshu-hq/eshu-api#523) covers the new pool: a failed
// session_write connect reaches the observer once, labeled
// session_write, while the healthy pools report nothing.
func TestConnectObserverSeesSessionWriteFailure(t *testing.T) {
	refusing := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
	healthy := newFakePG(t, "f", "off", "off")
	cfg, err := LoadConfig(envMap(map[string]string{
		SessionDSNEnv:      "postgres://u_obs_s:pw@/db?sslmode=disable&host=" + healthy.host(),
		AuditDSNEnv:        "postgres://u_obs_a:pw@/db?sslmode=disable&host=" + healthy.host(),
		AdminReadDSNEnv:    "postgres://u_obs_r:pw@/db?sslmode=disable&host=" + healthy.host(),
		SessionWriteDSNEnv: "postgres://u_obs_w:pw@/db?sslmode=disable&host=" + refusing.host(),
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

	for _, p := range []Pool{Session, Audit, AdminRead} {
		c, err := connect(t, mustDB(t, pools, p))
		if err != nil {
			t.Fatalf("%s connect: %v", p, err)
		}
		_ = c.Close()
	}
	if got := rec.all(); len(got) != 0 {
		t.Fatalf("observations after healthy connects = %v, want none", got)
	}
	_, err = connect(t, mustDB(t, pools, SessionWrite))
	var ce *ConnectError
	if err == nil || !errors.As(err, &ce) || ce.Pool() != SessionWrite {
		t.Fatalf("session_write connect err = %v, want a session_write ConnectError", err)
	}
	if got := rec.all(); !slices.Equal(got, []observation{{SessionWrite, adminwrite.ReasonAuth}}) || refusing.accepts.Load() != 1 {
		t.Fatalf("observations = %v, dials = %d, want one {session_write auth}", got, refusing.accepts.Load())
	}
	if string(rec.all()[0].pool) != "session_write" {
		t.Fatalf("observer pool label = %q, want session_write", rec.all()[0].pool)
	}
}
