// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

const (
	// WorkItemEvidenceRequestBudget bounds local compute execution on
	// GET /api/v0/work-items/evidence before answering a retryable 503.
	WorkItemEvidenceRequestBudget = 30 * time.Second
	workItemEvidencePath          = "/api/v0/work-items/evidence"
	workItemEvidenceRoute         = http.MethodGet + " " + workItemEvidencePath
)

// WithWorkItemEvidenceHandler sets the coreserve library handler for
// GET /api/v0/work-items/evidence.
func (s *Server) WithWorkItemEvidenceHandler(h http.Handler) *Server {
	s.workItemEvidenceHandler = h
	return s
}

// WithWorkItemEvidenceDBReady sets whether the least-privilege work-item
// evidence pool is ready. When false, calls answer a permanent local
// 503 before touching the library handler.
func (s *Server) WithWorkItemEvidenceDBReady(ready bool) *Server {
	s.workItemEvidenceDBReady = ready
	return s
}

// WithWorkItemEvidenceBudget overrides WorkItemEvidenceRequestBudget for
// testing timeout behavior deterministically. Non-positive restores default.
func (s *Server) WithWorkItemEvidenceBudget(budget time.Duration) *Server {
	s.workItemEvidenceBudget = budget
	return s
}

// serveWorkItemEvidenceRouted returns the local compute handler for
// GET /api/v0/work-items/evidence.
func (s *Server) serveWorkItemEvidenceRouted() http.HandlerFunc {
	return s.serveWorkItemEvidenceLocal
}

func (s *Server) serveWorkItemEvidenceLocal(w http.ResponseWriter, r *http.Request) {
	s.serveWorkItemEvidenceLocalAs(w, r, true)
}

func (s *Server) serveWorkItemEvidenceLocalAs(w http.ResponseWriter, r *http.Request, allScopes bool) {
	budget := s.workItemEvidenceBudget
	if budget <= 0 {
		budget = WorkItemEvidenceRequestBudget
	}
	s.serveW8bPGLocalAs(w, r, allScopes, w8bPGConfig{
		routePath:      workItemEvidencePath,
		method:         http.MethodGet,
		handler:        s.workItemEvidenceHandler,
		dbReady:        s.workItemEvidenceDBReady,
		budget:         budget,
		unreadyMessage: "work-item evidence reader store is unconfigured",
	})
}
