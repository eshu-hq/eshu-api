// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package catalog

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	terraformcatalog "github.com/eshu-hq/eshu-api/internal/pgstore/terraform/catalog"
	"github.com/eshu-hq/eshu-api/internal/query/pagination"
	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

func TestTerraformCatalogCursorCurrentPageProgression(t *testing.T) {
	t.Parallel()

	t.Run("providers_page_1_2_3_and_legacy", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{
			providerPage: terraformcatalog.ProviderPage{
				Rows: []terraformcatalog.ProviderDeclarationRow{{
					ScopeID: "git:repo-a", RepoID: "repo-a", RelativePath: "main.tf", LineNumber: 1,
					ProviderName: "aws", ProviderSource: "registry.terraform.io/hashicorp/aws",
				}},
				Truncated:  true,
				NextCursor: &terraformcatalog.ProviderCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "repo-a", LineNumber: 1},
			},
		}
		mux := newTestMux(store, querycontract.ProfileLocalAuthoritative)

		fetch := func(cursor string) (int, string) {
			u := "/api/v0/terraform/providers?limit=1"
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, u, nil)
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, body = %s", u, rec.Code, rec.Body.String())
			}
			var env struct {
				Data struct {
					NextCursor string `json:"next_cursor"`
					Pagination struct {
						CurrentPage int `json:"current_page"`
					} `json:"pagination"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			return env.Data.Pagination.CurrentPage, env.Data.NextCursor
		}

		p1, c2 := fetch("")
		if p1 != 1 || c2 == "" {
			t.Fatalf("page 1 = (%d, %q), want (1, non-empty)", p1, c2)
		}
		p2, c3 := fetch(c2)
		if p2 != 2 || c3 == "" {
			t.Fatalf("page 2 = (%d, %q), want (2, non-empty)", p2, c3)
		}
		store.providerPage.Truncated = false
		store.providerPage.NextCursor = nil
		p3, _ := fetch(c3)
		if p3 != 3 {
			t.Fatalf("page 3 = %d, want 3", p3)
		}

		legacyCursor, err := encodeProviderCursor(&terraformcatalog.ProviderCursor{
			GroupBy: terraformcatalog.GroupByNone, RepoID: "repo-a", LineNumber: 1,
		}, terraformcatalog.GroupByNone)
		if err != nil {
			t.Fatalf("encode legacy provider cursor: %v", err)
		}
		pLegacy, _ := fetch(legacyCursor)
		if pLegacy != 0 {
			t.Fatalf("legacy cursor current_page = %d, want 0", pLegacy)
		}
	})

	t.Run("modules_page_1_2_3_and_legacy", func(t *testing.T) {
		t.Parallel()
		store := &fakeStore{
			modulePage: terraformcatalog.ModulePage{
				Rows: []terraformcatalog.ModuleDeclarationRow{{
					ScopeID: "git:repo-a", RepoID: "repo-a", RelativePath: "main.tf", LineNumber: 1,
					ModuleName: "vpc", Source: "terraform-aws-modules/vpc/aws", NormalizedSource: "registry.terraform.io/terraform-aws-modules/vpc/aws",
				}},
				Truncated:  true,
				NextCursor: &terraformcatalog.ModuleCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "repo-a", LineNumber: 1},
			},
		}
		mux := newTestMux(store, querycontract.ProfileLocalAuthoritative)

		fetch := func(cursor string) (int, string) {
			u := "/api/v0/terraform/modules?limit=1"
			if cursor != "" {
				u += "&cursor=" + url.QueryEscape(cursor)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, u, nil)
			req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
			mux.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("GET %s status = %d, body = %s", u, rec.Code, rec.Body.String())
			}
			var env struct {
				Data struct {
					NextCursor string `json:"next_cursor"`
					Pagination struct {
						CurrentPage int `json:"current_page"`
					} `json:"pagination"`
				} `json:"data"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode: %v", err)
			}
			return env.Data.Pagination.CurrentPage, env.Data.NextCursor
		}

		p1, c2 := fetch("")
		if p1 != 1 || c2 == "" {
			t.Fatalf("page 1 = (%d, %q), want (1, non-empty)", p1, c2)
		}
		p2, c3 := fetch(c2)
		if p2 != 2 || c3 == "" {
			t.Fatalf("page 2 = (%d, %q), want (2, non-empty)", p2, c3)
		}
		store.modulePage.Truncated = false
		store.modulePage.NextCursor = nil
		p3, _ := fetch(c3)
		if p3 != 3 {
			t.Fatalf("page 3 = %d, want 3", p3)
		}

		legacyCursor, err := encodeModuleCursor(&terraformcatalog.ModuleCursor{
			GroupBy: terraformcatalog.GroupByNone, RepoID: "repo-a", LineNumber: 1,
		}, terraformcatalog.GroupByNone)
		if err != nil {
			t.Fatalf("encode legacy module cursor: %v", err)
		}
		pLegacy, _ := fetch(legacyCursor)
		if pLegacy != 0 {
			t.Fatalf("legacy cursor current_page = %d, want 0", pLegacy)
		}
	})
}

// TestTerraformCatalogRejectsOversizedCursorPage is the F1 regression at the
// HTTP layer: an unsigned cursor with a hostile page or seen counter answers
// 400, never a 500 from overflowed page arithmetic.
func TestTerraformCatalogRejectsOversizedCursorPage(t *testing.T) {
	t.Parallel()

	mux := newTestMux(&fakeStore{}, querycontract.ProfileLocalAuthoritative)
	rawToken := func(v any) string {
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal cursor: %v", err)
		}
		return base64.RawURLEncoding.EncodeToString(raw)
	}
	for _, tc := range []struct {
		name  string
		route string
		token string
	}{
		{"provider page MaxInt64", "/api/v0/terraform/providers", rawToken(terraformcatalog.ProviderCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: 9223372036854775807})},
		{"provider page cap+1", "/api/v0/terraform/providers", rawToken(terraformcatalog.ProviderCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: pagination.MaxCursorPage + 1})},
		{"provider seen cap+1", "/api/v0/terraform/providers", rawToken(terraformcatalog.ProviderCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: 2, Seen: pagination.MaxCursorSeen + 1})},
		{"module page MaxInt64", "/api/v0/terraform/modules", rawToken(terraformcatalog.ModuleCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: 9223372036854775807})},
		{"module page cap+1", "/api/v0/terraform/modules", rawToken(terraformcatalog.ModuleCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: pagination.MaxCursorPage + 1})},
		{"module seen negative", "/api/v0/terraform/modules", rawToken(terraformcatalog.ModuleCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "r", Page: 2, Seen: -1})},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.route+"?cursor="+url.QueryEscape(tc.token), nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s status = %d, want 400; body = %s", tc.name, rec.Code, rec.Body.String())
		}
	}
}

// TestTerraformCatalogMixedLimitTotalCount is the F3 regression at the HTTP
// layer: page 1 with limit=1 then page 2 with limit=200 over a 4-row corpus
// reports current_page 2 and a total_count that never exceeds 4.
func TestTerraformCatalogMixedLimitTotalCount(t *testing.T) {
	t.Parallel()

	row := func(n int) terraformcatalog.ProviderDeclarationRow {
		return terraformcatalog.ProviderDeclarationRow{ScopeID: "git:repo-a", RepoID: "repo-a", RelativePath: "main.tf", LineNumber: n, ProviderName: "aws", ProviderSource: "registry.terraform.io/hashicorp/aws"}
	}
	store := &fakeStore{providerPage: terraformcatalog.ProviderPage{
		Rows:       []terraformcatalog.ProviderDeclarationRow{row(1)},
		Truncated:  true,
		NextCursor: &terraformcatalog.ProviderCursor{GroupBy: terraformcatalog.GroupByNone, RepoID: "repo-a", LineNumber: 1},
	}}
	mux := newTestMux(store, querycontract.ProfileLocalAuthoritative)
	fetch := func(u string) (page, total int, next string) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, u, nil)
		req.Header.Set("Accept", querycontract.EnvelopeMIMEType)
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s status = %d, body = %s", u, rec.Code, rec.Body.String())
		}
		var env struct {
			Data struct {
				NextCursor string `json:"next_cursor"`
				Pagination struct {
					CurrentPage int `json:"current_page"`
					TotalCount  int `json:"total_count"`
					TotalPages  int `json:"total_pages"`
				} `json:"pagination"`
			} `json:"data"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if env.Data.Pagination.TotalPages < env.Data.Pagination.CurrentPage {
			t.Fatalf("GET %s total_pages %d < current_page %d", u, env.Data.Pagination.TotalPages, env.Data.Pagination.CurrentPage)
		}
		return env.Data.Pagination.CurrentPage, env.Data.Pagination.TotalCount, env.Data.NextCursor
	}

	p1, total1, c2 := fetch("/api/v0/terraform/providers?limit=1")
	if p1 != 1 || total1 > 4 || c2 == "" {
		t.Fatalf("page 1 = (page %d, total %d, cursor %q)", p1, total1, c2)
	}
	decoded, err := decodeProviderCursor(c2, terraformcatalog.GroupByNone)
	if err != nil || decoded.Seen != 1 || decoded.Page != 2 {
		t.Fatalf("next cursor = %+v err = %v, want Page=2 Seen=1", decoded, err)
	}
	store.providerPage = terraformcatalog.ProviderPage{Rows: []terraformcatalog.ProviderDeclarationRow{row(2), row(3), row(4)}}
	p2, total2, _ := fetch("/api/v0/terraform/providers?limit=200&cursor=" + url.QueryEscape(c2))
	if p2 != 2 || total2 != 4 {
		t.Fatalf("page 2 = (page %d, total %d), want (2, 4)", p2, total2)
	}
}
