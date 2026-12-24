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

// The collector_failures_acknowledge lane (eshu-hq/eshu-api#320): POST
// /api/v0/admin/collector-failures/acknowledge served locally by core's own
// handler through coreserve v0.3.0, dark by default behind
// the local admin mutation lane. Design
// record: docs/decisions/admin-mutations/320-collector-failures-acknowledge.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationCollectorFailuresAcknowledge, wireCollectorFailuresAcknowledge)
}

// mountCollectorFailuresAcknowledge is core's per-route mount. It is a
// variable so a hermetic test can observe the mount inputs; production
// never reassigns it.
var mountCollectorFailuresAcknowledge = adminmut.MountCollectorFailuresAcknowledge

// wireCollectorFailuresAcknowledge builds the lane handler: core's mount,
// behind core's RequireSharedPrincipal guard, over the lane's writer pool,
// the governance audit appender, and the lane instruments. Core's mount
// builds its own projected acknowledgement store and the shared
// admin_replay_requests ledger over that one pool, so there is no store to
// wire here. Every piece is required (README "Lane gate": ON requires the
// audit appender, stricter than core's nil-disable), and both roles must
// pass the boot schema probe against core's manifests: the writer role
// against the AdminMutationOperations row, the audit role against
// GovernanceAuditAppendGrants. Anything absent or failed is a missing
// piece, so the lane answers the local 503 and never forwards. Only a
// manifest missing from the pinned coreserve registry refuses the boot.
func wireCollectorFailuresAcknowledge(deps adminMutationBootDeps) (http.Handler, []string, error) {
	const op = api.AdminMutationCollectorFailuresAcknowledge
	manifest, ok := adminMutationManifest(adminmut.CollectorFailuresAcknowledge)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no collector_failures_acknowledge manifest")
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
	if err := mountCollectorFailuresAcknowledge(mux, adminmut.Deps{DB: db, Audit: appender, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (adminmut.MountCollectorFailuresAcknowledge failed)"}, nil
	}
	return mux, nil, nil
}
