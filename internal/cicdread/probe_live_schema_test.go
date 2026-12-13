// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package cicdread

// cicdProbeReadModelDDL seeds the two migration 497 current-state tables
// (internal/storage/postgres/migrations/497_supply_chain_read_models.sql at
// the pinned parent) that GET /api/v0/ci-cd/runs and
// GET /api/v0/ci-cd/deployments read. Every column the migration defines is
// present, so the probe sees the real shape and the write-side bookkeeping
// columns (generation_id, fencing_token, updated_at) exist to be refused. The
// ingestion_scopes foreign key is dropped: it constrains writes, not the
// reader's grants.
const cicdProbeReadModelDDL = `
CREATE TABLE public.cicd_runs_current (
	scope_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	run_id TEXT NOT NULL,
	run_attempt TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	fencing_token BIGINT NOT NULL DEFAULT 0,
	fact_id TEXT NOT NULL DEFAULT '',
	run_number TEXT NOT NULL DEFAULT '',
	repository_id TEXT NOT NULL DEFAULT '',
	provider_repository_id TEXT NOT NULL DEFAULT '',
	workflow_name TEXT NOT NULL DEFAULT '',
	workflow_id TEXT NOT NULL DEFAULT '',
	workflow_path TEXT NOT NULL DEFAULT '',
	event TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	result TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT '',
	commit_sha TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT '',
	actor TEXT NOT NULL DEFAULT '',
	triggering_actor TEXT NOT NULL DEFAULT '',
	url TEXT NOT NULL DEFAULT '',
	started_at TIMESTAMPTZ NULL,
	provider_updated_at TIMESTAMPTZ NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (scope_id, provider, run_id, run_attempt)
);
CREATE TABLE public.cicd_deployments_current (
	scope_id TEXT NOT NULL,
	provider TEXT NOT NULL,
	deployment_id TEXT NOT NULL,
	generation_id TEXT NOT NULL,
	fencing_token BIGINT NOT NULL DEFAULT 0,
	fact_id TEXT NOT NULL DEFAULT '',
	repository_id TEXT NOT NULL DEFAULT '',
	environment TEXT NOT NULL DEFAULT '',
	original_environment TEXT NOT NULL DEFAULT '',
	commit_sha TEXT NOT NULL DEFAULT '',
	branch TEXT NOT NULL DEFAULT '',
	task TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT '',
	status_id TEXT NOT NULL DEFAULT '',
	production_environment BOOLEAN NULL,
	transient_environment BOOLEAN NULL,
	environment_url TEXT NOT NULL DEFAULT '',
	log_url TEXT NOT NULL DEFAULT '',
	provider_created_at TIMESTAMPTZ NULL,
	provider_updated_at TIMESTAMPTZ NULL,
	observed_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (scope_id, provider, deployment_id)
);
`
