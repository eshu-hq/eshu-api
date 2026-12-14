// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authread"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// eshu-hq/eshu-api#860 item 3: the flag-ON boot hands the providers lane
// the login-runtime posture G7a and G7b actually serve, so the pre-auth
// listing never offers a SAML or GitHub button with no live handler.

// TestAuthGitHubLoginLive pins the satellite's reading of the GitHub
// activation variables against core newCoreGitHubLoginHandler: a set
// ESHU_AUTH_GITHUB_ENABLED decides (false wins over a config file), and
// unset defers to a non-blank ESHU_AUTH_GITHUB_CONFIG_FILE.
func TestAuthGitHubLoginLive(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, enabled, file string
		want                bool
	}{
		{name: "both unset"},
		{name: "enabled true", enabled: "true", want: true},
		{name: "enabled 1 trimmed", enabled: " 1 ", want: true},
		{name: "config file only", file: "/etc/eshu/github.json", want: true},
		{name: "blank config file", file: "   "},
		{name: "enabled false overrides config file", enabled: "false", file: "/etc/eshu/github.json"},
		{name: "blank enabled defers to config file", enabled: "  ", file: "/etc/eshu/github.json", want: true},
		{name: "unparsable enabled fails closed", enabled: "banana", file: "/etc/eshu/github.json"},
	} {
		env := map[string]string{"ESHU_AUTH_GITHUB_ENABLED": tc.enabled, "ESHU_AUTH_GITHUB_CONFIG_FILE": tc.file}
		if got := authGitHubLoginLive(func(key string) string { return env[key] }); got != tc.want {
			t.Errorf("%s: authGitHubLoginLive = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// loginRuntimeTestPools opens lazy G2 pools plus the selected login pools.
func loginRuntimeTestPools(t *testing.T, samlLogin, oauthLogin bool) *authwrite.Pools {
	t.Helper()
	vars := map[string]string{authwrite.SessionDSNEnv: g2SessionTestDSN, authwrite.AuditDSNEnv: g2AuditTestDSN}
	if samlLogin {
		vars[authwrite.SAMLLoginDSNEnv] = g7aSAMLLoginTestDSN
	}
	if oauthLogin {
		vars[authwrite.OAuthLoginDSNEnv] = g7bOAuthTestDSN
	}
	cfg, err := authwrite.LoadConfig(bootEnv(vars))
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	pools, err := authwrite.Open(cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = pools.Close() })
	return pools
}

// TestAuthProviderLoginRuntimeFollowsMountedRuntime pins the posture per
// boot: SAML is eligible only with G7a mounted and the SAML environment
// live, GitHub only with G7b mounted and the GitHub environment live, and
// the wiring info line names the eligible kinds.
func TestAuthProviderLoginRuntimeFollowsMountedRuntime(t *testing.T) {
	for _, tc := range []struct {
		name            string
		samlLogin       bool
		oauthLogin      bool
		extra           map[string]string
		want            authread.LoginRuntime
		wantLogKindsVal string
	}{
		{name: "neither login wave mounted", want: authread.LoginRuntime{}, wantLogKindsVal: "external_oidc"},
		{name: "G7a mounted, SAML environment off", samlLogin: true, want: authread.LoginRuntime{}, wantLogKindsVal: "external_oidc"},
		{
			name: "G7a mounted, SAML enabled", samlLogin: true,
			extra: map[string]string{authSAMLEnabledEnv: "true"},
			want:  authread.LoginRuntime{SAML: true}, wantLogKindsVal: "external_oidc,external_saml",
		},
		{name: "G7b mounted, GitHub environment off", oauthLogin: true, want: authread.LoginRuntime{}, wantLogKindsVal: "external_oidc"},
		{
			name: "G7b mounted, GitHub enabled", oauthLogin: true,
			extra: map[string]string{"ESHU_AUTH_GITHUB_ENABLED": "true"},
			want:  authread.LoginRuntime{GitHub: true}, wantLogKindsVal: "external_oidc,external_github",
		},
		{
			name: "G7b mounted, GitHub disabled over a config file", oauthLogin: true,
			extra: map[string]string{"ESHU_AUTH_GITHUB_ENABLED": "false", "ESHU_AUTH_GITHUB_CONFIG_FILE": "/etc/eshu/github.json"},
			want:  authread.LoginRuntime{}, wantLogKindsVal: "external_oidc",
		},
		{
			name: "both mounted and live", samlLogin: true, oauthLogin: true,
			extra: map[string]string{authSAMLEnabledEnv: "true", "ESHU_AUTH_GITHUB_ENABLED": "true"},
			want:  authread.LoginRuntime{SAML: true, GitHub: true}, wantLogKindsVal: "external_oidc,external_saml,external_github",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := g2BootEnv(t, tc.extra)
			_, lib, logs, err := g2Apply(t, vars, loginRuntimeTestPools(t, tc.samlLogin, tc.oauthLogin))
			if err != nil {
				t.Fatalf("applyAuthComputeWith() = %v", err)
			}
			if got := authProviderLoginRuntime(lib, bootEnv(vars)); got != tc.want {
				t.Fatalf("authProviderLoginRuntime = %+v, want %+v", got, tc.want)
			}
			if want := `"auth_providers_login_kinds":"` + tc.wantLogKindsVal + `"`; !strings.Contains(logs, want) {
				t.Errorf("boot log lacks %s: %s", want, logs)
			}
		})
	}
	if got := authProviderLoginRuntime(nil, bootEnv(nil)); got != (authread.LoginRuntime{}) {
		t.Fatalf("authProviderLoginRuntime(nil) = %+v, want no SAML or GitHub", got)
	}
}

// kindsBootRow is one canned identity_provider_configs row, in the
// listing's provider_kind, provider_config_id order.
type kindsBootRow struct{ id, kind string }

var kindsBootDataset = []kindsBootRow{
	{"gh-1", "external_github"},
	{"oidc-1", "external_oidc"},
	{"oidc-2", "external_oidc"},
	{"oidc-3", "external_oidc"},
	{"saml-1", "external_saml"},
}

// kindsBootPool answers the listing by applying the bound kinds, OFFSET,
// and LIMIT to kindsBootDataset, the way Postgres evaluates the query; it
// answers the require_sso policy read with no row (require_sso=false).
type kindsBootPool struct{}

func (kindsBootPool) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	if strings.Contains(sql, "identity_sign_in_policies") {
		return &kindsBootRows{}, nil
	}
	if len(args) != 4 {
		return nil, errors.New("listing ran without the kind restriction")
	}
	kinds, _ := args[3].([]string)
	var eligible []kindsBootRow
	for _, row := range kindsBootDataset {
		if slices.Contains(kinds, row.kind) {
			eligible = append(eligible, row)
		}
	}
	limit, offset := args[1].(int), args[2].(int)
	rows := &kindsBootRows{}
	for i := offset; i < len(eligible) && i < offset+limit; i++ {
		rows.rows = append(rows.rows, eligible[i])
	}
	return rows, nil
}

func (kindsBootPool) Close() {}

// kindsBootRows is the pgx.Rows cursor over the canned page.
type kindsBootRows struct {
	rows []kindsBootRow
	pos  int
}

func (r *kindsBootRows) Next() bool {
	if r.pos < len(r.rows) {
		r.pos++
		return true
	}
	return false
}

func (r *kindsBootRows) Scan(dest ...any) error {
	if len(dest) != 4 {
		return errors.New("kindsBootRows wants the four listing columns")
	}
	row := r.rows[r.pos-1]
	for i, value := range []string{row.id, row.kind, "", ""} {
		col, ok := dest[i].(*string)
		if !ok {
			return errors.New("kindsBootRows wants *string columns")
		}
		*col = value
	}
	return nil
}

func (r *kindsBootRows) Err() error                                   { return nil }
func (r *kindsBootRows) Close()                                       {}
func (r *kindsBootRows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *kindsBootRows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *kindsBootRows) Values() ([]any, error)                       { return nil, nil }
func (r *kindsBootRows) RawValues() [][]byte                          { return nil }
func (r *kindsBootRows) Conn() *pgx.Conn                              { return nil }
func (r *kindsBootRows) TypeMap() *pgtype.Map                         { return nil }

// providersPage is the slice of the providers 200 body the test reads.
type providersPage struct {
	Providers []struct {
		ProviderConfigID string `json:"provider_config_id"`
	} `json:"providers"`
	Count      int  `json:"count"`
	Truncated  bool `json:"truncated"`
	NextOffset *int `json:"next_offset"`
}

// TestApplyAuthProviderLoginRuntimePagesExactly drives GET
// /api/v0/auth/providers through the real authread store with the
// unmounted posture (no SAML, no GitHub): the github row sorts before the
// oidc rows and the saml row after them, and paging by two still returns
// full pages with exact count, truncated, and next_offset, never a short
// page or a suppressed row.
func TestApplyAuthProviderLoginRuntimePagesExactly(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key").WithAuthCompute(true)
	applyAuthProviderLoginRuntime(srv, authread.NewStoreFromPool(kindsBootPool{}), &libraryAuth{}, bootEnv(nil))

	get := func(target string) providersPage {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %q, want 200", target, rec.Code, rec.Body.String())
		}
		var page providersPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s: %v", target, err)
		}
		return page
	}
	ids := func(page providersPage) []string {
		var out []string
		for _, p := range page.Providers {
			out = append(out, p.ProviderConfigID)
		}
		return out
	}

	first := get("/api/v0/auth/providers?limit=2")
	if got := ids(first); !slices.Equal(got, []string{"oidc-1", "oidc-2"}) || first.Count != 2 || !first.Truncated ||
		first.NextOffset == nil || *first.NextOffset != 2 {
		t.Fatalf("page 1 = %v count %d truncated %v next %v, want [oidc-1 oidc-2] 2 true 2", got, first.Count, first.Truncated, first.NextOffset)
	}
	second := get("/api/v0/auth/providers?limit=2&offset=2")
	if got := ids(second); !slices.Equal(got, []string{"oidc-3"}) || second.Count != 1 || second.Truncated || second.NextOffset != nil {
		t.Fatalf("page 2 = %v count %d truncated %v next %v, want [oidc-3] 1 false nil", got, second.Count, second.Truncated, second.NextOffset)
	}
}

// TestApplyAuthProviderLoginRuntimeListsLiveKinds drives the same GET
// with G7a mounted and SAML live and G7b mounted and GitHub live: the
// github row leads page one, the saml row ends the last page, and paging
// stays exact across all five rows.
func TestApplyAuthProviderLoginRuntimeListsLiveKinds(t *testing.T) {
	t.Parallel()

	lib := &libraryAuth{g7a: authG7aMux{Handler: http.NotFoundHandler(), samlEnv: true}, g7b: http.NotFoundHandler()}
	srv := api.NewServer("key").WithAuthCompute(true)
	applyAuthProviderLoginRuntime(srv, authread.NewStoreFromPool(kindsBootPool{}), lib, bootEnv(map[string]string{authGitHubEnabledEnv: "true"}))

	want := []struct {
		target    string
		ids       []string
		truncated bool
		next      int
	}{
		{"/api/v0/auth/providers?limit=2", []string{"gh-1", "oidc-1"}, true, 2},
		{"/api/v0/auth/providers?limit=2&offset=2", []string{"oidc-2", "oidc-3"}, true, 4},
		{"/api/v0/auth/providers?limit=2&offset=4", []string{"saml-1"}, false, 0},
	}
	for _, w := range want {
		rec := httptest.NewRecorder()
		srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, w.target, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %q, want 200", w.target, rec.Code, rec.Body.String())
		}
		var page providersPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatalf("decode %s: %v", w.target, err)
		}
		var ids []string
		for _, p := range page.Providers {
			ids = append(ids, p.ProviderConfigID)
		}
		nextOK := (w.truncated && page.NextOffset != nil && *page.NextOffset == w.next) || (!w.truncated && page.NextOffset == nil)
		if !slices.Equal(ids, w.ids) || page.Count != len(w.ids) || page.Truncated != w.truncated || !nextOK {
			t.Fatalf("GET %s = %v count %d truncated %v next %v, want %v truncated %v next %d",
				w.target, ids, page.Count, page.Truncated, page.NextOffset, w.ids, w.truncated, w.next)
		}
	}
}

// TestApplyAuthProviderLoginRuntimeSkipsWithoutStoreOrFlag pins the
// no-op legs: no auth-read store leaves the lane unconfigured (the
// local 503), and a flag-off boot (nil lib) leaves the store untouched.
func TestApplyAuthProviderLoginRuntimeSkipsWithoutStoreOrFlag(t *testing.T) {
	t.Parallel()

	srv := api.NewServer("key").WithAuthCompute(true)
	applyAuthProviderLoginRuntime(srv, nil, &libraryAuth{}, bootEnv(nil))
	rec := httptest.NewRecorder()
	srv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("no store: GET = %d, want the local 503", rec.Code)
	}

	offSrv := api.NewServer("key").WithAuthCompute(true)
	base := authread.NewStoreFromPool(kindsBootPool{})
	offSrv.WithAuthProviderStore(base)
	applyAuthProviderLoginRuntime(offSrv, base, nil, bootEnv(nil))
	rec = httptest.NewRecorder()
	offSrv.Handler(api.DefaultV0Sunset).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v0/auth/providers", nil))
	// The unrestricted store runs the three-argument listing, which this
	// fake refuses: proof the nil-lib call attached nothing.
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("nil lib: GET = %d, want the unrestricted store left in place", rec.Code)
	}
}
