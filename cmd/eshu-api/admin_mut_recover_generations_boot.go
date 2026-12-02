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

// The recover-generations lane (eshu-hq/eshu-api#327): POST
// /api/v0/admin/recover-generations served locally by core's own handler
// through coreserve v0.6.1, dark by default behind
// ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE. Design record:
// docs/decisions/admin-mutations/327-recover-generations.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationRecoverGenerations, wireRecoverGenerations)
}

// recoverGenerationsManifestFunc is the shape of adminMutationManifest:
// core's registry row for an operation, or false when the pinned coreserve
// lists none.
type recoverGenerationsManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// recoverGenerationsMountFunc is the shape of
// coreserve.MountAdminRecoverGenerations.
type recoverGenerationsMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// wireRecoverGenerations is the production recover-generations wirer:
// wireRecoverGenerationsWith over core's registry and core's mount.
func wireRecoverGenerations(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireRecoverGenerationsWith(deps, adminMutationManifest, coreserve.MountAdminRecoverGenerations)
}

// wireRecoverGenerationsWith builds the recover-generations lane handler:
// mount's routes, behind core's RequireSharedPrincipal guard, over the
// lane's writer pool, the governance audit appender, and the lane
// instruments. Every piece is required (README "Lane gate": ON requires
// the audit appender for this auditing operation), and both roles must
// pass the boot schema probe against core's manifests: the writer role
// against the recover-generations row of AdminMutationOperations, the
// audit role against GovernanceAuditAppendGrants. Anything absent or
// failed is a missing piece, so the lane answers the local 503 and never
// forwards. Only a manifest missing from the pinned coreserve registry
// refuses the boot.
func wireRecoverGenerationsWith(deps adminMutationBootDeps, manifestOf recoverGenerationsManifestFunc, mount recoverGenerationsMountFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationRecoverGenerations
	manifest, ok := manifestOf(coreserve.AdminMutationRecoverGenerations)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no recover_generations manifest")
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
		return nil, []string{"operation mount (coreserve.MountAdminRecoverGenerations failed)"}, nil
	}
	return mux, nil, nil
}
