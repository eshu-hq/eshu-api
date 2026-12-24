// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package decisionsstore

import "time"

// ProjectionDecisionRow is one persisted projection decision.
type ProjectionDecisionRow struct {
	DecisionID        string
	DecisionType      string
	RepositoryID      string
	SourceRunID       string
	WorkItemID        string
	Subject           string
	ConfidenceScore   float64
	ConfidenceReason  string
	ProvenanceSummary map[string]any
	CreatedAt         time.Time
}

// ProjectionDecisionEvidenceRow is one evidence record attached to a persisted
// projection decision.
type ProjectionDecisionEvidenceRow struct {
	EvidenceID   string
	DecisionID   string
	FactID       *string
	EvidenceKind string
	Detail       map[string]any
	CreatedAt    time.Time
}
