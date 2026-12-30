// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
	localquery "github.com/eshu-hq/eshu-api/internal/query"
)

type contentLangScopedResolver struct {
	tokens map[string]localquery.AuthContext
}

func (r contentLangScopedResolver) ResolveScopedToken(_ context.Context, raw string) (localquery.AuthContext, bool, error) {
	authCtx, ok := r.tokens[raw]
	return authCtx, ok, nil
}

type langInventoryResp struct {
	Languages []struct {
		Language        string `json:"language"`
		RepositoryCount int    `json:"repository_count"`
		FileCount       int    `json:"file_count"`
		LastIndexedAt   string `json:"last_indexed_at"`
	} `json:"languages"`
}

type byLanguageResp struct {
	Language        string `json:"language"`
	RepositoryCount int    `json:"repository_count"`
	FileCount       int    `json:"file_count"`
	LastIndexedAt   string `json:"last_indexed_at"`
	Repositories    []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		RepoSlug      string `json:"repo_slug"`
		FileCount     int    `json:"file_count"`
		LastIndexedAt string `json:"last_indexed_at"`
		Languages     []struct {
			Language  string `json:"language"`
			FileCount int    `json:"file_count"`
		} `json:"languages"`
	} `json:"repositories"`
}

type byLanguageCountResp struct {
	Language        string `json:"language"`
	RepositoryCount int    `json:"repository_count"`
	FileCount       int    `json:"file_count"`
	LastIndexedAt   string `json:"last_indexed_at"`
}

// TestContentLanguageInventoryLive proves the #13599 repository language
// inventory and by-language routes live against throwaway PostgreSQL 18 over a
// least-privilege read role (pgpools.ReadGrants): populated
// repository_content_coverage_summaries fast path, partial summary fallback
// (unsummarized repos in content_files never dropped), scoped repository
// access, empty summary table fallback, and missing table (42P01) fallback.
// Selected by live-postgres-content (`^TestContent.*Live$`).
func TestContentLanguageInventoryLive(t *testing.T) {
	base := strings.TrimSpace(os.Getenv("ESHU_TEST_PG_DSN"))
	if base == "" {
		t.Skip("ESHU_TEST_PG_DSN unset: the language inventory proof needs a live database")
	}

	db := newRetireLiveDB(t, base)
	role := db.createLoginRole(t, "cli", pgpools.ReadGrants())
	pool, err := sql.Open("pgx", db.roleDSN(role, "auto"))
	if err != nil {
		t.Fatalf("open role pool: %v", err)
	}
	t.Cleanup(func() { _ = pool.Close() })

	tFile := time.Date(2026, time.December, 29, 10, 0, 0, 0, time.UTC)
	tSummary := time.Date(2026, time.December, 30, 4, 0, 0, 0, time.UTC)
	seedContentLanguageInventoryLive(t, db, tFile, tSummary)

	resolver := contentLangScopedResolver{
		tokens: map[string]localquery.AuthContext{
			"scoped-alpha": {
				Mode:                 localquery.AuthModeScoped,
				TenantID:             "tenant-live",
				AllowedRepositoryIDs: []string{"repo-alpha"},
			},
			"scoped-gamma": {
				Mode:                 localquery.AuthModeScoped,
				TenantID:             "tenant-live",
				AllowedRepositoryIDs: []string{"repo-gamma"},
			},
			"scoped-empty": {
				Mode:     localquery.AuthModeScoped,
				TenantID: "tenant-live",
			},
		},
	}

	mux, err := localquery.NewCoreServeMux(localquery.CoreServeDeps{
		DB:                        pool,
		APIKey:                    contentLiveKey,
		ScopedTokenResolver:       resolver,
		AuthEnforcementConfigured: true,
		Logger:                    slog.New(slog.DiscardHandler),
		Profile:                   contentQueryProfile,
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}

	t.Run("populated_coverage_summaries", func(t *testing.T) {
		inv := mustGetContentLangJSON[langInventoryResp](t, mux, contentLiveKey, "/api/v0/repositories/language-inventory?limit=20")
		got := indexInventoryByLang(inv)
		// Summary counts intentionally differ from content_files (repo-alpha has 10 go in summaries vs 3 in content_files)
		// so this proves non-vacuously that populated summaries serve the request.
		assertLangBucket(t, got, "go", 3, 13, tSummary)
		assertLangBucket(t, got, "python", 1, 4, tSummary)
		assertLangBucket(t, got, "rust", 1, 2, tSummary)
		assertLangBucket(t, got, "typescript", 1, 5, tSummary)
		assertLangBucket(t, got, "tsx", 1, 1, tSummary)

		byGo := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=go&limit=10")
		if byGo.RepositoryCount != 3 || byGo.FileCount != 13 || len(byGo.Repositories) != 3 {
			t.Fatalf("by-language go = %+v, want 3 repos / 13 files", byGo)
		}
		if byGo.Repositories[0].ID != "repo-alpha" || byGo.Repositories[0].RepoSlug != "eshu/alpha" || byGo.Repositories[0].FileCount != 10 {
			t.Fatalf("by-language go first repo = %+v, want repo-alpha(10)", byGo.Repositories[0])
		}
		if byGo.LastIndexedAt != tSummary.Format(time.RFC3339) {
			t.Fatalf("by-language go last_indexed_at = %q, want %q", byGo.LastIndexedAt, tSummary.Format(time.RFC3339))
		}

		// Alias expansion: typescript includes tsx.
		byTS := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=typescript&limit=10")
		if byTS.RepositoryCount != 1 || byTS.FileCount != 6 || len(byTS.Repositories) != 1 || len(byTS.Repositories[0].Languages) != 2 {
			t.Fatalf("by-language typescript = %+v, want 1 repo / 6 files / 2 language entries", byTS)
		}

		cnt := mustGetContentLangJSON[byLanguageCountResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language/count?language=go")
		if cnt.RepositoryCount != 3 || cnt.FileCount != 13 || cnt.LastIndexedAt != tSummary.Format(time.RFC3339) {
			t.Fatalf("by-language/count go = %+v, want 3/13/%s", cnt, tSummary.Format(time.RFC3339))
		}
	})

	t.Run("partial_coverage_summaries_includes_unsummarized_repo", func(t *testing.T) {
		db.exec(t, `DELETE FROM repository_content_coverage_summaries WHERE repo_id = 'repo-gamma'`)

		inv := mustGetContentLangJSON[langInventoryResp](t, mux, contentLiveKey, "/api/v0/repositories/language-inventory?limit=20")
		got := indexInventoryByLang(inv)
		// repo-alpha (10 go) + repo-beta (2 go) from summaries + repo-gamma (1 go, 1 rust) from content_files.
		assertLangBucket(t, got, "go", 3, 13, tSummary)
		assertLangBucket(t, got, "rust", 1, 1, tFile)

		byRust := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=rust&limit=10")
		if byRust.RepositoryCount != 1 || byRust.FileCount != 1 || len(byRust.Repositories) != 1 || byRust.Repositories[0].ID != "repo-gamma" {
			t.Fatalf("partial by-language rust = %+v, want repo-gamma(1)", byRust)
		}
		if byRust.LastIndexedAt != tFile.Format(time.RFC3339) {
			t.Fatalf("partial by-language rust last_indexed_at = %q, want %q", byRust.LastIndexedAt, tFile.Format(time.RFC3339))
		}

		byGo := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=go&limit=10")
		if byGo.RepositoryCount != 3 || byGo.FileCount != 13 || len(byGo.Repositories) != 3 {
			t.Fatalf("partial by-language go = %+v, want 3 repos / 13 files", byGo)
		}

		cntRust := mustGetContentLangJSON[byLanguageCountResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language/count?language=rust")
		if cntRust.RepositoryCount != 1 || cntRust.FileCount != 1 {
			t.Fatalf("partial by-language/count rust = %+v, want 1/1", cntRust)
		}
		cntGo := mustGetContentLangJSON[byLanguageCountResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language/count?language=go")
		if cntGo.RepositoryCount != 3 || cntGo.FileCount != 13 {
			t.Fatalf("partial by-language/count go = %+v, want 3/13", cntGo)
		}

		// Mixed-arm unknown selector must agree across summarized (repo-beta)
		// and unsummarized (repo-gamma: 1 blank + 1 literal "unknown")
		// repositories and match inventory without splitting repo-gamma.
		assertLangBucket(t, got, "unknown", 2, 3, tSummary)
		byUnknown := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=unknown&limit=10")
		if byUnknown.RepositoryCount != 2 || byUnknown.FileCount != 3 || len(byUnknown.Repositories) != 2 {
			t.Fatalf("partial by-language unknown = %+v, want 2 repos / 3 files", byUnknown)
		}
		cntUnknown := mustGetContentLangJSON[byLanguageCountResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language/count?language=unknown")
		if cntUnknown.RepositoryCount != 2 || cntUnknown.FileCount != 3 {
			t.Fatalf("partial by-language/count unknown = %+v, want 2/3", cntUnknown)
		}
	})

	t.Run("scoped_repository_access", func(t *testing.T) {
		// Still under partial summaries: repo-alpha is summarized, repo-gamma is unsummarized.
		alphaInv := indexInventoryByLang(mustGetContentLangJSON[langInventoryResp](t, mux, "scoped-alpha", "/api/v0/repositories/language-inventory?limit=20"))
		assertLangBucket(t, alphaInv, "go", 1, 10, tSummary)
		if _, leaked := alphaInv["python"]; leaked {
			t.Fatalf("scoped-alpha inventory leaked python: %+v", alphaInv)
		}
		if _, leaked := alphaInv["rust"]; leaked {
			t.Fatalf("scoped-alpha inventory leaked rust: %+v", alphaInv)
		}
		alphaGo := mustGetContentLangJSON[byLanguageResp](t, mux, "scoped-alpha", "/api/v0/repositories/by-language?language=go&limit=10")
		if alphaGo.RepositoryCount != 1 || alphaGo.FileCount != 10 || len(alphaGo.Repositories) != 1 || alphaGo.Repositories[0].ID != "repo-alpha" {
			t.Fatalf("scoped-alpha by-language go = %+v, want only repo-alpha(10)", alphaGo)
		}
		alphaCnt := mustGetContentLangJSON[byLanguageCountResp](t, mux, "scoped-alpha", "/api/v0/repositories/by-language/count?language=go")
		if alphaCnt.RepositoryCount != 1 || alphaCnt.FileCount != 10 {
			t.Fatalf("scoped-alpha by-language/count go = %+v, want 1/10", alphaCnt)
		}

		// Scoped to the unsummarized repository must still see its content_files.
		gammaInv := indexInventoryByLang(mustGetContentLangJSON[langInventoryResp](t, mux, "scoped-gamma", "/api/v0/repositories/language-inventory?limit=20"))
		assertLangBucket(t, gammaInv, "rust", 1, 1, tFile)
		assertLangBucket(t, gammaInv, "go", 1, 1, tFile)
		if _, leaked := gammaInv["python"]; leaked {
			t.Fatalf("scoped-gamma inventory leaked python: %+v", gammaInv)
		}
		gammaRust := mustGetContentLangJSON[byLanguageResp](t, mux, "scoped-gamma", "/api/v0/repositories/by-language?language=rust&limit=10")
		if gammaRust.RepositoryCount != 1 || gammaRust.FileCount != 1 || len(gammaRust.Repositories) != 1 || gammaRust.Repositories[0].ID != "repo-gamma" {
			t.Fatalf("scoped-gamma by-language rust = %+v, want repo-gamma(1)", gammaRust)
		}
		gammaCnt := mustGetContentLangJSON[byLanguageCountResp](t, mux, "scoped-gamma", "/api/v0/repositories/by-language/count?language=rust")
		if gammaCnt.RepositoryCount != 1 || gammaCnt.FileCount != 1 {
			t.Fatalf("scoped-gamma by-language/count rust = %+v, want 1/1", gammaCnt)
		}

		// Empty scoped grant returns empty/zero without disclosing any repository.
		emptyInv := mustGetContentLangJSON[langInventoryResp](t, mux, "scoped-empty", "/api/v0/repositories/language-inventory?limit=20")
		if len(emptyInv.Languages) != 0 {
			t.Fatalf("scoped-empty inventory = %+v, want empty", emptyInv)
		}
		emptyByGo := mustGetContentLangJSON[byLanguageResp](t, mux, "scoped-empty", "/api/v0/repositories/by-language?language=go&limit=10")
		if emptyByGo.RepositoryCount != 0 || emptyByGo.FileCount != 0 || len(emptyByGo.Repositories) != 0 {
			t.Fatalf("scoped-empty by-language = %+v, want empty", emptyByGo)
		}
		emptyCnt := mustGetContentLangJSON[byLanguageCountResp](t, mux, "scoped-empty", "/api/v0/repositories/by-language/count?language=go")
		if emptyCnt.RepositoryCount != 0 || emptyCnt.FileCount != 0 {
			t.Fatalf("scoped-empty by-language/count = %+v, want 0/0", emptyCnt)
		}
	})

	t.Run("empty_coverage_summaries_fallback", func(t *testing.T) {
		db.exec(t, `DELETE FROM repository_content_coverage_summaries`)
		assertContentFilesOnlyLanguageRoutes(t, mux, tFile)
	})

	t.Run("undefined_table_42P01_fallback", func(t *testing.T) {
		db.exec(t, `ALTER TABLE public.repository_content_coverage_summaries RENAME TO repository_content_coverage_summaries_live_hidden`)
		defer db.exec(t, `ALTER TABLE public.repository_content_coverage_summaries_live_hidden RENAME TO repository_content_coverage_summaries`)

		assertContentFilesOnlyLanguageRoutes(t, mux, tFile)

		scoped := mustGetContentLangJSON[byLanguageCountResp](t, mux, "scoped-alpha", "/api/v0/repositories/by-language/count?language=go")
		if scoped.RepositoryCount != 1 || scoped.FileCount != 3 {
			t.Fatalf("42P01 scoped-alpha count go = %+v, want 1/3", scoped)
		}
	})
}

func seedContentLanguageInventoryLive(t *testing.T, db *retireLiveDB, tFile, tSummary time.Time) {
	t.Helper()
	for _, repo := range []struct{ scopeID, repoID, name, slug string }{
		{"repository:alpha", "repo-alpha", "alpha", "eshu/alpha"},
		{"repository:beta", "repo-beta", "beta", "eshu/beta"},
		{"repository:gamma", "repo-gamma", "gamma", "eshu/gamma"},
	} {
		payload := `{"repo_id":"` + repo.repoID + `","name":"` + repo.name + `","repo_slug":"` + repo.slug + `"}`
		db.exec(t, `INSERT INTO ingestion_scopes (scope_id, scope_kind, source_system, source_key, collector_kind, partition_key,
			observed_at, ingested_at, status, payload)
			VALUES ($1, 'repository', 'git', $2, 'git', $2, $3, $3, 'active', $4::jsonb)`,
			repo.scopeID, repo.name, tFile, payload)
	}
	for _, f := range []struct{ repoID, path, lang string }{
		{"repo-alpha", "cmd/a.go", "go"},
		{"repo-alpha", "cmd/b.go", "go"},
		{"repo-alpha", "cmd/c.go", "go"},
		{"repo-alpha", "web/app.ts", "typescript"},
		{"repo-alpha", "web/view.tsx", "tsx"},
		{"repo-beta", "svc/main.go", "go"},
		{"repo-beta", "svc/util.go", "go"},
		{"repo-beta", "py/a.py", "python"},
		{"repo-beta", "py/b.py", "python"},
		{"repo-gamma", "src/lib.rs", "rust"},
		{"repo-gamma", "tools/gen.go", "go"},
		{"repo-gamma", "assets/raw.bin", ""},
		{"repo-gamma", "assets/lit.bin", "unknown"},
	} {
		db.exec(t, `INSERT INTO content_files (repo_id, relative_path, commit_sha, content, content_hash, line_count, language, indexed_at)
			VALUES ($1, $2, 'deadbeef', 'x', md5($2), 1, $3, $4)`,
			f.repoID, f.path, f.lang, tFile)
	}
	for _, s := range []struct {
		repoID    string
		fileCount int
		langsJSON string
	}{
		{"repo-alpha", 16, `[{"language":"go","file_count":10},{"language":"typescript","file_count":5},{"language":"tsx","file_count":1}]`},
		{"repo-beta", 7, `[{"language":"go","file_count":2},{"language":"python","file_count":4},{"language":"","file_count":1}]`},
		{"repo-gamma", 3, `[{"language":"rust","file_count":2},{"language":"go","file_count":1}]`},
	} {
		db.exec(t, `INSERT INTO repository_content_coverage_summaries (
			repo_id, file_count, entity_count, file_indexed_at, entity_indexed_at, languages, entity_types, updated_at
		) VALUES ($1, $2, 0, $3, $3, $4::jsonb, '[]'::jsonb, $3)`,
			s.repoID, s.fileCount, tSummary, s.langsJSON)
	}
	db.exec(t, `ANALYZE content_files, ingestion_scopes, repository_content_coverage_summaries`)
}

func assertContentFilesOnlyLanguageRoutes(t *testing.T, mux http.Handler, tFile time.Time) {
	t.Helper()
	inv := indexInventoryByLang(mustGetContentLangJSON[langInventoryResp](t, mux, contentLiveKey, "/api/v0/repositories/language-inventory?limit=20"))
	// content_files seed counts: go=6 across 3 repos (alpha=3, beta=2, gamma=1), python=2, rust=1, typescript=1, tsx=1.
	assertLangBucket(t, inv, "go", 3, 6, tFile)
	assertLangBucket(t, inv, "python", 1, 2, tFile)
	assertLangBucket(t, inv, "rust", 1, 1, tFile)

	byGo := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=go&limit=10")
	if byGo.RepositoryCount != 3 || byGo.FileCount != 6 || len(byGo.Repositories) != 3 {
		t.Fatalf("content_files fallback by-language go = %+v, want 3 repos / 6 files", byGo)
	}
	if byGo.LastIndexedAt != tFile.Format(time.RFC3339) {
		t.Fatalf("content_files fallback by-language go last_indexed_at = %q, want %q", byGo.LastIndexedAt, tFile.Format(time.RFC3339))
	}

	cnt := mustGetContentLangJSON[byLanguageCountResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language/count?language=go")
	if cnt.RepositoryCount != 3 || cnt.FileCount != 6 || cnt.LastIndexedAt != tFile.Format(time.RFC3339) {
		t.Fatalf("content_files fallback by-language/count go = %+v, want 3/6/%s", cnt, tFile.Format(time.RFC3339))
	}

	// Blank and literal "unknown" rows in repo-gamma must collapse into one
	// "unknown" language entry on both empty-summary and 42P01 fallback paths.
	byUnknown := mustGetContentLangJSON[byLanguageResp](t, mux, contentLiveKey, "/api/v0/repositories/by-language?language=unknown&limit=10")
	if byUnknown.RepositoryCount != 1 || byUnknown.FileCount != 2 || len(byUnknown.Repositories) != 1 || len(byUnknown.Repositories[0].Languages) != 1 {
		t.Fatalf("content_files fallback by-language unknown = %+v, want 1 repo / 2 files / 1 merged language entry", byUnknown)
	}
}

func mustGetContentLangJSON[T any](t *testing.T, mux http.Handler, token, target string) T {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s, want 200", target, rec.Code, rec.Body.String())
	}
	var out T
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode GET %s: %v (body=%s)", target, err, rec.Body.String())
	}
	return out
}

type invBucket struct {
	repoCount     int
	fileCount     int
	lastIndexedAt string
}

func indexInventoryByLang(resp langInventoryResp) map[string]invBucket {
	out := make(map[string]invBucket, len(resp.Languages))
	for _, row := range resp.Languages {
		out[row.Language] = invBucket{
			repoCount:     row.RepositoryCount,
			fileCount:     row.FileCount,
			lastIndexedAt: row.LastIndexedAt,
		}
	}
	return out
}

func assertLangBucket(t *testing.T, got map[string]invBucket, lang string, wantRepos, wantFiles int, wantAt time.Time) {
	t.Helper()
	b, ok := got[lang]
	if !ok {
		t.Fatalf("inventory missing language %q in %+v", lang, got)
	}
	wantTS := wantAt.Format(time.RFC3339)
	if b.repoCount != wantRepos || b.fileCount != wantFiles || b.lastIndexedAt != wantTS {
		t.Fatalf("inventory[%q] = %+v, want repos=%d files=%d last_indexed_at=%q", lang, b, wantRepos, wantFiles, wantTS)
	}
}
