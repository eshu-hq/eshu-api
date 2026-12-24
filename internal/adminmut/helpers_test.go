// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"net/http"
	"slices"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

type liveScenario struct {
	mount func(*http.ServeMux, adminmut.Deps) error
}

var liveScenarios = map[adminmut.OperationID]liveScenario{
	adminmut.WorkflowRetireUnclaimed:      {mount: adminmut.MountWorkflowRetireUnclaimed},
	adminmut.Replay:                       {mount: adminmut.MountReplay},
	adminmut.Skip:                         {mount: adminmut.MountSkip},
	adminmut.DeadLetter:                   {mount: adminmut.MountDeadLetter},
	adminmut.Reopen:                       {mount: adminmut.MountReopen},
	adminmut.Backfill:                     {mount: adminmut.MountBackfill},
	adminmut.Refinalize:                   {mount: adminmut.MountRefinalize},
	adminmut.RecoverGenerations:           {mount: adminmut.MountRecoverGenerations},
	adminmut.Reindex:                      {mount: adminmut.MountReindex},
	adminmut.RepositoryRetirements:        {mount: adminmut.MountRepositoryRetirements},
	adminmut.ScopeRetirements:             {mount: adminmut.MountScopeRetirements},
	adminmut.CollectorFailuresAcknowledge: {mount: adminmut.MountCollectorFailuresAcknowledge},
	adminmut.NVDBaselineTripClose:         {mount: adminmut.MountNVDBaselineTripClose},
}

func scenarioCoverageGaps(ops []adminmut.Operation, scenarios map[adminmut.OperationID]liveScenario) (missing, extra []adminmut.OperationID) {
	seen := make(map[adminmut.OperationID]bool, len(ops))
	for _, op := range ops {
		seen[op.ID] = true
		if _, ok := scenarios[op.ID]; !ok {
			missing = append(missing, op.ID)
		}
	}
	for id := range scenarios {
		if !seen[id] {
			extra = append(extra, id)
		}
	}
	slices.Sort(missing)
	slices.Sort(extra)
	return missing, extra
}

func operationGrants(t *testing.T, id adminmut.OperationID) []adminmut.Grant {
	t.Helper()
	for _, op := range adminmut.Operations() {
		if op.ID == id {
			return op.Grants
		}
	}
	t.Fatalf("operation %q is not in Operations()", id)
	return nil
}
