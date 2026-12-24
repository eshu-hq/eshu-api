// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package gomodulesread

import (
	"time"

	"github.com/eshu-hq/eshu-api/internal/pgstore/gofence"
)

// HolderReopener and GoEvidenceLockObserver alias pgstore/gofence hooks.
type (
	HolderReopener         = gofence.HolderReopener
	GoEvidenceLockObserver = gofence.GoEvidenceLockObserver
)

// GoModulePageSize is the most candidate repositories one reconcile pass reads.
const GoModulePageSize = 256

// GoModuleRepository describes one Go-module repository candidate.
type GoModuleRepository struct {
	RepositoryID         string
	RemoteURL            string
	SourceCommitSHA      string
	HasGoEvidence        bool
	EvidenceGenerationID string
	EvidenceCommitSHA    string
	EvidenceLeftAt       time.Time
}

// GoModuleRepositoryFilter configures one paginated read of Go-module candidates.
type GoModuleRepositoryFilter struct {
	RunID          string
	RotationBucket int64
	PageSize       int
}

// GoModuleRepositoryPage is one rotation page of Go-module candidates.
type GoModuleRepositoryPage struct {
	AlreadyPlanned  bool
	Repositories    []GoModuleRepository
	Candidates      int
	EvidenceOnly    int
	TotalCandidates int
	Slot            int
	SlotCount       int
}

// GoModulePageWindow returns the slot a rotation bucket selects and the slot count.
func GoModulePageWindow(bucket int64, total, pageSize int) (slot, slotCount int) {
	if total <= 0 || pageSize <= 0 {
		return 0, 1
	}
	slotCount = (total + pageSize - 1) / pageSize
	return int(max(bucket, 0) % int64(slotCount)), slotCount
}
