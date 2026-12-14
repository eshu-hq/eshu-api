// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Repositories L3 content-A leg (epic #69, repositories wave,
// census docs/decisions/repositories-census.md L3): by-language
// (#258), language-inventory (#259), and tree (#267). All three
// are content-store reads behind the same flag and picker as
// the L0 vehicle (api/repositories_compute.go), so the census
// can certify the ON closure core-free. Pinned handler source
// (internal/query/repository at the census pin):
// by-language and language-inventory touch h.Content only
// (ReadRepositoriesByLanguage / CountRepositoriesByLanguage /
// RepositoryLanguageInventory over content_files plus the
// ingestion_scopes catalog CTE; no Neo4j call, no selector
// resolution); tree resolves through
// selector.ResolveExactForAccess over h.Neo4j AND h.Content
// (content MatchRepositories first, graph Run + RunSingle
// fallback) and repositoryStatsRepositoryRef (graph RunSingle
// base row first, content ResolveRepository fallback), then
// reads the content file index (RepoFilePathContext plus the
// pushed-down ListRepoFilesByLanguage / ListRepoFilesByPath,
// or the ListRepoFiles fallback) with the 50,000-file
// cap-after-filter and the ref-must-equal-indexed-SHA 409.
// Readiness therefore splits needsDB=true on all three: the
// mux's DB is the probed repositories reader pool, so an
// unready graph OR an unready reader answers the local 503,
// never the relay. The catalog row flips independently behind
// ESHU_API_CATALOG_COMPUTE.
// Telemetry rides serveRepositoriesLocalAs as on every sibling
// lane; the local graph and store spans come from the
// library's own QueryRunner and instrumented stores.

const (
	// repositoriesByLanguagePath is #258 (PG content: language
	// aggregates over content_files + ingestion_scopes catalog
	// CTE; ts/tsx + tf/hcl alias families).
	repositoriesByLanguagePath = "/api/v0/repositories/by-language"
	// repositoriesByLanguageCountPath is the count-only by-language
	// read core split out at the coreserve v0.9.22 sync (PG content:
	// the same language aggregate, no per-repository page; by-language
	// itself now rejects limit=0).
	repositoriesByLanguageCountPath = "/api/v0/repositories/by-language/count"
	// repositoriesLanguageInventoryPath is #259 (PG content:
	// language inventory aggregates, no per-repo fetch).
	repositoriesLanguageInventoryPath = "/api/v0/repositories/language-inventory"
	// repositoriesTreePath is #267 (PG content file index plus
	// the graph/content selector and ref legs; 50,000-file
	// cap-after-filter; ref must equal the indexed SHA).
	repositoriesTreePath = "/api/v0/repositories/{repo_id}/tree"
)

// serveRepositoriesByLanguageRouted is the #258 flag switch.
func (s *Server) serveRepositoriesByLanguageRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesByLanguageLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesByLanguageLocal terminates one shared-key
// by-language GET locally with zero core contact, behind the
// dbReady gate (its aggregate and page legs read the
// repositories reader; readiness still requires the graph too,
// matching the lane's single needsDB split).
func (s *Server) serveRepositoriesByLanguageLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesByLanguageCountRouted is the by-language count flag
// switch, on the same repositories compute flag as #258.
func (s *Server) serveRepositoriesByLanguageCountRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesByLanguageCountLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesByLanguageCountLocal terminates one shared-key
// by-language count GET locally with zero core contact, behind the
// dbReady gate (its aggregate reads the repositories reader).
func (s *Server) serveRepositoriesByLanguageCountLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesLanguageInventoryRouted is the #259 flag switch.
func (s *Server) serveRepositoriesLanguageInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesLanguageInventoryLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesLanguageInventoryLocal terminates one
// shared-key language-inventory GET locally with zero core
// contact, behind the dbReady gate (its inventory aggregate
// reads the repositories reader).
func (s *Server) serveRepositoriesLanguageInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}

// serveRepositoriesTreeRouted is the #267 flag switch.
func (s *Server) serveRepositoriesTreeRouted(w http.ResponseWriter, r *http.Request) {
	if s.repositoriesCompute {
		s.serveRepositoriesTreeLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

// serveRepositoriesTreeLocal terminates one shared-key tree GET
// locally with zero core contact, behind the dbReady gate (its
// selector, ref, file, and ref-validation legs all read the
// repositories reader; readiness still requires the graph too,
// since selector resolution and the repository ref are graph
// legs first).
func (s *Server) serveRepositoriesTreeLocal(w http.ResponseWriter, r *http.Request) {
	s.serveRepositoriesLocalAs(w, r, true, true)
}
