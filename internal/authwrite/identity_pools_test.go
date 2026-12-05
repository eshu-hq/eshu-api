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

// G5 L0b (eshu-hq/eshu-api#579): the identity_login and identity_write
// pools are the fifth and sixth closed pools, defined exactly as
// SessionWrite is.

// sixPoolEnv sets the first six DSNs (session through identity_write) on
// distinct logins.
func sixPoolEnv() map[string]string {
	env := fourPoolEnv()
	env[IdentityLoginDSNEnv] = dsnFor("l")
	env[IdentityWriteDSNEnv] = dsnFor("i")
	return env
}

// identityPool is one of the two G5 pools with its variables and the
// login suffix dsnFor gives it in sixPoolEnv.
type identityPool struct {
	pool    Pool
	dsnEnv  string
	maxEnv  string
	appName string
	login   string
}

// identityPools lists both G5 pools in the closed order.
var identityPools = []identityPool{
	{IdentityLogin, "ESHU_API_AUTH_IDENTITY_LOGIN_DSN", "ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS", "eshu-api-authlib-identity_login", "l"},
	{IdentityWrite, "ESHU_API_AUTH_IDENTITY_WRITE_DSN", "ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS", "eshu-api-authlib-identity_write", "i"},
}

// TestIdentityPoolsContract pins both new pools' names: pool value,
// environment variables, default ceiling, application_name, and their
// place after session_write in the closed order.
func TestIdentityPoolsContract(t *testing.T) {
	if IdentityLogin != "identity_login" || IdentityWrite != "identity_write" {
		t.Fatalf("pools = %q %q, want identity_login identity_write", IdentityLogin, IdentityWrite)
	}
	if DefaultIdentityLoginMaxConns != 2 || DefaultIdentityWriteMaxConns != 2 {
		t.Fatalf("defaults = %d %d, want 2 and 2", DefaultIdentityLoginMaxConns, DefaultIdentityWriteMaxConns)
	}
	for _, ip := range identityPools {
		p := ip.pool
		if !p.Valid() || p.DSNEnv() != ip.dsnEnv || p.MaxConnsEnv() != ip.maxEnv ||
			p.DefaultMaxConns() != 2 || p.AppName() != ip.appName {
			t.Fatalf("%s contract = %v %s %s %d %s", p, p.Valid(), p.DSNEnv(), p.MaxConnsEnv(), p.DefaultMaxConns(), p.AppName())
		}
	}
	if got := All(); !slices.Equal(got[4:6], []Pool{IdentityLogin, IdentityWrite}) || got[3] != SessionWrite {
		t.Fatalf("All = %v, want identity_login and identity_write after session_write", got)
	}
}

// TestIdentityPoolsConfigured pins the defaults with the first six set: both
// identity pools open at 2, and the per-replica demand on the primary
// line rises from 10 to 14, (4 + 2 + 2 + 2 + 2 + 2) x (1 + 1) = 28 on
// top of the 933 worst case.
func TestIdentityPoolsConfigured(t *testing.T) {
	cfg, err := LoadConfig(envMap(sixPoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Configured(); !slices.Equal(got, All()[:6]) || len(got) != 6 {
		t.Fatalf("Configured = %v, want the first six pools", got)
	}
	if got := cfg.Absent(); !slices.Equal(got, g6g7PoolNames()) {
		t.Fatalf("Absent = %v, want the six G6/G7 pools", got)
	}
	for _, ip := range identityPools {
		if cfg.MaxConns(ip.pool) != 2 {
			t.Fatalf("%s max = %d, want 2", ip.pool, cfg.MaxConns(ip.pool))
		}
	}
	if got := cfg.PerReplicaConns(); got != 14 {
		t.Fatalf("PerReplicaConns = %d, want 14", got)
	}
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 780 {
		t.Fatalf("primary line total = %d, want 780", got)
	}
}

// TestIdentityPoolsAbsent pins that an unset identity DSN leaves that
// pool absent, never refused, and adds nothing to the budget; each pool
// also loads alone.
func TestIdentityPoolsAbsent(t *testing.T) {
	cfg, err := LoadConfig(envMap(fourPoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Absent(); !slices.Equal(got, withG6G7(IdentityLogin, IdentityWrite)) {
		t.Fatalf("Absent = %v, want [identity_login identity_write admin_write provider_write provider_read provider_probe saml_login oauth_login]", got)
	}
	if cfg.MaxConns(IdentityLogin) != 0 || cfg.MaxConns(IdentityWrite) != 0 || cfg.PerReplicaConns() != 10 {
		t.Fatalf("identity max = %d/%d, per replica = %d, want 0/0 and 10",
			cfg.MaxConns(IdentityLogin), cfg.MaxConns(IdentityWrite), cfg.PerReplicaConns())
	}

	for i, ip := range identityPools {
		t.Run(string(ip.pool), func(t *testing.T) {
			env := sixPoolEnv()
			other := identityPools[1-i]
			delete(env, other.dsnEnv)
			cfg, err := LoadConfig(envMap(env))
			if err != nil {
				t.Fatalf("LoadConfig(without %s): %v", other.pool, err)
			}
			if got := cfg.Absent(); !slices.Equal(got, withG6G7(other.pool)) || cfg.PerReplicaConns() != 12 {
				t.Fatalf("Absent = %v, per replica = %d, want [%s] and the G6/G7 pools, and 12", got, cfg.PerReplicaConns(), other.pool)
			}
			only, err := LoadConfig(envMap(map[string]string{ip.dsnEnv: dsnFor(ip.login), ip.maxEnv: " 3 "}))
			if err != nil {
				t.Fatalf("LoadConfig(%s only): %v", ip.pool, err)
			}
			want := slices.DeleteFunc(All(), func(p Pool) bool { return p == ip.pool })
			if got := only.Absent(); !slices.Equal(got, want) || only.MaxConns(ip.pool) != 3 {
				t.Fatalf("Absent = %v, %s max = %d, want %v and 3", got, ip.pool, only.MaxConns(ip.pool), want)
			}
		})
	}
}

// TestIdentityPoolsRefusals pins the MAX_CONNS bounds (2..1000) and the
// identity and parse refusals on each new pool. Each error names the
// variable, or the pool for an identity clash.
func TestIdentityPoolsRefusals(t *testing.T) {
	for _, ip := range identityPools {
		dsn := dsnFor(ip.login)
		cases := []struct {
			name    string
			env     map[string]string
			wantEnv string
		}{
			{"max without dsn", map[string]string{ip.maxEnv: "3"}, ip.maxEnv},
			{"max not integer", map[string]string{ip.dsnEnv: dsn, ip.maxEnv: "lots"}, ip.maxEnv},
			{"max below floor", map[string]string{ip.dsnEnv: dsn, ip.maxEnv: "1"}, ip.maxEnv},
			{"max zero", map[string]string{ip.dsnEnv: dsn, ip.maxEnv: "0"}, ip.maxEnv},
			{"max above server", map[string]string{ip.dsnEnv: dsn, ip.maxEnv: "1001"}, ip.maxEnv},
			{"unparseable dsn", map[string]string{ip.dsnEnv: "postgres://u:p@h:notaport/db"}, ip.dsnEnv},
		}
		for _, other := range All() {
			if other != ip.pool {
				cases = append(cases, struct {
					name    string
					env     map[string]string
					wantEnv string
				}{"same login as " + string(other), map[string]string{other.DSNEnv(): dsnFor("same"), ip.dsnEnv: dsnFor("same")}, ""})
			}
		}
		for _, tc := range cases {
			t.Run(string(ip.pool)+"/"+tc.name, func(t *testing.T) {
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
				if tc.wantEnv == "" && !strings.Contains(err.Error(), string(ip.pool)) {
					t.Fatalf("error %q must name the %s pool", err, ip.pool)
				}
			})
		}
		// The bounds themselves pass: 2 and 1000 parse, and only the
		// budget can refuse 1000.
		for _, raw := range []string{"2", "1000"} {
			_, err := LoadConfig(envMap(map[string]string{ip.dsnEnv: dsn, ip.maxEnv: raw}))
			if err != nil && strings.Contains(err.Error(), ip.maxEnv) {
				t.Fatalf("%s MAX_CONNS %s is in bounds, got %v", ip.pool, raw, err)
			}
		}
	}
}

// TestIdentityPoolsCountAgainstTheShare drives the 124-per-replica
// primary-line share through the loader with both new pools: 114 + 2 +
// 2 + 2 + 2 + 2 = 124 passes (1000), and one more connection on either
// identity pool, 125, refuses (1002).
func TestIdentityPoolsCountAgainstTheShare(t *testing.T) {
	for _, ip := range identityPools {
		t.Run(string(ip.pool), func(t *testing.T) {
			env := sixPoolEnv()
			env[SessionMaxConnsEnv] = "114"
			if _, err := LoadConfig(envMap(env)); err != nil {
				t.Fatalf("124 must pass: %v", err)
			}
			env[ip.maxEnv] = "3"
			_, err := LoadConfig(envMap(env))
			if err == nil || !strings.Contains(err.Error(), "budget") {
				t.Fatalf("125 must refuse with a budget error, got %v", err)
			}
		})
	}
}

// TestConnectObserverSeesIdentityPoolFailures pins that the generic
// observer seam (eshu-hq/eshu-api#523) covers both new pools: a failed
// connect on each reaches the observer once, labeled with that pool,
// while the healthy pools report nothing.
func TestConnectObserverSeesIdentityPoolFailures(t *testing.T) {
	for _, ip := range identityPools {
		t.Run(string(ip.pool), func(t *testing.T) {
			refusing := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
			healthy := newFakePG(t, "f", "off", "off")
			env := map[string]string{}
			for _, p := range All() {
				host := healthy.host()
				if p == ip.pool {
					host = refusing.host()
				}
				env[p.DSNEnv()] = "postgres://u_obs_" + string(p) + ":pw@/db?sslmode=disable&host=" + host
			}
			cfg, err := LoadConfig(envMap(env))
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

			for _, p := range All() {
				if p == ip.pool {
					continue
				}
				c, err := connect(t, mustDB(t, pools, p))
				if err != nil {
					t.Fatalf("%s connect: %v", p, err)
				}
				_ = c.Close()
			}
			if got := rec.all(); len(got) != 0 {
				t.Fatalf("observations after healthy connects = %v, want none", got)
			}
			_, err = connect(t, mustDB(t, pools, ip.pool))
			var ce *ConnectError
			if err == nil || !errors.As(err, &ce) || ce.Pool() != ip.pool {
				t.Fatalf("%s connect err = %v, want a %s ConnectError", ip.pool, err, ip.pool)
			}
			if got := rec.all(); !slices.Equal(got, []observation{{ip.pool, adminwrite.ReasonAuth}}) || refusing.accepts.Load() != 1 {
				t.Fatalf("observations = %v, dials = %d, want one {%s auth}", got, refusing.accepts.Load(), ip.pool)
			}
			if string(rec.all()[0].pool) != string(ip.pool) {
				t.Fatalf("observer pool label = %q, want %s", rec.all()[0].pool, ip.pool)
			}
		})
	}
}
