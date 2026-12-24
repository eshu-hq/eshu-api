// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"net/http"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
	localtelemetry "github.com/eshu-hq/eshu-api/internal/telemetry"

	"github.com/eshu-hq/eshu-api/api"
)

// The workflow_retire_unclaimed lane (eshu-hq/eshu-api#336): POST
// /api/v0/admin/workflow-retire-unclaimed served locally by core's own
// handler through coreserve v0.3.0, dark by default behind
// the local admin mutation lane. Design record:
// docs/decisions/admin-mutations/336-workflow-retire-unclaimed.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationWorkflowRetireUnclaimed, wireWorkflowRetireUnclaimed)
}

// mountWorkflowRetireUnclaimed is core's per-route mount. It is a
// variable so a hermetic test can observe the mount inputs; production
// never reassigns it.
var mountWorkflowRetireUnclaimed = adminmut.MountWorkflowRetireUnclaimed

// wireWorkflowRetireUnclaimed builds the lane handler: core's mount, behind
// core's RequireSharedPrincipal guard, over the lane's writer pool, the
// governance audit appender, and the lane instruments. Every piece is
// required (README "Lane gate": ON requires the audit appender, stricter
// than core's nil-disable), and both roles must pass the boot schema probe
// against core's manifests: the writer role against the
// AdminMutationOperations row, the audit role against
// GovernanceAuditAppendGrants. Anything absent or failed is a missing
// piece, so the lane answers the local 503 and never forwards. Only a
// manifest missing from the pinned coreserve registry refuses the boot.
func wireWorkflowRetireUnclaimed(deps adminMutationBootDeps) (http.Handler, []string, error) {
	const op = api.AdminMutationWorkflowRetireUnclaimed
	manifest, ok := adminMutationManifest(adminmut.WorkflowRetireUnclaimed)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no workflow_retire_unclaimed manifest")
	}
	if deps.Writer == nil || deps.Audit == nil || deps.Probe == nil {
		return nil, []string{"admin mutation runtime (writer, audit, and probe seams)"}, nil
	}
	db, missing := deps.Writer(op)
	appender, auditMissing := deps.Audit()
	missing = append(missing, auditMissing...)
	if appender == nil && len(auditMissing) == 0 {
		missing = append(missing, "governance audit appender")
	}
	if db != nil {
		missing = append(missing, deps.Probe(context.Background(), string(op)+" writer", db, manifest.Grants)...)
	}
	if len(missing) > 0 {
		return nil, missing, nil
	}
	var instruments *localtelemetry.Instruments
	if deps.Instruments != nil {
		instruments = deps.Instruments()
	}
	mux := http.NewServeMux()
	if err := mountWorkflowRetireUnclaimed(mux, adminmut.Deps{DB: db, Audit: appender, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (adminmut.MountWorkflowRetireUnclaimed failed)"}, nil
	}
	return mux, nil, nil
}
