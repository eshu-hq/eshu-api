// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphownerread

import (
	"context"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/pgstore/db"
)

// CloudResourceOriginInputsKey names the graph_node_owner_backfill_state
// marker for the cloud_resource_origin_inputs materializer.
const CloudResourceOriginInputsKey = "cloud_resource_origin_inputs:v1"

// CloudResourceOriginInputsComplete reports whether the cloud_resource_origin_inputs
// backfill marker is recorded.
func CloudResourceOriginInputsComplete(ctx context.Context, queryer db.Queryer) (bool, error) {
	if queryer == nil {
		return false, fmt.Errorf("cloud resource origin inputs queryer is required")
	}
	rows, err := queryer.QueryContext(ctx, isGraphNodeOwnerBackfillCompleteSQL, CloudResourceOriginInputsKey)
	if err != nil {
		return false, fmt.Errorf("check cloud resource origin inputs completion: %w", err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return false, rows.Err()
	}
	var complete bool
	if err := rows.Scan(&complete); err != nil {
		return false, fmt.Errorf("scan cloud resource origin inputs completion: %w", err)
	}
	return complete, nil
}
