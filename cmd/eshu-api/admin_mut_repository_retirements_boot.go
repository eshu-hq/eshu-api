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

// The repository-retirements lane (eshu-hq/eshu-api#333):
// POST /api/v0/admin/repository-retirements served locally by core's
// own handler through coreserve v0.5.0, dark by default behind
// ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE. Design record:
// docs/decisions/admin-mutations/333-repository-retirements.md.
func init() {
	registerAdminMutationWirer(api.AdminMutationRepositoryRetirements, wireRepositoryRetirements)
}

// repositoryRetirementsManifestFunc is the shape of
// adminMutationManifest: core's registry row for an operation, or false
// when the pinned coreserve lists none.
type repositoryRetirementsManifestFunc func(coreserve.AdminMutationOperationID) (coreserve.AdminMutationOperation, bool)

// repositoryRetirementsMountFunc is the shape of
// coreserve.MountAdminRepositoryRetirements.
type repositoryRetirementsMountFunc func(*http.ServeMux, coreserve.AdminMutationDeps) error

// repositoryRetirementsVersionFunc reads the writer database's
// server_version_num. The production seam runs one bounded catalog
// read; hermetic tests substitute fixed values and errors.
type repositoryRetirementsVersionFunc func(context.Context, *sql.DB) (int, error)

// repositoryRetirementsMinServerVersion is the D5 floor: below
// PostgreSQL 18 the manifest is silently insufficient (the
// cascade-queued invoker trigger fires as the calling role pre-18 and
// the boot probe cannot see the gap), so the lane refuses to serve.
// Core's residual recommends the satellite host check until the owner
// chooses a pre-18 manifest instead.
const repositoryRetirementsMinServerVersion = 180000

// repositoryRetirementsVersionTimeout bounds the D5 version read.
const repositoryRetirementsVersionTimeout = 5 * time.Second

// repositoryRetirementsServerVersion is the production D5 version
// seam: one bounded server_version_num read over the writer pool.
func repositoryRetirementsServerVersion(ctx context.Context, db *sql.DB) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, repositoryRetirementsVersionTimeout)
	defer cancel()
	var version int
	if err := db.QueryRowContext(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return 0, err
	}
	return version, nil
}

// wireRepositoryRetirements is the production repository-retirements
// wirer: wireRepositoryRetirementsWith over core's registry, core's
// mount, and the production version seam.
func wireRepositoryRetirements(deps adminMutationBootDeps) (http.Handler, []string, error) {
	return wireRepositoryRetirementsWith(deps, adminMutationManifest, coreserve.MountAdminRepositoryRetirements, repositoryRetirementsServerVersion)
}

// wireRepositoryRetirementsWith builds the repository-retirements lane
// handler: mount's routes, behind core's RequireSharedPrincipal guard,
// over the lane's writer pool, the governance audit appender, and the
// lane instruments. Every piece is required (README "Lane gate": ON
// requires the audit appender, stricter than core's nil-disable), and
// both roles must pass the boot schema probe against core's manifests:
// the writer role against the repository-retirements row of
// AdminMutationOperations, the audit role against
// GovernanceAuditAppendGrants. After the writer probe passes and before
// mounting, the D5 guard reads the writer database's major version and
// refuses anything below PostgreSQL 18. Anything absent or failed is a
// missing piece, so the lane answers the local 503 and never forwards.
// Only a manifest missing from the pinned coreserve registry refuses
// the boot.
func wireRepositoryRetirementsWith(deps adminMutationBootDeps, manifestOf repositoryRetirementsManifestFunc, mount repositoryRetirementsMountFunc, serverVersion repositoryRetirementsVersionFunc) (http.Handler, []string, error) {
	const op = api.AdminMutationRepositoryRetirements
	manifest, ok := manifestOf(coreserve.AdminMutationRepositoryRetirements)
	if !ok {
		return nil, nil, errors.New("the pinned coreserve registry lists no repository-retirements manifest")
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
	if err != nil || version < repositoryRetirementsMinServerVersion {
		return nil, []string{fmt.Sprintf("postgresql 18 (writer server_version_num %d, want >= %d)", version, repositoryRetirementsMinServerVersion)}, nil
	}
	var instruments *coreserve.Instruments
	if deps.Instruments != nil {
		instruments = deps.Instruments()
	}
	mux := http.NewServeMux()
	if err := mount(mux, coreserve.AdminMutationDeps{DB: db, Audit: appender, Instruments: instruments}); err != nil {
		return nil, []string{"operation mount (coreserve.MountAdminRepositoryRetirements failed)"}, nil
	}
	return mux, nil, nil
}
