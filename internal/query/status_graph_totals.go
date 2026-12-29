// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
	"errors"
	"fmt"
)

// Whole-graph totals for the index-status summary (#931 criterion 4). The
// definitions are the plain whole-graph counts a dashboard's /nodes and
// /relationships totals use: every node, every relationship, no label or
// type filter.
//
// Each count is its own bounded single-statement read, the same shape the
// ecosystem overview uses per label, so an empty label set cannot collapse
// the row and each backend answers one 0 row for an empty graph.
const (
	indexStatusNodeCountCypher         = "MATCH (n) RETURN count(n) AS node_count"
	indexStatusRelationshipCountCypher = "MATCH ()-[r]->() RETURN count(r) AS relationship_count"
)

// errIndexStatusGraphTotalsNoRow is the server fault recorded when a
// whole-graph count answers no row. A count query always returns exactly
// one row, so there is no backend error of its own.
var errIndexStatusGraphTotalsNoRow = errors.New("index status graph totals query returned no row")

// indexStatusGraphTotals reads the whole-graph node and relationship totals
// for the unscoped index-status payload. A nil graph answers nil without a
// read: the caller omits the graph block entirely rather than zero-filling
// a total nobody measured (#931). A configured graph that fails, or answers
// no row, returns the wrapped cause so the caller can surface the outage /
// deadline verdict instead of a silent zero.
func indexStatusGraphTotals(ctx context.Context, graph GraphQuery) (map[string]any, error) {
	if graph == nil {
		return nil, nil
	}
	nodeRow, err := graph.RunSingle(ctx, indexStatusNodeCountCypher, nil)
	if err != nil {
		return nil, fmt.Errorf("index status graph node count: %w", err)
	}
	if nodeRow == nil {
		return nil, fmt.Errorf("index status graph node count: %w", errIndexStatusGraphTotalsNoRow)
	}
	relRow, err := graph.RunSingle(ctx, indexStatusRelationshipCountCypher, nil)
	if err != nil {
		return nil, fmt.Errorf("index status graph relationship count: %w", err)
	}
	if relRow == nil {
		return nil, fmt.Errorf("index status graph relationship count: %w", errIndexStatusGraphTotalsNoRow)
	}
	return map[string]any{
		"node_count":         IntVal(nodeRow, "node_count"),
		"relationship_count": IntVal(relRow, "relationship_count"),
	}, nil
}
