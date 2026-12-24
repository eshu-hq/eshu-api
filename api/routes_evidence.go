// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// Ownership resolution, ecosystem dependency-graph, Vault inventory,
// documentation search, and work-item read-model route registration
// (formerly coreserve v0.9.19, v0.9.20 ecosystem-dependency-graph, and
// v0.9.22 Goal 5 route files).

const (
	ownershipResolvePath         = "/api/v0/ownership/resolve"
	ecosystemDependencyGraphPath = "/api/v0/ecosystem/dependency-graph"
	vaultInventoryPath           = "/api/v0/vault/inventory"
	documentationSearchPath      = "/api/v0/documentation/search"
	workItemsListPath            = "/api/v0/work-items"
	workItemDetailPath           = "/api/v0/work-items/{work_item_key}"
)

var v0919ReadRoutes = []v0914ReadRoute{
	{Method: http.MethodPost, Path: ownershipResolvePath, Family: "codeowners"},
}

var v0920EcosystemDependencyGraphRoutes = []v0914ReadRoute{
	{Method: http.MethodGet, Path: ecosystemDependencyGraphPath, Family: "infra"},
}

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

var v0922Goal5ReadSpecKeys = []string{
	vaultInventoryPath,
	documentationSearchPath,
	workItemsListPath,
	workItemDetailPath,
}

// registerEvidenceRoutes mounts ownership resolution, ecosystem
// dependency-graph, Vault inventory, documentation search, and work-items
// read-model routes ahead of the /api/ catch-all fallback.
func (s *Server) registerEvidenceRoutes(mux *http.ServeMux) {
	ownGated := s.instrumented(viaNative, s.w8bNarrowReadGate(http.HandlerFunc(s.serveOwnershipResolveRouted)))
	for _, entry := range v0919ReadRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, ownGated)
		mux.Handle(pattern+"/", ownGated)
	}

	ecoGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveEcosystemRouted)))
	for _, entry := range v0920EcosystemDependencyGraphRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, ecoGated)
		mux.Handle(pattern+"/", ecoGated)
	}

	vaultGated := s.instrumented(viaNative, s.w8aReadGate(http.HandlerFunc(s.serveVaultInventoryLocal)))
	for _, entry := range v0922Goal5VaultRoutes {
		pattern := entry.Method + " " + entry.Path
		mux.Handle(pattern, vaultGated)
		mux.Handle(pattern+"/", vaultGated)
	}

	docGated := s.instrumented(viaNative, s.d4ReadGate(http.HandlerFunc(s.serveDocumentationSearchLocal)))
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

func (s *Server) serveOwnershipResolveRouted(w http.ResponseWriter, r *http.Request) {
	s.serveOwnershipResolveLocal(w, r)
}

func (s *Server) serveOwnershipResolveLocal(w http.ResponseWriter, r *http.Request) {
	s.serveCodeownersOwnershipLocalAs(w, r, true)
}

func (s *Server) serveVaultInventoryLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveDocumentationSearchLocal(w http.ResponseWriter, r *http.Request) {
	s.serveFindingsLocalAs(w, r, true, true, false)
}

func (s *Server) serveWorkItemsListRouted(w http.ResponseWriter, r *http.Request) {
	s.serveWorkItemsListLocal(w, r)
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
	s.serveWorkItemDetailLocal(w, r)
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
