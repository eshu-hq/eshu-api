// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package vulnerabilitystore

import "github.com/eshu-hq/eshu-api/internal/pgstore/db"

// NVDBaselineCheckpointStore provides read-only status queries over NVD
// baseline checkpoints and undrained generations.
type NVDBaselineCheckpointStore struct {
	database db.ExecQueryer
}

// NewNVDBaselineCheckpointStore returns an NVDBaselineCheckpointStore backed by database.
func NewNVDBaselineCheckpointStore(database db.ExecQueryer) NVDBaselineCheckpointStore {
	return NVDBaselineCheckpointStore{database: database}
}
