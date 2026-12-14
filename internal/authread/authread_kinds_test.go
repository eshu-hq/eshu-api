// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authread

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
)

// eshu-hq/eshu-api#860 item 3: the pre-auth listing suppresses the
// login kinds whose runtime this process does not serve, inside the SQL,
// so the LIMIT+1/OFFSET probe pages over the eligible rows only and
// count, truncated, and next_offset stay exact.

// kindsRow is one canned identity_provider_configs row.
type kindsRow struct{ id, kind string }

// kindsDataset is ordered the way listActiveProvidersQuery orders
// (provider_kind ASC, provider_config_id ASC): the github rows sort
// first, the oidc rows next, and the saml rows last, so an excluded kind
// sits on either side of the oidc rows.
var kindsDataset = []kindsRow{
	{"gh-1", "external_github"},
	{"gh-2", "external_github"},
	{"oidc-1", "external_oidc"},
	{"oidc-2", "external_oidc"},
	{"oidc-3", "external_oidc"},
	{"saml-1", "external_saml"},
	{"saml-2", "external_saml"},
}

// filteringPool applies the bound kinds array, then OFFSET, then LIMIT
// to kindsDataset, the way Postgres evaluates the query, so a test that
// pages through it proves the SQL-side filter rather than replaying a
// pre-filtered page.
type filteringPool struct {
	t       *testing.T
	queries []string
	args    [][]any
}

func (p *filteringPool) Query(_ context.Context, sql string, args ...any) (pgx.Rows, error) {
	p.queries = append(p.queries, sql)
	p.args = append(p.args, args)
	var eligible []kindsRow
	switch len(args) {
	case 3:
		eligible = kindsDataset
	case 4:
		kinds, ok := args[3].([]string)
		if !ok {
			p.t.Fatalf("bind $4 = %T, want []string", args[3])
		}
		for _, row := range kindsDataset {
			if slices.Contains(kinds, row.kind) {
				eligible = append(eligible, row)
			}
		}
	default:
		p.t.Fatalf("bind args = %v, want 3 or 4", args)
	}
	limit, offset := args[1].(int), args[2].(int)
	rows := &fakeAuthRows{}
	for i := offset; i < len(eligible) && i < offset+limit; i++ {
		rows.ids = append(rows.ids, eligible[i].id)
		rows.kinds = append(rows.kinds, eligible[i].kind)
	}
	return rows, nil
}

func (p *filteringPool) Close() {}

// pageIDs reads every page of the store at the given limit and returns
// the ids per page and the truncated flag per page.
func pageIDs(t *testing.T, store *Store, limit int) ([][]string, []bool) {
	t.Helper()
	var pages [][]string
	var flags []bool
	for offset := 0; ; offset += limit {
		items, truncated, err := store.ListLoginProvidersPage(context.Background(), "tenant_a", limit, offset)
		if err != nil {
			t.Fatalf("ListLoginProvidersPage(%d, %d) error = %v", limit, offset, err)
		}
		var ids []string
		for _, item := range items {
			ids = append(ids, item.ProviderConfigID)
		}
		pages = append(pages, ids)
		flags = append(flags, truncated)
		if !truncated {
			return pages, flags
		}
		if len(pages) > 10 {
			t.Fatalf("pagination did not terminate: %v", pages)
		}
	}
}

// TestStore_LoginRuntimeFiltersInSQL pins the eligible kinds per runtime
// posture and that a page boundary never falls short or misreports
// truncation: with limit 2 every page but the last is full and truncated,
// and the last page reports truncated=false.
func TestStore_LoginRuntimeFiltersInSQL(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name      string
		runtime   LoginRuntime
		wantKinds []string
		wantPages [][]string
		wantFlags []bool
	}{
		{
			name:      "saml and github unmounted",
			runtime:   LoginRuntime{},
			wantKinds: []string{"external_oidc"},
			wantPages: [][]string{{"oidc-1", "oidc-2"}, {"oidc-3"}},
			wantFlags: []bool{true, false},
		},
		{
			name:      "saml live, github unmounted",
			runtime:   LoginRuntime{SAML: true},
			wantKinds: []string{"external_oidc", "external_saml"},
			wantPages: [][]string{{"oidc-1", "oidc-2"}, {"oidc-3", "saml-1"}, {"saml-2"}},
			wantFlags: []bool{true, true, false},
		},
		{
			name:      "github live, saml unmounted",
			runtime:   LoginRuntime{GitHub: true},
			wantKinds: []string{"external_oidc", "external_github"},
			wantPages: [][]string{{"gh-1", "gh-2"}, {"oidc-1", "oidc-2"}, {"oidc-3"}},
			wantFlags: []bool{true, true, false},
		},
		{
			name:      "both live",
			runtime:   LoginRuntime{SAML: true, GitHub: true},
			wantKinds: []string{"external_oidc", "external_saml", "external_github"},
			wantPages: [][]string{{"gh-1", "gh-2"}, {"oidc-1", "oidc-2"}, {"oidc-3", "saml-1"}, {"saml-2"}},
			wantFlags: []bool{true, true, true, false},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := &filteringPool{t: t}
			store := NewStoreFromPool(pool).WithLoginRuntime(tc.runtime)
			pages, flags := pageIDs(t, store, 2)
			if !slices.EqualFunc(pages, tc.wantPages, slices.Equal[[]string]) || !slices.Equal(flags, tc.wantFlags) {
				t.Fatalf("pages = %v truncated %v, want %v truncated %v", pages, flags, tc.wantPages, tc.wantFlags)
			}
			for i, args := range pool.args {
				if pool.queries[i] != listActiveProvidersByKindQuery {
					t.Fatalf("query %d = %q, want the kind-restricted listing", i, pool.queries[i])
				}
				if got := args[3].([]string); !slices.Equal(got, tc.wantKinds) {
					t.Fatalf("query %d bound kinds %v, want %v", i, got, tc.wantKinds)
				}
			}
			if got := tc.runtime.Kinds(); !slices.Equal(got, tc.wantKinds) {
				t.Fatalf("Kinds() = %v, want %v", got, tc.wantKinds)
			}
		})
	}
}

// TestStore_DefaultListsEveryLoginKind pins backward compatibility: a
// store with no runtime posture keeps the original three-argument query
// and lists all three login kinds.
func TestStore_DefaultListsEveryLoginKind(t *testing.T) {
	t.Parallel()

	pool := &filteringPool{t: t}
	pages, _ := pageIDs(t, NewStoreFromPool(pool), 10)
	if len(pages) != 1 || len(pages[0]) != len(kindsDataset) {
		t.Fatalf("pages = %v, want every row on one page", pages)
	}
	if pool.queries[0] != listActiveProvidersQuery || len(pool.args[0]) != 3 {
		t.Fatalf("default store ran %q with %v, want the unrestricted three-argument listing", pool.queries[0], pool.args[0])
	}
}

// TestStore_WithLoginRuntimeLeavesOriginal pins that WithLoginRuntime
// returns a new store over the same pool and leaves the receiver
// unrestricted, so the boot can swap the store without a data race.
func TestStore_WithLoginRuntimeLeavesOriginal(t *testing.T) {
	t.Parallel()

	pool := &filteringPool{t: t}
	base := NewStoreFromPool(pool)
	restricted := base.WithLoginRuntime(LoginRuntime{})
	if restricted == base || restricted.pool != base.pool {
		t.Fatal("WithLoginRuntime must return a distinct store sharing the pool")
	}
	if _, _, err := base.ListLoginProvidersPage(context.Background(), "tenant_a", 10, 0); err != nil {
		t.Fatalf("base list error = %v", err)
	}
	if len(pool.args[0]) != 3 {
		t.Fatalf("base store bound %v, want the unrestricted listing", pool.args[0])
	}
	var nilStore *Store
	if nilStore.WithLoginRuntime(LoginRuntime{}) != nil {
		t.Fatal("nil store WithLoginRuntime must stay nil")
	}
}

// TestListActiveProvidersByKindQuery_OnlyAddsKindPredicate pins that the
// kind-restricted SQL is the base listing plus exactly one predicate on
// provider_kind, an already-granted column: same projection, same
// tables, same order and page, no new column for eshu_api_auth_read.
func TestListActiveProvidersByKindQuery_OnlyAddsKindPredicate(t *testing.T) {
	t.Parallel()

	const anchor = "  AND provider_kind IN ('external_oidc', 'external_saml', 'external_github')\n"
	if strings.Count(listActiveProvidersQuery, anchor) != 1 {
		t.Fatalf("base query lost its kind predicate anchor:\n%s", listActiveProvidersQuery)
	}
	want := strings.Replace(listActiveProvidersQuery, anchor, anchor+"  AND provider_kind = ANY($4)\n", 1)
	if listActiveProvidersByKindQuery != want {
		t.Fatalf("kind-restricted query drifted from the base listing:\n got: %q\nwant: %q", listActiveProvidersByKindQuery, want)
	}
}
