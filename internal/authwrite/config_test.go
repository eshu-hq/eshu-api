// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/poolbudget"
)

func dsnFor(tag string) string {
	return fmt.Sprintf("postgres://user_%s:pw_%s@127.0.0.1:5432/db_%s?sslmode=disable", tag, tag, tag)
}

// envMap returns a getenv backed by a fixed map.
func envMap(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestPoolContract(t *testing.T) {
	if got := All(); !slices.Equal(got, withG6G7(Session, Audit, AdminRead, SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("All = %v, want [session audit admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	All()[0] = "mutated"
	if All()[0] != Session {
		t.Fatal("All must return a copy")
	}
	cases := []struct {
		p             Pool
		dsn, max, app string
		defaultMax    int
	}{
		{Session, "ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_SESSION_MAX_CONNS", "eshu-api-authlib-session", 4},
		{Audit, "ESHU_API_AUTH_AUDIT_DSN", "ESHU_API_AUTH_AUDIT_MAX_CONNS", "eshu-api-authlib-audit", 2},
		{AdminRead, "ESHU_API_AUTH_ADMIN_READ_DSN", "ESHU_API_AUTH_ADMIN_READ_MAX_CONNS", "eshu-api-authlib-admin_read", 2},
		{SessionWrite, "ESHU_API_AUTH_SESSION_WRITE_DSN", "ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS", "eshu-api-authlib-session_write", 2},
		{IdentityLogin, "ESHU_API_AUTH_IDENTITY_LOGIN_DSN", "ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS", "eshu-api-authlib-identity_login", 2},
		{IdentityWrite, "ESHU_API_AUTH_IDENTITY_WRITE_DSN", "ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS", "eshu-api-authlib-identity_write", 2},
		{AdminWrite, "ESHU_API_AUTH_ADMIN_WRITE_DSN", "ESHU_API_AUTH_ADMIN_WRITE_MAX_CONNS", "eshu-api-authlib-admin_write", 2},
		{ProviderWrite, "ESHU_API_AUTH_PROVIDER_WRITE_DSN", "ESHU_API_AUTH_PROVIDER_WRITE_MAX_CONNS", "eshu-api-authlib-provider_write", 2},
		{ProviderRead, "ESHU_API_AUTH_PROVIDER_READ_DSN", "ESHU_API_AUTH_PROVIDER_READ_MAX_CONNS", "eshu-api-authlib-provider_read", 2},
		{ProviderProbe, "ESHU_API_AUTH_PROVIDER_PROBE_DSN", "ESHU_API_AUTH_PROVIDER_PROBE_MAX_CONNS", "eshu-api-authlib-provider_probe", 2},
		{SAMLLogin, "ESHU_API_AUTH_SAML_LOGIN_DSN", "ESHU_API_AUTH_SAML_LOGIN_MAX_CONNS", "eshu-api-authlib-saml_login", 2},
		{OAuthLogin, "ESHU_API_AUTH_OAUTH_LOGIN_DSN", "ESHU_API_AUTH_OAUTH_LOGIN_MAX_CONNS", "eshu-api-authlib-oauth_login", 2},
	}
	for _, tc := range cases {
		if !tc.p.Valid() || tc.p.DSNEnv() != tc.dsn || tc.p.MaxConnsEnv() != tc.max ||
			tc.p.AppName() != tc.app || tc.p.DefaultMaxConns() != tc.defaultMax {
			t.Errorf("%s: dsn=%q max=%q app=%q default=%d", tc.p, tc.p.DSNEnv(), tc.p.MaxConnsEnv(), tc.p.AppName(), tc.p.DefaultMaxConns())
		}
	}
	bad := Pool("nope")
	if bad.Valid() || bad.DSNEnv() != "" || bad.MaxConnsEnv() != "" || bad.AppName() != "" || bad.DefaultMaxConns() != 0 {
		t.Fatal("an unknown pool must have no contract")
	}
	if MinMaxConns != 2 {
		t.Fatalf("MinMaxConns = %d, want 2", MinMaxConns)
	}
}

func TestLoadConfigUnsetIsAbsentNotRefused(t *testing.T) {
	cfg, err := LoadConfig(envMap(nil))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if len(cfg.Configured()) != 0 || cfg.PerReplicaConns() != 0 {
		t.Fatalf("cfg = %v, want nothing configured", cfg)
	}
	if got := cfg.Absent(); !slices.Equal(got, All()) {
		t.Fatalf("Absent = %v, want [session audit admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	cfg.Absent()[0] = "mutated"
	if cfg.Absent()[0] != Session {
		t.Fatal("Absent must return a copy")
	}
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{SessionDSNEnv: dsnFor("s"), AuditDSNEnv: dsnFor("a")}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.MaxConns(Session) != 4 || cfg.MaxConns(Audit) != 2 || cfg.PerReplicaConns() != 6 {
		t.Fatalf("session=%d audit=%d total=%d, want 4, 2, 6", cfg.MaxConns(Session), cfg.MaxConns(Audit), cfg.PerReplicaConns())
	}
	if got := cfg.Configured(); len(got) != 2 || got[0] != Session || got[1] != Audit {
		t.Fatalf("Configured = %v", got)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(AdminRead, SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	// (4 + 2) x (1 + 1) = 12 on top of the 752 base (692 fleet + 60 headroom).
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 764 {
		t.Fatalf("primary line total = %d, want 764", got)
	}
}

func TestLoadConfigOnePoolAbsentAndOverride(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: " 3 "}))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(Session, AdminRead, SessionWrite, IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [session admin_read session_write identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(Audit) != 3 || cfg.MaxConns(Session) != 0 || cfg.MaxConns("nope") != 0 {
		t.Fatalf("MaxConns audit=%d session=%d", cfg.MaxConns(Audit), cfg.MaxConns(Session))
	}
}

func TestLoadConfigNilGetenvReadsProcessEnvironment(t *testing.T) {
	t.Setenv(SessionDSNEnv, dsnFor("proc"))
	t.Setenv(SessionMaxConnsEnv, "5")
	t.Setenv(AuditDSNEnv, "")
	t.Setenv(AuditMaxConnsEnv, "")
	cfg, err := LoadConfig(nil)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.MaxConns(Session) != 5 {
		t.Fatalf("MaxConns = %d, want 5", cfg.MaxConns(Session))
	}
}

func TestLoadConfigRefusals(t *testing.T) {
	cases := []struct {
		name    string
		env     map[string]string
		wantEnv string // env name the error must mention, if any
	}{
		{"session max without dsn", map[string]string{SessionMaxConnsEnv: "3"}, SessionMaxConnsEnv},
		{"audit max without dsn", map[string]string{AuditMaxConnsEnv: "3"}, AuditMaxConnsEnv},
		{"max not integer", map[string]string{SessionDSNEnv: dsnFor("a"), SessionMaxConnsEnv: "lots"}, SessionMaxConnsEnv},
		{"max below floor", map[string]string{SessionDSNEnv: dsnFor("a"), SessionMaxConnsEnv: "1"}, SessionMaxConnsEnv},
		{"max zero", map[string]string{AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "0"}, AuditMaxConnsEnv},
		{"max negative", map[string]string{AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "-3"}, AuditMaxConnsEnv},
		{"max overflows", map[string]string{SessionDSNEnv: dsnFor("a"), SessionMaxConnsEnv: "9223372036854775807"}, SessionMaxConnsEnv},
		{"max above server", map[string]string{SessionDSNEnv: dsnFor("a"), SessionMaxConnsEnv: "1001"}, SessionMaxConnsEnv},
		{"unparseable dsn", map[string]string{SessionDSNEnv: "postgres://u:p@h:notaport/db"}, SessionDSNEnv},
		{"unparseable audit dsn", map[string]string{AuditDSNEnv: "postgres://u:p@h:notaport/db"}, AuditDSNEnv},
		{"same login", map[string]string{SessionDSNEnv: dsnFor("same"), AuditDSNEnv: dsnFor("same")}, ""},
		{"same login different db", map[string]string{
			SessionDSNEnv: "postgres://shared:p1@h1/db1", AuditDSNEnv: "postgres://shared:p2@h2/db2",
		}, ""},
		{"budget overflow", map[string]string{SessionDSNEnv: dsnFor("s"), SessionMaxConnsEnv: "123", AuditDSNEnv: dsnFor("a")}, ""},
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
		})
	}
}

// TestLoadConfigBudgetEdges drives the live primary line through the
// loader: 122 + 2 = 124 per replica passes (1000), 123 + 2 = 125 refuses (1002).
func TestLoadConfigBudgetEdges(t *testing.T) {
	env := map[string]string{SessionDSNEnv: dsnFor("s"), SessionMaxConnsEnv: "122", AuditDSNEnv: dsnFor("a")}
	if _, err := LoadConfig(envMap(env)); err != nil {
		t.Fatalf("124 must pass: %v", err)
	}
	env[SessionMaxConnsEnv] = "123"
	_, err := LoadConfig(envMap(env))
	if err == nil || !strings.Contains(err.Error(), "budget") {
		t.Fatalf("125 must refuse with a budget error, got %v", err)
	}
}

// TestLoginIdentityIncludesRole proves the role runtime parameter
// separates two logins that share a user.
func TestLoginIdentityIncludesRole(t *testing.T) {
	env := map[string]string{
		SessionDSNEnv: "postgres://shared:p@h/db?role=role_a",
		AuditDSNEnv:   "postgres://shared:p@h/db?role=role_b",
	}
	if _, err := LoadConfig(envMap(env)); err != nil {
		t.Fatalf("distinct roles must pass: %v", err)
	}
	env[AuditDSNEnv] = "postgres://shared:p@h/db?role=role_a"
	if _, err := LoadConfig(envMap(env)); err == nil {
		t.Fatal("same user and role must refuse")
	}
}

// TestPerReplicaConnsNeverWraps builds a config directly so the sum is
// proven overflow-safe independent of the per-pool cap (#518).
func TestPerReplicaConnsNeverWraps(t *testing.T) {
	var cfg Config
	cfg.entries = append(cfg.entries,
		poolConfig{pool: Session, maxConns: math.MaxInt},
		poolConfig{pool: Audit, maxConns: math.MaxInt},
	)
	got := cfg.PerReplicaConns()
	if got <= 0 {
		t.Fatalf("PerReplicaConns = %d, wrapped negative", got)
	}
	if err := poolbudget.PrimaryLine(got).Validate(); err == nil {
		t.Fatal("a saturated demand must refuse")
	}
}
