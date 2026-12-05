// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestAuditPoolEnvNames(t *testing.T) {
	if AuditDSNEnv != "ESHU_API_ADMIN_WRITE_AUDIT_DSN" || AuditMaxConnsEnv != "ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS" {
		t.Fatalf("audit env names = %s, %s", AuditDSNEnv, AuditMaxConnsEnv)
	}
	if DefaultAuditMaxConns != 2 {
		t.Fatalf("DefaultAuditMaxConns = %d, want 2", DefaultAuditMaxConns)
	}
}

// TestLoadConfigAuditReadsOnlyWithOptionAndEnabledOp pins the dark default:
// the audit variables are read only with WithAuditPool and at least one
// enabled operation.
func TestLoadConfigAuditReadsOnlyWithOptionAndEnabledOp(t *testing.T) {
	env := map[string]string{AuditDSNEnv: dsnFor("audit"), Replay.DSNEnv(): dsnFor("r")}
	for name, tc := range map[string]struct {
		enabled  []Operation
		opts     []LoadOption
		wantRead bool
	}{
		"no option":              {[]Operation{Replay}, nil, false},
		"option, no enabled op":  {nil, []LoadOption{WithAuditPool()}, false},
		"option and enabled op":  {[]Operation{Replay}, []LoadOption{WithAuditPool()}, true},
		"nil option is ignored":  {[]Operation{Replay}, []LoadOption{nil}, false},
		"option twice reads one": {[]Operation{Replay}, []LoadOption{WithAuditPool(), WithAuditPool()}, true},
	} {
		t.Run(name, func(t *testing.T) {
			var read []string
			cfg, err := LoadConfig(func(k string) string { read = append(read, k); return env[k] }, tc.enabled, tc.opts...)
			if err != nil {
				t.Fatalf("LoadConfig: %v", err)
			}
			readAudit := false
			for _, k := range read {
				if strings.Contains(k, "_AUDIT_") {
					readAudit = true
				}
			}
			if readAudit != tc.wantRead || cfg.AuditConfigured() != tc.wantRead {
				t.Fatalf("read audit = %v, configured = %v, want %v (reads %v)", readAudit, cfg.AuditConfigured(), tc.wantRead, read)
			}
		})
	}
}

func TestLoadConfigAuditAbsentIsNotAnError(t *testing.T) {
	cfg, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsnFor("r")}), []Operation{Replay}, WithAuditPool())
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.AuditConfigured() || cfg.AuditMaxConns() != 0 {
		t.Fatalf("audit configured = %v max = %d, want absent", cfg.AuditConfigured(), cfg.AuditMaxConns())
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	if _, ok := pools.AuditDB(); ok {
		t.Fatal("an absent audit DSN must open no audit pool")
	}
}

func TestLoadConfigAuditDefaultsAndBudget(t *testing.T) {
	env := map[string]string{AuditDSNEnv: dsnFor("audit"), Replay.DSNEnv(): dsnFor("r"), Replay.MaxConnsEnv(): "3"}
	cfg, err := LoadConfig(envMap(env), []Operation{Replay}, WithAuditPool())
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !cfg.AuditConfigured() || cfg.AuditMaxConns() != DefaultAuditMaxConns {
		t.Fatalf("audit = %v max %d", cfg.AuditConfigured(), cfg.AuditMaxConns())
	}
	if got := cfg.PerReplicaConns(); got != 3+DefaultAuditMaxConns {
		t.Fatalf("PerReplicaConns = %d, want the op and the audit pool summed", got)
	}
	env[AuditMaxConnsEnv] = " 4 "
	cfg, err = LoadConfig(envMap(env), []Operation{Replay}, WithAuditPool())
	if err != nil || cfg.AuditMaxConns() != 4 || cfg.PerReplicaConns() != 7 {
		t.Fatalf("audit max = %d per replica = %d err = %v", cfg.AuditMaxConns(), cfg.PerReplicaConns(), err)
	}
}

func TestLoadConfigAuditRefusals(t *testing.T) {
	cases := map[string]struct {
		env     map[string]string
		wantEnv string
	}{
		"max without dsn":  {map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditMaxConnsEnv: "2"}, AuditMaxConnsEnv},
		"max not integer":  {map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "lots"}, AuditMaxConnsEnv},
		"max below floor":  {map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "1"}, AuditMaxConnsEnv},
		"unparseable dsn":  {map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: "postgres://u:p@h:notaport/db"}, AuditDSNEnv},
		"same login as op": {map[string]string{Replay.DSNEnv(): dsnFor("same"), AuditDSNEnv: dsnFor("same")}, ""},
		"budget overrun": {map[string]string{
			Replay.DSNEnv(): dsnFor("r"), Replay.MaxConnsEnv(): "120", AuditDSNEnv: dsnFor("a"), AuditMaxConnsEnv: "10",
		}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := LoadConfig(envMap(tc.env), []Operation{Replay}, WithAuditPool())
			if err == nil {
				t.Fatal("want an error")
			}
			if tc.wantEnv != "" && !strings.Contains(err.Error(), tc.wantEnv) {
				t.Fatalf("error %q must name %s", err, tc.wantEnv)
			}
		})
	}
	// Positive control for the identity check: distinct logins pass.
	if _, err := LoadConfig(envMap(map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: dsnFor("a")}), []Operation{Replay}, WithAuditPool()); err != nil {
		t.Fatalf("distinct logins must pass: %v", err)
	}
}

// TestAuditLoaderErrorsNeverEchoValues extends the loader redaction proof
// to the audit variables.
func TestAuditLoaderErrorsNeverEchoValues(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"bad max":      {Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: sentinelDSN(), AuditMaxConnsEnv: sentMax},
		"max without":  {Replay.DSNEnv(): dsnFor("r"), AuditMaxConnsEnv: sentMax},
		"bad dsn":      {Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: "postgres://" + sentUser + ":" + sentPass + "@" + sentHost + ":" + sentPort + "x/" + sentDB},
		"dup identity": {Replay.DSNEnv(): sentinelDSN(), AuditDSNEnv: sentinelDSN()},
	} {
		_, err := LoadConfig(envMap(env), []Operation{Replay}, WithAuditPool())
		if err == nil {
			t.Errorf("%s: want an error", name)
			continue
		}
		assertClean(t, name, err.Error())
	}
}

func TestAuditPoolOpensLazilyAndRendersClean(t *testing.T) {
	env := map[string]string{Replay.DSNEnv(): dsnFor("r"), AuditDSNEnv: sentinelDSN(), AuditMaxConnsEnv: "3"}
	cfg, err := LoadConfig(envMap(env), []Operation{Replay}, WithAuditPool())
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		got := fmt.Sprintf(verb, cfg)
		assertClean(t, "config "+verb, got)
		if !strings.Contains(got, "audit") {
			t.Errorf("config %s lost the audit pool: %s", verb, got)
		}
	}
	pools, err := Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = pools.Close() }()
	db, ok := pools.AuditDB()
	if !ok || db.Stats().MaxOpenConnections != 3 {
		t.Fatalf("audit pool ok=%v stats=%+v", ok, db.Stats())
	}
	if got, want := pools.String(), "adminwrite.Pools{replay:max_conns=2 audit:max_conns=3}"; got != want {
		t.Fatalf("String = %q, want %q", got, want)
	}
	raw, err := json.Marshal(pools)
	if err != nil || !strings.Contains(string(raw), `"audit":{"max_conns":3}`) {
		t.Fatalf("json = %s (%v)", raw, err)
	}
	assertClean(t, "json", string(raw))
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("pools", "v", pools, "cfg", cfg)
	assertClean(t, "slog", buf.String())
	if !strings.Contains(buf.String(), `"audit":{"max_conns":3}`) {
		t.Fatalf("slog lost the audit pool: %s", buf.String())
	}

	// The audit connect error is redacted and names the audit pool.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err = db.Conn(ctx)
	if err == nil {
		t.Fatal("an unresolvable host must fail")
	}
	assertClean(t, "audit connect error", err.Error())
	if want := "adminwrite: audit writer connect failed (reason="; !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("connect error = %q", err)
	}
	if err := pools.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestPoolsWithoutAuditKeepShape(t *testing.T) {
	var p Pools
	if _, ok := p.AuditDB(); ok {
		t.Fatal("zero Pools must hold no audit pool")
	}
}
