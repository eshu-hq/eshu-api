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

// The refinalize lane (eshu-hq/eshu-api#328): POST /api/v0/admin/refinalize
// served locally by core's own handler through coreserve v0.5.0, dark by
// default behind ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE. Design record:
// docs/decisions/admin-mutations/328-refinalize.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationRefinalize, wireRefinalize)
}

// refinalizeManifestFunc is the shape of adminMutationManifest: core's
// registry row for an operation, or false when the pinned coreserve lists
// none.
type refinalizeManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// refinalizeMountFunc is the shape of coreserve.MountAdminRefinalize.
type refinalizeMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// wireRefinalize is the production refinalize wirer: wireRefinalizeWith
// over core's registry and core's mount.
func wireRefinalize(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireRefinalizeWith(deps, adminMutationManifest, coreserve.MountAdminRefinalize)
}

// wireRefinalizeWith builds the refinalize lane handler: mount's routes,
// behind core's RequireSharedPrincipal guard, over the lane's writer pool
// and the lane instruments. Unlike every sibling wirer it never consults
// the Audit seam: core's MountAdminRefinalize ignores Audit and the
// operation appends no governance audit event, so a nil appender (or an
// absent audit DSN) still serves (README "Lane gate" does not apply here;
// the record mandates no appender). The only required pieces are the
// writer pool and a passing boot schema probe of the writer role against
// the refinalize row of AdminMutationOperations. Anything absent or failed
// is a missing piece, so the lane answers the local 503 and never
// forwards. Only a manifest missing from the pinned coreserve registry
// refuses the boot.
func wireRefinalizeWith(deps adminMutationBootDeps, manifestOf refinalizeManifestFunc, mount refinalizeMountFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationRefinalize
	manifest, ok := manifestOf(coreserve.AdminMutationRefinalize)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no refinalize manifest")
	}
	if deps.Writer == nil || deps.Probe == nil {
		return nil, []string{"admin mutation runtime (writer and probe seams)"}, nil
	}
	db, missing := deps.Writer(op)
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
	if err := mount(mux, coreserve.AdminMutationDeps{DB: db, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (coreserve.MountAdminRefinalize failed)"}, nil
	}
	return mux, nil, nil
}
