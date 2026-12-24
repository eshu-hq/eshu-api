// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
)

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func dsnFor(user string) string {
	return "postgres://" + user + ":secretpw@db.invalid:5432/core?sslmode=disable"
}

func TestRoleSurface(t *testing.T) {
	t.Parallel()
	if got := AllRoles(); len(got) != 4 || got[0] != Read || got[1] != AuthWrite || got[2] != AdminWrite || got[3] != AuditWrite {
		t.Fatalf("AllRoles = %v", got)
	}
	mut := AllRoles()
	mut[0] = "x"
	if AllRoles()[0] != Read {
		t.Fatal("AllRoles must return a copy")
	}
	cases := []struct {
		role                      Role
		dsn, max, label, app, str string
		def, min                  int
	}{
		{Read, ReadDSNEnv, ReadMaxConnsEnv, "pg_read", "eshu-api-read", "read", 12, 4},
		{AuthWrite, AuthWriteDSNEnv, AuthWriteMaxConnsEnv, "pg_auth_write", "eshu-api-auth-write", "auth_write", 6, 2},
		{AdminWrite, AdminWriteDSNEnv, AdminWriteMaxConnsEnv, "pg_admin_write", "eshu-api-admin-write", "admin_write", 4, 2},
		{AuditWrite, AuditWriteDSNEnv, AuditWriteMaxConnsEnv, "pg_audit_write", "eshu-api-audit-write", "audit_write", 2, 2},
	}
	for _, tc := range cases {
		if !tc.role.Valid() || tc.role.DSNEnv() != tc.dsn || tc.role.MaxConnsEnv() != tc.max ||
			tc.role.PoolLabel() != tc.label || tc.role.AppName() != tc.app || tc.role.String() != tc.str ||
			tc.role.DefaultMaxConns() != tc.def || tc.role.MinMaxConns() != tc.min {
			t.Errorf("role %s surface = %q %q %q %q %d %d", tc.role, tc.role.DSNEnv(), tc.role.MaxConnsEnv(), tc.role.PoolLabel(), tc.role.AppName(), tc.role.DefaultMaxConns(), tc.role.MinMaxConns())
		}
	}
	bad := Role("nope")
	if bad.Valid() || bad.DSNEnv() != "" || bad.MaxConnsEnv() != "" || bad.PoolLabel() != "" || bad.AppName() != "" ||
		bad.DefaultMaxConns() != 0 || bad.MinMaxConns() != 0 || bad.String() != "nope" {
		t.Errorf("invalid role must zero every accessor: %q %q %q %q", bad.DSNEnv(), bad.MaxConnsEnv(), bad.PoolLabel(), bad.AppName())
	}
	if DefaultReadMaxConns+DefaultAuthWriteMaxConns+DefaultAdminWriteMaxConns != 22 ||
		DefaultReadMaxConns+DefaultAuthWriteMaxConns+DefaultAdminWriteMaxConns+DefaultAuditWriteMaxConns != 24 {
		t.Fatal("defaults must sum to 22, or 24 with audit")
	}
	// Env constant literals are the operator contract.
	if ReadDSNEnv != "ESHU_API_READ_DSN" || ReadMaxConnsEnv != "ESHU_API_READ_MAX_CONNS" ||
		AuthWriteDSNEnv != "ESHU_API_AUTH_WRITE_DSN" || AuthWriteMaxConnsEnv != "ESHU_API_AUTH_WRITE_MAX_CONNS" ||
		AdminWriteDSNEnv != "ESHU_API_ADMIN_WRITE_DSN" || AdminWriteMaxConnsEnv != "ESHU_API_ADMIN_WRITE_MAX_CONNS" ||
		AuditWriteDSNEnv != "ESHU_API_AUDIT_WRITE_DSN" || AuditWriteMaxConnsEnv != "ESHU_API_AUDIT_WRITE_MAX_CONNS" {
		t.Fatal("env constants drifted")
	}
}

func TestLoadConfigEmptyAndDefaults(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(nil))
	if err != nil || len(cfg.Configured()) != 0 || cfg.PerReplicaConns() != 0 || cfg.Has(Read) || cfg.MaxConns(Read) != 0 {
		t.Fatalf("empty LoadConfig = (%v, %v)", cfg, err)
	}
	cfg, err = LoadConfig(nil) // process env; new vars are unset in the test env
	if err != nil {
		t.Fatalf("nil getenv: %v", err)
	}
	_ = cfg
	full := map[string]string{
		ReadDSNEnv: dsnFor("eshu_api_read"), AuthWriteDSNEnv: dsnFor("eshu_api_auth_write"),
		AdminWriteDSNEnv: dsnFor("eshu_api_admin_write"), AuditWriteDSNEnv: dsnFor("eshu_api_audit_write"),
	}
	cfg, err = LoadConfig(envOf(full))
	if err != nil {
		t.Fatalf("full LoadConfig: %v", err)
	}
	if got := cfg.Configured(); len(got) != 4 || got[0] != Read || got[3] != AuditWrite {
		t.Fatalf("Configured = %v", got)
	}
	if cfg.PerReplicaConns() != 24 || cfg.MaxConns(Read) != 12 || cfg.MaxConns(AuthWrite) != 6 ||
		cfg.MaxConns(AdminWrite) != 4 || cfg.MaxConns(AuditWrite) != 2 || !cfg.Has(AdminWrite) {
		t.Fatalf("defaults: per-replica %d maxes %d/%d/%d/%d", cfg.PerReplicaConns(), cfg.MaxConns(Read), cfg.MaxConns(AuthWrite), cfg.MaxConns(AdminWrite), cfg.MaxConns(AuditWrite))
	}
	// Whitespace-only DSN counts as unset; whitespace ceiling with it too.
	cfg, err = LoadConfig(envOf(map[string]string{ReadDSNEnv: "  ", ReadMaxConnsEnv: " "}))
	if err != nil || len(cfg.Configured()) != 0 {
		t.Fatalf("whitespace-only = (%v, %v)", cfg, err)
	}
}

func TestLoadConfigCeilings(t *testing.T) {
	t.Parallel()
	ok := map[string]string{
		ReadDSNEnv: dsnFor("r"), ReadMaxConnsEnv: " 4 ",
		AuthWriteDSNEnv: dsnFor("a"), AuthWriteMaxConnsEnv: "2",
	}
	cfg, err := LoadConfig(envOf(ok))
	if err != nil || cfg.MaxConns(Read) != 4 || cfg.MaxConns(AuthWrite) != 2 || cfg.PerReplicaConns() != 6 {
		t.Fatalf("explicit minima = (%v, %v)", cfg, err)
	}
	for name, env := range map[string]map[string]string{
		"ceiling without dsn":   {ReadMaxConnsEnv: "12"},
		"read below min":        {ReadDSNEnv: dsnFor("r"), ReadMaxConnsEnv: "3"},
		"write below min":       {AuthWriteDSNEnv: dsnFor("a"), AuthWriteMaxConnsEnv: "1"},
		"over share":            {ReadDSNEnv: dsnFor("r"), ReadMaxConnsEnv: "125"},
		"not an integer":        {ReadDSNEnv: dsnFor("r"), ReadMaxConnsEnv: "many"},
		"negative":              {AdminWriteDSNEnv: dsnFor("w"), AdminWriteMaxConnsEnv: "-2"},
		"unparseable dsn":       {ReadDSNEnv: "postgres://%zz"},
		"audit ceiling no dsn":  {AuditWriteMaxConnsEnv: "2"},
		"shared identity read":  {ReadDSNEnv: dsnFor("same"), AuthWriteDSNEnv: dsnFor("same")},
		"shared identity audit": {AuthWriteDSNEnv: dsnFor("same"), AuditWriteDSNEnv: dsnFor("same")},
		"shared identity admin": {AdminWriteDSNEnv: dsnFor("same"), AuditWriteDSNEnv: dsnFor("same")},
		"shared identity ROLE case": {
			ReadDSNEnv:      "postgres://u:secretpw@db.invalid/core?sslmode=disable&ROLE=sharedrole",
			AuthWriteDSNEnv: "postgres://u:secretpw@db.invalid/core?sslmode=disable&role=sharedrole",
		},
		"shared identity user vs role=user": {
			ReadDSNEnv:      "postgres://sameuser:secretpw@db.invalid/core?sslmode=disable",
			AuthWriteDSNEnv: "postgres://sameuser:secretpw@db.invalid/core?sslmode=disable&role=sameuser",
		},
		"shared identity empty role": {
			ReadDSNEnv:      "postgres://sameuser:secretpw@db.invalid/core?sslmode=disable&role=",
			AuthWriteDSNEnv: "postgres://sameuser:secretpw@db.invalid/core?sslmode=disable",
		},
		"shared identity user case": {
			ReadDSNEnv:      dsnFor("eshu_api_read"),
			AuthWriteDSNEnv: dsnFor("ESHU_API_READ"),
		},
		"shared identity role value case": {
			ReadDSNEnv:      "postgres://u:secretpw@db.invalid/core?sslmode=disable&role=SharedRole",
			AuthWriteDSNEnv: "postgres://u:secretpw@db.invalid/core?sslmode=disable&role=sharedrole",
		},
		"shared identity user vs role value case": {
			ReadDSNEnv:      dsnFor("SharedUser"),
			AuthWriteDSNEnv: "postgres://other:secretpw@db.invalid/core?sslmode=disable&role=shareduser",
		},
		"budget overflow": {
			ReadDSNEnv: dsnFor("r"), ReadMaxConnsEnv: "124",
			AuthWriteDSNEnv: dsnFor("a"), AuthWriteMaxConnsEnv: "124",
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := LoadConfig(envOf(env))
			if err == nil {
				t.Fatal("must refuse")
			}
			for _, leak := range []string{"secretpw", "db.invalid", "postgres://", "%zz", "many"} {
				if strings.Contains(err.Error(), leak) {
					t.Errorf("error %q leaks %q", err, leak)
				}
			}
		})
	}
	// Same user under a different SET ROLE target is a different identity.
	cfg, err = LoadConfig(envOf(map[string]string{
		ReadDSNEnv:      "postgres://shared:secretpw@db.invalid/core?sslmode=disable",
		AuthWriteDSNEnv: "postgres://shared:secretpw@db.invalid/core?sslmode=disable&role=eshu_api_auth_write",
	}))
	if err != nil || !cfg.Has(Read) || !cfg.Has(AuthWrite) {
		t.Fatalf("role-distinct identity = (%v, %v)", cfg, err)
	}
	// Distinct SET ROLE targets on one login user stay distinct,
	// including under a differently cased ROLE key.
	cfg, err = LoadConfig(envOf(map[string]string{
		ReadDSNEnv:      "postgres://shared:secretpw@db.invalid/core?sslmode=disable&ROLE=role_a",
		AuthWriteDSNEnv: "postgres://shared:secretpw@db.invalid/core?sslmode=disable&role=role_b",
	}))
	if err != nil || !cfg.Has(Read) || !cfg.Has(AuthWrite) {
		t.Fatalf("distinct effective roles = (%v, %v)", cfg, err)
	}
}

func TestConfigRedaction(t *testing.T) {
	t.Parallel()
	cfg, err := LoadConfig(envOf(map[string]string{
		ReadDSNEnv: dsnFor("eshu_api_read"), AuthWriteDSNEnv: dsnFor("eshu_api_auth_write"),
	}))
	if err != nil {
		t.Fatal(err)
	}
	renders := []string{cfg.String(), cfg.GoString(), fmt.Sprintf("%v %#v %s", cfg, cfg, cfg)}
	js, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	renders = append(renders, string(js))
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("cfg", "cfg", cfg)
	renders = append(renders, buf.String())
	e := cfg.entry(Read)
	renders = append(renders, e.String(), e.GoString())
	ej, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	renders = append(renders, string(ej))
	buf.Reset()
	slog.New(slog.NewTextHandler(&buf, nil)).Info("e", "e", *e)
	renders = append(renders, buf.String())
	for _, r := range renders {
		for _, leak := range []string{"secretpw", "db.invalid", "postgres://", "eshu_api_read", "eshu_api_auth_write"} {
			if strings.Contains(r, leak) {
				t.Errorf("render %q leaks %q", r, leak)
			}
		}
	}
	if !strings.Contains(string(js), `"per_replica_conns":18`) || !strings.Contains(cfg.String(), "per_replica_conns=18") {
		t.Errorf("renders must still carry shape: %s / %s", js, cfg.String())
	}
	empty, err := LoadConfig(envOf(nil))
	if err != nil {
		t.Fatal(err)
	}
	js, err = json.Marshal(empty)
	if err != nil || !strings.Contains(string(js), `"configured":[]`) {
		t.Errorf("empty JSON = %s, %v", js, err)
	}
}
