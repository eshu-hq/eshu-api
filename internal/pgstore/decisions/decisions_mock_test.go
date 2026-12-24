// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package decisionsstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
	"github.com/eshu-hq/eshu-api/internal/pgstore/fake"
)

// decisionTestDB is an in-memory mock of ExecQueryer that stores decisions
// and evidence for unit testing. It follows the same pattern as proofDomainDB.
type decisionTestDB struct {
	decisions map[string]ProjectionDecisionRow
	evidence  map[string]ProjectionDecisionEvidenceRow
}

func newDecisionTestDB() *decisionTestDB {
	return &decisionTestDB{
		decisions: make(map[string]ProjectionDecisionRow),
		evidence:  make(map[string]ProjectionDecisionEvidenceRow),
	}
}

func (database *decisionTestDB) ExecContext(_ context.Context, query string, args ...any) (sql.Result, error) {
	switch {
	case strings.Contains(query, "INSERT INTO projection_decisions"):
		row := ProjectionDecisionRow{
			DecisionID:       args[0].(string),
			DecisionType:     args[1].(string),
			RepositoryID:     args[2].(string),
			SourceRunID:      args[3].(string),
			WorkItemID:       args[4].(string),
			Subject:          args[5].(string),
			ConfidenceScore:  args[6].(float64),
			ConfidenceReason: args[7].(string),
			CreatedAt:        args[9].(time.Time),
		}
		if b, ok := args[8].([]byte); ok {
			var m map[string]any
			if err := json.Unmarshal(b, &m); err == nil {
				row.ProvenanceSummary = m
			}
		}
		database.decisions[row.DecisionID] = row
		return fake.Result{}, nil

	case strings.Contains(query, "INSERT INTO projection_decision_evidence"):
		factID := stringPtrFromAny(args[2])
		row := ProjectionDecisionEvidenceRow{
			EvidenceID:   args[0].(string),
			DecisionID:   args[1].(string),
			FactID:       factID,
			EvidenceKind: args[3].(string),
			CreatedAt:    args[5].(time.Time),
		}
		if b, ok := args[4].([]byte); ok {
			var m map[string]any
			if err := json.Unmarshal(b, &m); err == nil {
				row.Detail = m
			}
		}
		database.evidence[row.EvidenceID] = row
		return fake.Result{}, nil

	default:
		return nil, fmt.Errorf("unexpected exec query: %s", query)
	}
}

func (database *decisionTestDB) QueryContext(_ context.Context, query string, args ...any) (db.Rows, error) {
	switch {
	case strings.Contains(query, "FROM projection_decisions"):
		repoID := args[0].(string)
		runID := args[1].(string)
		var decisionType *string
		if s, ok := args[2].(string); ok && s != "" {
			decisionType = &s
		}
		limit := args[3].(int)
		if limit < 1 {
			limit = 1
		}
		offset := 0
		if len(args) > 4 {
			offset = args[4].(int)
		}

		var matched []ProjectionDecisionRow
		for _, d := range database.decisions {
			if d.RepositoryID != repoID || d.SourceRunID != runID {
				continue
			}
			if decisionType != nil && d.DecisionType != *decisionType {
				continue
			}
			matched = append(matched, d)
		}
		sort.Slice(matched, func(i, j int) bool {
			if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
				return matched[i].CreatedAt.Before(matched[j].CreatedAt)
			}
			return matched[i].DecisionID < matched[j].DecisionID
		})
		if offset > len(matched) {
			offset = len(matched)
		}
		matched = matched[offset:]
		if len(matched) > limit {
			matched = matched[:limit]
		}
		var rows [][]any
		for _, d := range matched {
			provBytes, _ := json.Marshal(d.ProvenanceSummary)
			rows = append(rows, []any{
				d.DecisionID,
				d.DecisionType,
				d.RepositoryID,
				d.SourceRunID,
				d.WorkItemID,
				d.Subject,
				d.ConfidenceScore,
				d.ConfidenceReason,
				provBytes,
				d.CreatedAt,
			})
		}
		return newDecisionRows(rows), nil

	case strings.Contains(query, "FROM projection_decision_evidence"):
		decisionID := args[0].(string)
		// Collect matching evidence, then sort by (created_at, evidence_id) to
		// match the real SQL ORDER BY and avoid map-iteration non-determinism.
		var matched []ProjectionDecisionEvidenceRow
		for _, e := range database.evidence {
			if e.DecisionID != decisionID {
				continue
			}
			matched = append(matched, e)
		}
		sort.Slice(matched, func(i, j int) bool {
			if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
				return matched[i].CreatedAt.Before(matched[j].CreatedAt)
			}
			return matched[i].EvidenceID < matched[j].EvidenceID
		})
		if len(matched) > MaxEvidenceRowsPerDecision+1 {
			matched = matched[:MaxEvidenceRowsPerDecision+1]
		}
		var rows [][]any
		for _, e := range matched {
			detailBytes, _ := json.Marshal(e.Detail)
			var factID any
			if e.FactID != nil {
				factID = *e.FactID
			}
			rows = append(rows, []any{
				e.EvidenceID,
				e.DecisionID,
				factID,
				e.EvidenceKind,
				detailBytes,
				e.CreatedAt,
			})
		}
		return newDecisionRows(rows), nil

	default:
		return nil, fmt.Errorf("unexpected query: %s", query)
	}
}

func stringPtrFromAny(v any) *string {
	if v == nil {
		return nil
	}
	s, ok := v.(string)
	if !ok {
		return nil
	}
	return &s
}

// decisionRows implements the Rows interface for decision test queries.
type decisionRows struct {
	data [][]any
	idx  int
}

func newDecisionRows(data [][]any) *decisionRows {
	return &decisionRows{data: data, idx: -1}
}

func (r *decisionRows) Next() bool {
	r.idx++
	return r.idx < len(r.data)
}

func (r *decisionRows) Scan(dest ...any) error {
	if r.idx < 0 || r.idx >= len(r.data) {
		return fmt.Errorf("scan out of range")
	}
	row := r.data[r.idx]
	if len(dest) != len(row) {
		return fmt.Errorf("scan: got %d dest, have %d cols", len(dest), len(row))
	}
	for i, val := range row {
		switch d := dest[i].(type) {
		case *string:
			if val == nil {
				*d = ""
			} else {
				*d = val.(string)
			}
		case *float64:
			*d = val.(float64)
		case *int:
			*d = val.(int)
		case *time.Time:
			*d = val.(time.Time)
		case *[]byte:
			if b, ok := val.([]byte); ok {
				*d = b
			}
		case *sql.NullString:
			if val == nil {
				d.Valid = false
			} else {
				d.String = val.(string)
				d.Valid = true
			}
		default:
			return fmt.Errorf("unsupported scan dest type %T", dest[i])
		}
	}
	return nil
}

func (r *decisionRows) Err() error   { return nil }
func (r *decisionRows) Close() error { return nil }
