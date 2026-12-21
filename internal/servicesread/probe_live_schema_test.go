// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package servicesread

// liveSupplyChainPostureDDL seeds the eight tables the service-story
// supply-chain posture enrichment reads (eshu-hq/eshu#12259), with every
// column their migrations define at the pinned parent, so the probe sees the
// real shape and ungranted columns exist to be refused:
//
//   - sbom_components_current and security_scanning_alerts_current:
//     497_supply_chain_read_models.sql.
//   - security_scanning_alert_coverage_current:
//     534_security_scanning_alert_coverage_current.sql.
//   - supply_chain_impact_finding_supports, ..._backfill, and ..._dirty:
//     338_supply_chain_impact_finding_supports.sql plus the columns 348
//     (backfill verify cursor), 350 (stable_fact_key), 362 (key_presence),
//     408 (owner_scope_id), and 537 (known_exploited) add.
//   - scanner_image_result_fact_associations and
//     scanner_image_result_fact_classifications:
//     241a_scanner_typed_source_and_results.sql.
//
// Foreign keys to tables this scratch schema does not carry (or carries
// without a primary key) are dropped: they constrain writes, not the
// reader's grants.
const liveSupplyChainPostureDDL = `
CREATE TABLE public.sbom_components_current (
    scope_id TEXT NOT NULL, document_id TEXT NOT NULL, component_key TEXT NOT NULL,
    generation_id TEXT NOT NULL, fencing_token BIGINT NOT NULL DEFAULT 0,
    fact_id TEXT NOT NULL DEFAULT '', component_id TEXT NOT NULL DEFAULT '',
    purl TEXT NOT NULL DEFAULT '', package_name TEXT NOT NULL DEFAULT '',
    ecosystem TEXT NOT NULL DEFAULT '', version TEXT NOT NULL DEFAULT '',
    licenses TEXT[] NOT NULL DEFAULT '{}'::text[], package_id TEXT NOT NULL DEFAULT '',
    cpe TEXT NOT NULL DEFAULT '', component_type TEXT NOT NULL DEFAULT '',
    dependency_scope TEXT NOT NULL DEFAULT '', supplier_name TEXT NOT NULL DEFAULT '',
    subject_digest TEXT NOT NULL DEFAULT '', repository_ids TEXT[] NOT NULL DEFAULT '{}'::text[],
    workload_ids TEXT[] NOT NULL DEFAULT '{}'::text[], observed_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope_id, document_id, component_key)
);
CREATE TABLE public.security_scanning_alerts_current (
    scope_id TEXT NOT NULL, alert_kind TEXT NOT NULL, provider TEXT NOT NULL DEFAULT '',
    repository_id TEXT NOT NULL, alert_key TEXT NOT NULL, generation_id TEXT NOT NULL,
    fencing_token BIGINT NOT NULL DEFAULT 0, fact_id TEXT NOT NULL DEFAULT '',
    provider_repository_id TEXT NOT NULL DEFAULT '', repository_name TEXT NOT NULL DEFAULT '',
    provider_alert_id TEXT NOT NULL DEFAULT '', provider_alert_number BIGINT NULL,
    state TEXT NOT NULL DEFAULT '', severity TEXT NOT NULL DEFAULT '',
    rule_id TEXT NOT NULL DEFAULT '', rule_name TEXT NOT NULL DEFAULT '',
    rule_severity TEXT NOT NULL DEFAULT '', cwes TEXT[] NOT NULL DEFAULT '{}'::text[],
    tool_name TEXT NOT NULL DEFAULT '', tool_version TEXT NOT NULL DEFAULT '',
    category TEXT NOT NULL DEFAULT '', dismissed_reason TEXT NOT NULL DEFAULT '',
    secret_type TEXT NOT NULL DEFAULT '', secret_type_display_name TEXT NOT NULL DEFAULT '',
    validity TEXT NOT NULL DEFAULT '', resolution TEXT NOT NULL DEFAULT '',
    push_protection_bypassed BOOLEAN NULL, publicly_leaked BOOLEAN NULL, multi_repo BOOLEAN NULL,
    location_type TEXT NOT NULL DEFAULT '', file_path TEXT NOT NULL DEFAULT '',
    start_line BIGINT NULL, end_line BIGINT NULL, commit_sha TEXT NOT NULL DEFAULT '',
    ref TEXT NOT NULL DEFAULT '', source_url TEXT NOT NULL DEFAULT '',
    provider_created_at TIMESTAMPTZ NULL, provider_updated_at TIMESTAMPTZ NULL,
    closed_at TIMESTAMPTZ NULL, observed_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope_id, alert_kind, provider, repository_id, alert_key)
);
CREATE TABLE public.security_scanning_alert_coverage_current (
    scope_id TEXT NOT NULL, alert_kind TEXT NOT NULL, provider TEXT NOT NULL DEFAULT '',
    generation_id TEXT NOT NULL, fencing_token BIGINT NOT NULL DEFAULT 0,
    coverage_state TEXT NOT NULL, truncated BOOLEAN NOT NULL DEFAULT FALSE,
    pages_fetched BIGINT NULL, state_filter TEXT NOT NULL DEFAULT '',
    incomplete_reasons TEXT[] NOT NULL DEFAULT '{}'::text[],
    source_freshness TEXT NOT NULL DEFAULT '', observed_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope_id, alert_kind, provider)
);
CREATE TABLE public.supply_chain_impact_finding_supports (
    fact_id TEXT PRIMARY KEY, canonical_key TEXT NOT NULL, scope_id TEXT NOT NULL,
    generation_id TEXT NOT NULL, finding_id TEXT NOT NULL,
    has_payload_finding_id SMALLINT NOT NULL, priority_score INTEGER NOT NULL,
    source_confidence TEXT NOT NULL, suppression_state TEXT NOT NULL,
    impact_status TEXT NOT NULL DEFAULT '', ecosystem TEXT NOT NULL DEFAULT '',
    severity_bucket TEXT NOT NULL DEFAULT '', repository_id TEXT NOT NULL DEFAULT '',
    cve_id TEXT NOT NULL DEFAULT '', advisory_id TEXT NOT NULL DEFAULT '',
    package_id TEXT NOT NULL DEFAULT '', subject_digest TEXT NOT NULL DEFAULT '',
    image_ref TEXT NOT NULL DEFAULT '', priority_bucket TEXT NOT NULL DEFAULT '',
    detection_profile TEXT NOT NULL DEFAULT '', observed_version TEXT NOT NULL DEFAULT '',
    match_reason TEXT NOT NULL DEFAULT '', payload JSONB NOT NULL,
    stable_fact_key TEXT, key_presence SMALLINT NOT NULL DEFAULT 0,
    owner_scope_id TEXT NOT NULL DEFAULT '',
    known_exploited BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE TABLE public.supply_chain_impact_finding_supports_backfill (
    marker_name TEXT PRIMARY KEY, contract_version INTEGER NOT NULL,
    cursor_scope_id TEXT NOT NULL DEFAULT '', cursor_generation_id TEXT NOT NULL DEFAULT '',
    cursor_fact_id TEXT NOT NULL DEFAULT '', sweeps INTEGER NOT NULL DEFAULT 0,
    completed_at TIMESTAMPTZ, updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    verify_cursor_scope_id TEXT, verify_cursor_generation_id TEXT,
    verify_cursor_fact_id TEXT, verify_sweep INTEGER
);
CREATE TABLE public.supply_chain_impact_finding_supports_dirty (
    scope_id TEXT PRIMARY KEY, dirty_version BIGINT NOT NULL DEFAULT 1,
    marked_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE public.scanner_image_result_fact_associations (
    finding_fact_id TEXT PRIMARY KEY, publication_id TEXT NOT NULL,
    scan_scope_id TEXT NOT NULL, scan_generation_id TEXT NOT NULL,
    tenant_id TEXT NOT NULL, workspace_id TEXT NOT NULL
);
CREATE TABLE public.scanner_image_result_fact_classifications (
    finding_fact_id TEXT PRIMARY KEY,
    source_class TEXT NOT NULL CHECK (source_class IN ('derived','static')),
    lifecycle TEXT NOT NULL CHECK (lifecycle IN ('active','retracted','orphan')),
    scan_scope_id TEXT NOT NULL DEFAULT ''
);
INSERT INTO public.supply_chain_impact_finding_supports_backfill (marker_name, contract_version, completed_at)
VALUES ('live_proof_marker', 1, now());
`

// liveSupportsReadySQL is the retired readiness predicate of
// storagepostgres.SupplyChainImpactSupportsReady (retired in #12921:
// supports are unconditionally ready) with the marker name and
// contract version bound to the seeded row. The marker and dirty
// grants left the role with it, so the live proof asserts the
// predicate now fails closed with SQLSTATE 42501 instead of
// serving.
const liveSupportsReadySQL = `
SELECT EXISTS (
        SELECT 1 FROM supply_chain_impact_finding_supports_backfill
        WHERE marker_name = $1 AND completed_at IS NOT NULL AND contract_version = $2
    )
    AND NOT EXISTS (
        SELECT 1 FROM supply_chain_impact_finding_supports_backfill WHERE contract_version > $2
    )
    AND NOT EXISTS (SELECT 1 FROM supply_chain_impact_finding_supports_dirty)`
