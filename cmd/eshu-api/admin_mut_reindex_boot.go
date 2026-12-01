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

// The reindex lane (eshu-hq/eshu-api#329): POST /api/v0/admin/reindex
// served locally by core's own handler through coreserve v0.4.1, dark by
// default behind ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE. Design record:
// docs/decisions/admin-mutations/329-reindex.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationReindex, wireReindex)
}

// reindexManifestFunc is the shape of adminMutationManifest: core's
// registry row for an operation, or false when the pinned coreserve lists
// none.
type reindexManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// reindexMountFunc is the shape of coreserve.MountAdminReindex.
type reindexMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// wireReindex is the production reindex wirer: wireReindexWith over core's
// registry and core's mount.
func wireReindex(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireReindexWith(deps, adminMutationManifest, coreserve.MountAdminReindex)
}

// wireReindexWith builds the reindex lane handler: mount's routes, behind
// core's RequireSharedPrincipal guard, over the lane's writer pool, the
// governance audit appender, and the lane instruments. Every piece is
// required (README "Lane gate": ON requires the audit appender, stricter
// than core's nil-disable), and both roles must pass the boot schema probe
// against core's manifests: the writer role against the reindex row of
// AdminMutationOperations, the audit role against
// GovernanceAuditAppendGrants. Anything absent or failed is a missing
// piece, so the lane answers the local 503 and never forwards. Only a
// manifest missing from the pinned coreserve registry refuses the boot.
func wireReindexWith(deps adminMutationBootDeps, manifestOf reindexManifestFunc, mount reindexMountFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationReindex
	manifest, ok := manifestOf(coreserve.AdminMutationReindex)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no reindex manifest")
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
		return nil, []string{"operation mount (coreserve.MountAdminReindex failed)"}, nil
	}
	return mux, nil, nil
}
