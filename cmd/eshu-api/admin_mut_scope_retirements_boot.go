// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/api"
)

// The scope-retirements lane (eshu-hq/eshu-api#878, core
// eshu#12770/#13057/#13073): POST /api/v0/admin/scope-retirements and
// GET /api/v0/admin/scope-retirements/{id} served locally by core's own
// handler through coreserve v0.9.24, dark by default behind
// ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE. The mount
// registers the pair together over PG-only AdminMutationDeps (no graph
// handle: a confirmed request marks and fences tombstones in Postgres
// for the reducer lease runner to retract asynchronously), following
// the repository-retirements boot pattern (#333).
func init() {
	registerAdminMutationWirer(api.AdminMutationScopeRetirements, wireScopeRetirements)
}

// scopeRetirementsManifestFunc is the shape of adminMutationManifest:
// core's registry row for an operation, or false when the pinned
// coreserve lists none.
type scopeRetirementsManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// scopeRetirementsMountFunc is the shape of
// coreserve.MountAdminScopeRetirements.
type scopeRetirementsMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// scopeRetirementsVersionFunc reads the writer database's
// server_version_num. The production seam runs one bounded catalog
// read; hermetic tests substitute fixed values and errors.
type scopeRetirementsVersionFunc func(context.Context, *sql.DB) (int, error)

// scopeRetirementsMinServerVersion is the D5 floor, shared with the
// repository-retirements lane: below PostgreSQL 18 the manifest is
// silently insufficient (the cascade-queued invoker trigger fires as
// the calling role pre-18 and the boot probe cannot see the gap), so
// the lane refuses to serve.
const scopeRetirementsMinServerVersion = 180000

// scopeRetirementsVersionTimeout bounds the D5 version read.
const scopeRetirementsVersionTimeout = 5 * time.Second

// scopeRetirementsServerVersion is the production D5 version seam: one
// bounded server_version_num read over the writer pool.
func scopeRetirementsServerVersion(ctx context.Context, db *sql.DB) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, scopeRetirementsVersionTimeout)
	defer cancel()
	var version int
	if err := db.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// wireScopeRetirements is the production scope-retirements wirer:
// wireScopeRetirementsWith over core's registry, core's mount, and the
// production version seam.
func wireScopeRetirements(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireScopeRetirementsWith(deps, adminMutationManifest, coreserve.MountAdminScopeRetirements, scopeRetirementsServerVersion)
}

// wireScopeRetirementsWith builds the scope-retirements lane handler:
// mount's POST and GET routes, behind core's RequireSharedPrincipal
// guard, over the lane's writer pool, the governance audit appender,
// and the lane instruments. Every piece is required (README "Lane
// gate": ON requires the audit appender, stricter than core's
// nil-disable), and both roles must pass the boot schema probe against
// core's manifests: the writer role against the scope-retirements row
// of AdminMutationOperations, the audit role against
// GovernanceAuditAppendGrants. After the writer probe passes and
// before mounting, the D5 guard reads the writer database's major
// version and refuses anything below PostgreSQL 18. Anything absent or
// failed is a missing piece, so the lane answers the local 503 and
// never forwards. Only a manifest missing from the pinned coreserve
// registry refuses the boot.
func wireScopeRetirementsWith(deps adminMutationBootDeps, manifestOf scopeRetirementsManifestFunc, mount scopeRetirementsMountFunc, serverVersion scopeRetirementsVersionFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationScopeRetirements
	manifest, ok := manifestOf(coreserve.AdminMutationScopeRetirements)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no scope-retirements manifest")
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
	version, err := serverVersion(context.Background(), db)
	if err != nil || version < scopeRetirementsMinServerVersion {
		return nil, []string{fmt.Sprintf("postgresql 18 (writer server_version_num %d, want >= %d)", version, scopeRetirementsMinServerVersion)}, nil
	}
	var instruments *coreserve.Instruments
	if deps.Instruments != nil {
		instruments = deps.Instruments()
	}
	mux := http.NewServeMux()
	if err := mount(mux, coreserve.AdminMutationDeps{DB: db, Audit: appender, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (coreserve.MountAdminScopeRetirements failed)"}, nil
	}
	return mux, nil, nil
}
