// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"net/http"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// The nvd-baseline-trip-close lane (core eshu#11135/#13131, coreserve
// v0.9.26): POST /api/v0/admin/nvd-baseline-trip/close served locally by
// core's own handler through coreserve v0.9.26, dark by default behind
// ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE. The mount
// runs over PG-only AdminMutationDeps (writer pool, governance audit
// appender, and instruments; no graph handle, no admin_replay_requests,
// and no write triggers on vulnerability_nvd_baseline_trip_latches).
func init() {
	registerAdminMutationWirer(api.AdminMutationNVDBaselineTripClose, wireNVDBaselineTripClose)
}

// nvdBaselineTripCloseManifestFunc is the shape of adminMutationManifest:
// core's registry row for an operation, or false when the pinned coreserve
// lists none.
type nvdBaselineTripCloseManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// nvdBaselineTripCloseMountFunc is the shape of
// coreserve.MountAdminNVDBaselineTripClose.
type nvdBaselineTripCloseMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// wireNVDBaselineTripClose is the production nvd-baseline-trip-close
// wirer: wireNVDBaselineTripCloseWith over core's registry and mount.
func wireNVDBaselineTripClose(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireNVDBaselineTripCloseWith(deps, adminMutationManifest, coreserve.MountAdminNVDBaselineTripClose)
}

// wireNVDBaselineTripCloseWith builds the nvd-baseline-trip-close lane
// handler: mount's POST route behind core's RequireSharedPrincipal guard,
// over the lane's writer pool, the governance audit appender, and the lane
// instruments. Every piece is required (ON requires the audit appender,
// stricter than core's nil-disable), and both roles must pass the boot
// schema probe against core's manifests: the writer role against the
// nvd_baseline_trip_close row of AdminMutationOperations (3 rows, 19
// units), and the audit role against GovernanceAuditAppendGrants.
// Anything absent or failed is a missing piece, so the lane answers the
// local 503 and never forwards. Only a manifest missing from the pinned
// coreserve registry refuses the boot.
func wireNVDBaselineTripCloseWith(deps adminMutationBootDeps, manifestOf nvdBaselineTripCloseManifestFunc, mount nvdBaselineTripCloseMountFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationNVDBaselineTripClose
	manifest, ok := manifestOf(coreserve.AdminMutationNVDBaselineTripClose)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no nvd-baseline-trip-close manifest")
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
	var instruments *coreserve.Instruments
	if deps.Instruments != nil {
		instruments = deps.Instruments()
	}
	mux := http.NewServeMux()
	if err := mount(mux, coreserve.AdminMutationDeps{DB: db, Audit: appender, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (coreserve.MountAdminNVDBaselineTripClose failed)"}, nil
	}
	return mux, nil, nil
}
