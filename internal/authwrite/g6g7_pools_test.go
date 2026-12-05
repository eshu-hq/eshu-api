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

// G6/G7 L0b (eshu-hq/eshu-api#592): the admin_write, provider_write,
// provider_read, provider_probe, saml_login, and oauth_login pools are
// the seventh through twelfth closed pools, defined exactly as
// SessionWrite, IdentityLogin, and IdentityWrite are.

// g6g7Pool is one of the six G6/G7 pools with its variables, the pool
// label its L1 wave will register its series under, and the login suffix
// dsnFor gives it in twelvePoolEnv.
type g6g7Pool struct {
	pool    Pool
	dsnEnv  string
	maxEnv  string
	appName string
	label   string
	login   string
}

// g6g7Pools lists the six G6/G7 pools in the closed order.
var g6g7Pools = []g6g7Pool{
	{AdminWrite, "ESHU_API_AUTH_ADMIN_WRITE_DSN", "ESHU_API_AUTH_ADMIN_WRITE_MAX_CONNS", "eshu-api-authlib-admin_write", "auth_library_admin_write", "aw"},
	{ProviderWrite, "ESHU_API_AUTH_PROVIDER_WRITE_DSN", "ESHU_API_AUTH_PROVIDER_WRITE_MAX_CONNS", "eshu-api-authlib-provider_write", "auth_library_provider_write", "pw"},
	{ProviderRead, "ESHU_API_AUTH_PROVIDER_READ_DSN", "ESHU_API_AUTH_PROVIDER_READ_MAX_CONNS", "eshu-api-authlib-provider_read", "auth_library_provider_read", "pr"},
	{ProviderProbe, "ESHU_API_AUTH_PROVIDER_PROBE_DSN", "ESHU_API_AUTH_PROVIDER_PROBE_MAX_CONNS", "eshu-api-authlib-provider_probe", "auth_library_provider_probe", "pp"},
	{SAMLLogin, "ESHU_API_AUTH_SAML_LOGIN_DSN", "ESHU_API_AUTH_SAML_LOGIN_MAX_CONNS", "eshu-api-authlib-saml_login", "auth_library_saml_login", "sl"},
	{OAuthLogin, "ESHU_API_AUTH_OAUTH_LOGIN_DSN", "ESHU_API_AUTH_OAUTH_LOGIN_MAX_CONNS", "eshu-api-authlib-oauth_login", "auth_library_oauth_login", "ol"},
}

// g6g7PoolNames is the six G6/G7 pools in the closed order, for the
// Absent lists the earlier pools' tests pin.
func g6g7PoolNames() []Pool {
	out := make([]Pool, 0, len(g6g7Pools))
	for _, gp := range g6g7Pools {
		out = append(out, gp.pool)
	}
	return out
}

// withG6G7 returns pools followed by the six G6/G7 pools, the Absent list
// an earlier pool's test expects when none of the G6/G7 DSNs is set.
func withG6G7(pools ...Pool) []Pool { return append(pools, g6g7PoolNames()...) }

// twelvePoolEnv sets all twelve DSNs on distinct logins.
func twelvePoolEnv() map[string]string {
	env := sixPoolEnv()
	for _, gp := range g6g7Pools {
		env[gp.dsnEnv] = dsnFor(gp.login)
	}
	return env
}

// TestG6G7PoolsContract pins the six new pools' names: pool value,
// environment variables, default ceiling, application_name, and their
// place after identity_write in the closed order.
func TestG6G7PoolsContract(t *testing.T) {
	want := map[Pool]string{
		AdminWrite: "admin_write", ProviderWrite: "provider_write", ProviderRead: "provider_read",
		ProviderProbe: "provider_probe", SAMLLogin: "saml_login", OAuthLogin: "oauth_login",
	}
	for p, name := range want {
		if string(p) != name {
			t.Fatalf("pool = %q, want %q", p, name)
		}
	}
	defaults := []int{
		DefaultAdminWriteMaxConns, DefaultProviderWriteMaxConns, DefaultProviderReadMaxConns,
		DefaultProviderProbeMaxConns, DefaultSAMLLoginMaxConns, DefaultOAuthLoginMaxConns,
	}
	for i, d := range defaults {
		if d != 2 {
			t.Fatalf("%s default = %d, want 2", g6g7Pools[i].pool, d)
		}
	}
	for _, gp := range g6g7Pools {
		p := gp.pool
		if !p.Valid() || p.DSNEnv() != gp.dsnEnv || p.MaxConnsEnv() != gp.maxEnv ||
			p.DefaultMaxConns() != 2 || p.AppName() != gp.appName {
			t.Fatalf("%s contract = %v %s %s %d %s", p, p.Valid(), p.DSNEnv(), p.MaxConnsEnv(), p.DefaultMaxConns(), p.AppName())
		}
	}
	got := All()
	if len(got) != 12 || !slices.Equal(got[6:], g6g7PoolNames()) || got[5] != IdentityWrite {
		t.Fatalf("All = %v, want the six G6/G7 pools after identity_write, twelve in all", got)
	}
}

// TestG6G7PoolsConfigured pins the defaults with every pool set: the six
// new pools open at 2 each, and the per-replica demand on the primary
// line rises from 14 to 26, 26 x (1 + 1) = 52 on top of the 933 worst
// case.
func TestG6G7PoolsConfigured(t *testing.T) {
	cfg, err := LoadConfig(envMap(twelvePoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Configured(); !slices.Equal(got, All()) || len(got) != 12 {
		t.Fatalf("Configured = %v, want all twelve pools", got)
	}
	if len(cfg.Absent()) != 0 {
		t.Fatalf("Absent = %v, want none", cfg.Absent())
	}
	for _, gp := range g6g7Pools {
		if cfg.MaxConns(gp.pool) != 2 {
			t.Fatalf("%s max = %d, want 2", gp.pool, cfg.MaxConns(gp.pool))
		}
	}
	if got := cfg.PerReplicaConns(); got != 26 {
		t.Fatalf("PerReplicaConns = %d, want 26", got)
	}
	if got := poolbudget.PrimaryLine(cfg.PerReplicaConns()).Total(); got != 804 {
		t.Fatalf("primary line total = %d, want 804", got)
	}
}

// TestG6G7PoolsAbsent pins that an unset G6/G7 DSN leaves that pool
// absent, never refused, and adds nothing to the budget; each pool also
// loads alone.
func TestG6G7PoolsAbsent(t *testing.T) {
	cfg, err := LoadConfig(envMap(sixPoolEnv()))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if got := cfg.Absent(); !slices.Equal(got, g6g7PoolNames()) {
		t.Fatalf("Absent = %v, want the six G6/G7 pools", got)
	}
	if cfg.PerReplicaConns() != 14 {
		t.Fatalf("per replica = %d, want 14", cfg.PerReplicaConns())
	}
	for _, gp := range g6g7Pools {
		if cfg.MaxConns(gp.pool) != 0 {
			t.Fatalf("%s max = %d, want 0", gp.pool, cfg.MaxConns(gp.pool))
		}
	}

	for _, gp := range g6g7Pools {
		t.Run(string(gp.pool), func(t *testing.T) {
			env := twelvePoolEnv()
			delete(env, gp.dsnEnv)
			cfg, err := LoadConfig(envMap(env))
			if err != nil {
				t.Fatalf("LoadConfig(without %s): %v", gp.pool, err)
			}
			if got := cfg.Absent(); !slices.Equal(got, []Pool{gp.pool}) || cfg.PerReplicaConns() != 24 {
				t.Fatalf("Absent = %v, per replica = %d, want [%s] and 24", got, cfg.PerReplicaConns(), gp.pool)
			}
			only, err := LoadConfig(envMap(map[string]string{gp.dsnEnv: dsnFor(gp.login), gp.maxEnv: " 3 "}))
			if err != nil {
				t.Fatalf("LoadConfig(%s only): %v", gp.pool, err)
			}
			want := slices.DeleteFunc(All(), func(p Pool) bool { return p == gp.pool })
			if got := only.Absent(); !slices.Equal(got, want) || only.MaxConns(gp.pool) != 3 {
				t.Fatalf("Absent = %v, %s max = %d, want %v and 3", got, gp.pool, only.MaxConns(gp.pool), want)
			}
		})
	}
}

// TestG6G7PoolsRefusals pins the MAX_CONNS bounds (2..1000) and the
// identity and parse refusals on each new pool. Each error names the
// variable, or the pool for an identity clash.
func TestG6G7PoolsRefusals(t *testing.T) {
	type refusal struct {
		name    string
		env     map[string]string
		wantEnv string
	}
	for _, gp := range g6g7Pools {
		dsn := dsnFor(gp.login)
		cases := []refusal{
			{"max without dsn", map[string]string{gp.maxEnv: "3"}, gp.maxEnv},
			{"max not integer", map[string]string{gp.dsnEnv: dsn, gp.maxEnv: "lots"}, gp.maxEnv},
			{"max below floor", map[string]string{gp.dsnEnv: dsn, gp.maxEnv: "1"}, gp.maxEnv},
			{"max zero", map[string]string{gp.dsnEnv: dsn, gp.maxEnv: "0"}, gp.maxEnv},
			{"max above server", map[string]string{gp.dsnEnv: dsn, gp.maxEnv: "1001"}, gp.maxEnv},
			{"unparseable dsn", map[string]string{gp.dsnEnv: "postgres://u:p@h:notaport/db"}, gp.dsnEnv},
		}
		for _, other := range All() {
			if other != gp.pool {
				cases = append(cases, refusal{
					"same login as " + string(other),
					map[string]string{other.DSNEnv(): dsnFor("same"), gp.dsnEnv: dsnFor("same")},
					"",
				})
			}
		}
		for _, tc := range cases {
			t.Run(string(gp.pool)+"/"+tc.name, func(t *testing.T) {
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
				if tc.wantEnv == "" && !strings.Contains(err.Error(), string(gp.pool)) {
					t.Fatalf("error %q must name the %s pool", err, gp.pool)
				}
			})
		}
		// The bounds themselves pass: 2 and 1000 parse, and only the
		// budget can refuse 1000.
		for _, raw := range []string{"2", "1000"} {
			_, err := LoadConfig(envMap(map[string]string{gp.dsnEnv: dsn, gp.maxEnv: raw}))
			if err != nil && strings.Contains(err.Error(), gp.maxEnv) {
				t.Fatalf("%s MAX_CONNS %s is in bounds, got %v", gp.pool, raw, err)
			}
		}
	}
}

// TestG6G7PoolsCountAgainstTheShare drives the 124-per-replica
// primary-line share through the loader with all twelve pools: session 102
// plus eleven pools at 2 is 124 and passes (1000), and one more connection
// on any G6/G7 pool, 125, refuses (1002).
func TestG6G7PoolsCountAgainstTheShare(t *testing.T) {
	for _, gp := range g6g7Pools {
		t.Run(string(gp.pool), func(t *testing.T) {
			env := twelvePoolEnv()
			env[SessionMaxConnsEnv] = "102"
			if _, err := LoadConfig(envMap(env)); err != nil {
				t.Fatalf("124 must pass: %v", err)
			}
			env[gp.maxEnv] = "3"
			_, err := LoadConfig(envMap(env))
			if err == nil || !strings.Contains(err.Error(), "budget") {
				t.Fatalf("125 must refuse with a budget error, got %v", err)
			}
		})
	}
}

// TestConnectObserverSeesG6G7PoolFailures pins that the generic observer
// seam (eshu-hq/eshu-api#523) covers each new pool: a failed connect on
// it reaches the observer once, labeled with that pool, while the
// eleven healthy pools report nothing.
func TestConnectObserverSeesG6G7PoolFailures(t *testing.T) {
	for _, gp := range g6g7Pools {
		t.Run(string(gp.pool), func(t *testing.T) {
			refusing := newFakePG(t, "f", "off", "off", withAuthCode("28P01"))
			healthy := newFakePG(t, "f", "off", "off")
			env := map[string]string{}
			for _, p := range All() {
				host := healthy.host()
				if p == gp.pool {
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
				if p == gp.pool {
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
			_, err = connect(t, mustDB(t, pools, gp.pool))
			var ce *ConnectError
			if err == nil || !errors.As(err, &ce) || ce.Pool() != gp.pool {
				t.Fatalf("%s connect err = %v, want a %s ConnectError", gp.pool, err, gp.pool)
			}
			if got := rec.all(); !slices.Equal(got, []observation{{gp.pool, adminwrite.ReasonAuth}}) || refusing.accepts.Load() != 1 {
				t.Fatalf("observations = %v, dials = %d, want one {%s auth}", got, refusing.accepts.Load(), gp.pool)
			}
			// The L1 wave registers the pool's series as auth_library_<pool>.
			if label := "auth_library_" + string(rec.all()[0].pool); label != gp.label {
				t.Fatalf("observer pool label = %q, want %s", label, gp.label)
			}
		})
	}
}
