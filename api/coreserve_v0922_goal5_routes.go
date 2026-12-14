// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// Goal 5 Wave 3 search and read-model routes mirrored at go/coreserve
// v0.9.22 (parent dabf57564bb7, Refs eshu-hq/eshu#12262, #12263, #12264):
// four bounded GETs mounted behind the existing secrets/IAM,
// documentation, and work-items compute flags with zero new environment
// flags and zero new PostgreSQL pools:
//
//   - GET /api/v0/vault/inventory (family "secrets_iam"): keyset pages
//     over vault_inventory_current (closed non-secret structural rows;
//     zero secret values, tokens, leases, credentials, raw IAM ARNs, or
//     raw ServiceAccount names), served by coreserve's secrets handler on
//     s.findingsLibrary behind ESHU_API_SECRETS_IAM_COMPUTE and
//     w8aReadGate (PG-only, no graph leg).
//   - GET /api/v0/documentation/search (family "documentation"): bounded
//     search over active documentation facts reusing repository access
//     grants, served by coreserve's documentation handler on
//     s.findingsLibrary behind ESHU_API_DOCUMENTATION_COMPUTE and
//     d4ReadGate (PG-only, no graph leg).
//   - GET /api/v0/work-items and GET /api/v0/work-items/{work_item_key}
//     (family "work_items"): keyset list and single-item detail over
//     work_items_current with scoped repository grant binding, served by
//     coreserve's workitem handler on s.workItemEvidenceHandler behind
//     ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE and w8bNarrowReadGate
//     (PG-only, no graph leg).
//
// Keeping these entries in their own tables leaves the frozen D4, W8a,
// and W8b-narrow wave tables untouched while participating in
// route_table.golden, d5_wiring_test, and spec_scope bijection proofs.

const (
	vaultInventoryPath      = "/api/v0/vault/inventory"
	documentationSearchPath = "/api/v0/documentation/search"
	workItemsListPath       = "/api/v0/work-items"
	workItemDetailPath      = "/api/v0/work-items/{work_item_key}"
)

var v0922Goal5VaultRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: vaultInventoryPath, Family: "secrets_iam"},
}

var v0922Goal5DocumentationRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: documentationSearchPath, Family: "documentation"},
}

var v0922Goal5WorkItemRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: workItemsListPath, Family: "work_items"},
	{Method: http.MethodGet, Path: workItemDetailPath, Family: "work_items"},
}

// v0922Goal5ReadSpecKeys claims the four Goal 5 GET paths for the D5
// reverse-wiring proof (api/d5_wiring_test.go).
var v0922Goal5ReadSpecKeys = []string{
	vaultInventoryPath,
	documentationSearchPath,
	workItemsListPath,
	workItemDetailPath,
}

// registerV0922Goal5Routes mounts the Goal 5 Vault inventory,
// documentation search, and Jira work-items read-model routes ahead of
// the /api/ catch-all fallback.
func (s *Server) registerV0922Goal5Routes(mux *http.ServeMux) {
	vaultGated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.serveVaultInventoryRouted)))
	for _, entry := range v0922Goal5VaultRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, vaultGated)
		mux.Handle(pattern+"/", vaultGated)
	}
	docGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveDocumentationSearchRouted)))
	for _, entry := range v0922Goal5DocumentationRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, docGated)
		mux.Handle(pattern+"/", docGated)
	}
	workItemsListGated := s.instrumented(viaNative, s.w8bNarrowReadGate(http.HandlerFunc(s.serveWorkItemsListRouted)))
	mux.Handle(http.MethodGet+" "+workItemsListPath, workItemsListGated)
	// Exact trailing-slash match avoids a Go 1.22+ ServeMux subtree
	// conflict with GET /api/v0/work-items/evidence/ and
	// GET /api/v0/work-items/{work_item_key}/.
	mux.Handle(http.MethodGet+" "+workItemsListPath+"/{$}", workItemsListGated)

	workItemDetailGated := s.instrumented(viaNative, s.w8bNarrowReadGate(http.HandlerFunc(s.serveWorkItemDetailRouted)))
	mux.Handle(http.MethodGet+" "+workItemDetailPath, workItemDetailGated)
	mux.Handle(http.MethodGet+" "+workItemDetailPath+"/", workItemDetailGated)
}

func (s *Server) serveVaultInventoryRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.SecretsIAM {
		s.serveVaultInventoryLocal(w, r)
		return
	}
	s.serveW8aTerminated(w, r)
}

func (s *Server) serveVaultInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationSearchRouted(w http.ResponseWriter, r *http.Request) {
	if s.findingsFlags.Documentation {
		s.serveDocumentationSearchLocal(w, r)
		return
	}
	s.serveD4Terminated(w, r)
}

func (s *Server) serveDocumentationSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveWorkItemsListRouted(w http.ResponseWriter, r *http.Request) {
	if s.workItemEvidenceCompute {
		s.serveWorkItemsListLocal(w, r)
		return
	}
	s.serveW8bNarrowTerminated(w, r)
}

func (s *Server) serveWorkItemsListLocal(w http.ResponseWriter, r *http.Request) {
	s.serveWorkItemsListLocalAs(w, r, true)
}

func (s *Server) serveWorkItemsListLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	budget := s.workItemEvidenceBudget
	if budget <= 0 {
		budget = WorkItemEvidenceRequestBudget
	}
	s.serveW8bPGLocalAs(w, r, allScopes, w8bPGConfig{
		routePath:      workItemsListPath,
		method:         http.MethodGet,
		handler:        s.workItemEvidenceHandler,
		dbReady:        s.workItemEvidenceDBReady,
		budget:         budget,
		unreadyMessage: "work-item evidence reader store is unconfigured",
	})
}

func (s *Server) serveWorkItemDetailRouted(w http.ResponseWriter, r *http.Request) {
	if s.workItemEvidenceCompute {
		s.serveWorkItemDetailLocal(w, r)
		return
	}
	s.serveW8bNarrowTerminated(w, r)
}

func (s *Server) serveWorkItemDetailLocal(w http.ResponseWriter, r *http.Request) {
	s.serveWorkItemDetailLocalAs(w, r, true)
}

func (s *Server) serveWorkItemDetailLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	budget := s.workItemEvidenceBudget
	if budget <= 0 {
		budget = WorkItemEvidenceRequestBudget
	}
	routePath := workItemDetailPath
	if rest, ok := strings.CutPrefix(r.URL.Path, workItemsListPath+"/"); ok {
		key := strings.TrimSuffix(rest, "/")
		if key != "" && !strings.Contains(key, "/") {
			routePath = workItemsListPath + "/" + key
		}
	}
	s.serveW8bPGLocalAs(w, r, allScopes, w8bPGConfig{
		routePath:      routePath,
		method:         http.MethodGet,
		handler:        s.workItemEvidenceHandler,
		dbReady:        s.workItemEvidenceDBReady,
		budget:         budget,
		unreadyMessage: "work-item evidence reader store is unconfigured",
	})
}
