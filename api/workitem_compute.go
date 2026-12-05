// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"time"
)

const (
	// WorkItemEvidenceComputeEnvVar gates local compute on
	// GET /api/v0/work-items/evidence (#313). Default OFF.
	WorkItemEvidenceComputeEnvVar = "ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE"
	// WorkItemEvidenceRequestBudget bounds local compute execution on
	// GET /api/v0/work-items/evidence before answering a retryable 503.
	WorkItemEvidenceRequestBudget = 30 * time.Second
	workItemEvidencePath          = "/api/v0/work-items/evidence"
	workItemEvidenceRoute         = http.MethodGet + " " + workItemEvidencePath
)

// WorkItemEvidenceComputeEnabled reports whether
// ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE requests local compute ("1" or
// "true", trimmed, case-insensitive). Default OFF.
func WorkItemEvidenceComputeEnabled(getenv func(string) string) bool {
	return parseW8bComputeFlag(getenv, WorkItemEvidenceComputeEnvVar)
}

// WithWorkItemEvidenceCompute sets whether GET /api/v0/work-items/evidence
// routes to the local library instead of core.
func (s *Server) WithWorkItemEvidenceCompute(enabled bool) *Server {
	s.workItemEvidenceCompute = enabled
	return s
}

// WithWorkItemEvidenceHandler sets the coreserve library handler for
// GET /api/v0/work-items/evidence when the compute flag is on.
func (s *Server) WithWorkItemEvidenceHandler(h http.Handler) *Server {
	s.workItemEvidenceHandler = h
	return s
}

// WithWorkItemEvidenceDBReady sets whether the least-privilege work-item
// evidence pool is ready. When false, flag-ON calls answer a permanent
// local 503 before touching the library handler.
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

// serveWorkItemEvidenceRouted returns two textually separate closures for
// OFF and ON so static zero-core analysis sees no core sink behind ON.
func (s *Server) serveWorkItemEvidenceRouted() http.HandlerFunc {
	if s.workItemEvidenceCompute {
		return s.serveWorkItemEvidenceLocal
	}
	return s.serveW8bNarrowTerminated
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
