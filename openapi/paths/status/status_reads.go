// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

// collectorsListSchema is the listCollectors 200-response schema shared by
// the canonical collector status route and its legacy alias. Both mux to
// query.status listCollectors, so the alias carries the identical payload;
// a single const keeps the two fragments from drifting.
const collectorsListSchema = `{
                  "type": "object",
                  "properties": {
                    "version": {"type": "string", "description": "Server build version. Owner: query.status listCollectors."},
                    "collectors": {
                      "type": "array",
                      "description": "Collector runtime status rows. Owner: query.status listCollectors.",
                      "items": {
                        "type": "object",
                        "description": "One collector runtime row. Owner: query.status listCollectors.",
                        "properties": {
                          "instance_id": {"type": "string", "description": "Collector instance id. Owner: query.status listCollectors."},
                          "collector_kind": {"type": "string", "description": "Collector kind. Owner: query.status listCollectors."},
                          "mode": {"type": "string", "description": "Collector mode. Owner: query.status listCollectors."},
                          "runtime_mode": {"type": "string", "description": "Collector runtime mode. Owner: query.status listCollectors."},
                          "status_category": {
                            "type": "string",
                            "enum": ["coordinator_managed", "direct_mode", "profile_gated", "disabled", "unregistered"],
                            "description": "Registration classification. Owner: query.status listCollectors."
                          },
                          "coordinator_registered": {"type": "boolean", "description": "Whether the workflow coordinator registered this instance. Owner: query.status listCollectors."},
                          "enabled": {"type": "boolean", "description": "Whether the collector is enabled. Owner: query.status listCollectors."},
                          "bootstrap": {"type": "boolean", "description": "Whether the collector runs in bootstrap mode. Present only on the unscoped shape. Owner: query.status listCollectors."},
                          "claims_enabled": {"type": "boolean", "description": "Whether the collector accepts claims. Owner: query.status listCollectors."},
                          "display_name": {"type": "string", "description": "Collector display name. Present only on the unscoped shape. Owner: query.status listCollectors."},
                          "evidence_sources": {"type": "array", "items": {"type": "string"}, "description": "Evidence sources backing this collector. Owner: query.status listCollectors."},
                          "source_systems": {"type": "array", "items": {"type": "string"}, "description": "Source systems this collector reads. Owner: query.status listCollectors."},
                          "observation_count": {"type": "integer", "description": "Observations backing this row. Owner: query.status listCollectors."},
                          "last_observed_at": {"type": "string", "format": "date-time", "nullable": true, "description": "When the collector was last observed. Present only on the unscoped shape. Owner: query.status listCollectors."},
                          "updated_at": {"type": "string", "format": "date-time", "nullable": true, "description": "When the collector row was last updated. Present only on the unscoped shape. Owner: query.status listCollectors."},
                          "deactivated_at": {"type": "string", "format": "date-time", "nullable": true, "description": "When the collector was deactivated; null while active. Present only on the unscoped shape. Owner: query.status listCollectors."},
                          "collector_count": {"type": "integer", "description": "Instances folded into this per-kind row. Present only on the scoped per-kind aggregate shape. Owner: query.status listCollectors."},
                          "coordinator_registered_count": {"type": "integer", "description": "Registered instances folded into this per-kind row. Present only on the scoped per-kind aggregate shape. Owner: query.status listCollectors."},
                          "enabled_count": {"type": "integer", "description": "Enabled instances folded into this per-kind row. Present only on the scoped per-kind aggregate shape. Owner: query.status listCollectors."},
                          "bootstrap_count": {"type": "integer", "description": "Bootstrap-mode instances folded into this per-kind row. Present only on the scoped per-kind aggregate shape. Owner: query.status listCollectors."},
                          "claims_enabled_count": {"type": "integer", "description": "Claims-accepting instances folded into this per-kind row. Present only on the scoped per-kind aggregate shape. Owner: query.status listCollectors."},
                          "health": {"type": "string", "description": "Collector health. Owner: query.status listCollectors."},
                          "detail": {"type": "string", "description": "Human-readable collector detail. Owner: query.status listCollectors."},
                          "last_failure_class": {"type": "string", "enum": ["analyzer_failed", "archived", "attempt_budget_exhausted", "auth_denied", "collect_failure", "commit_failed", "commit_failure", "cpu_limit_exceeded", "deleted", "expired_lease_budget_exhausted", "extension_defined", "fact_limit_exceeded", "file_limit_exceeded", "ghsa_cache_replay", "ghsa_covered_through_out_of_range", "ghsa_window_held", "ghsa_window_no_progress", "ghsa_window_unarmed", "identity_mismatch", "input_limit_exceeded", "invalid_claim", "invalid_result", "launch_failure", "memory_limit_exceeded", "non_retryable", "not_found", "nvd_baseline_seed_rollback", "nvd_baseline_window_writer_armed", "operator_retired_unclaimed", "permission_denied", "permission_hidden", "rate_limited", "registry_auth_denied", "registry_canceled", "registry_metadata_too_large", "registry_not_found", "registry_rate_limited", "registry_retryable_failure", "registry_terminal_failure", "retryable", "run_age_bound_exceeded", "source_state_record", "source_unavailable", "stale_fence", "status_record", "target_unavailable", "terminal", "timeout", "unsupported_permission", "unsupported_target", "waiting_on_git_generation", "unknown"], "description": "Bounded class of the newest unresolved terminal fetch failure; present only with last_failure_terminal. Owner: query.status listCollectors."},
                          "last_failure_operation": {"type": "string", "description": "Bounded snake_case operation token of that failure, or unknown. Owner: query.status listCollectors."},
                          "last_failure_terminal": {"type": "boolean", "description": "Whether the newest failure is terminal. Owner: query.status listCollectors."},
                          "last_failure_at": {"type": "string", "format": "date-time", "description": "When that failure became terminal; present only with last_failure_terminal. Owner: query.status listCollectors."},
                          "acknowledged_failure": {
                            "type": "object",
                            "description": "An operator-acknowledged terminal failure (POST /api/v0/admin/collector-failures/acknowledge). Health reads at least partial, never healthy (a stale vulnerability source or a degraded failure on the same instance keeps the higher health); last_failure_* stays absent unless another scope has an unacknowledged failure. Bounded tokens and times only; the operator's reason is never returned here. Omitted when none. Owner: query.status listCollectors.",
                            "properties": {
                              "failure_class": {"type": "string", "enum": ["analyzer_failed", "archived", "attempt_budget_exhausted", "auth_denied", "collect_failure", "commit_failed", "commit_failure", "cpu_limit_exceeded", "deleted", "expired_lease_budget_exhausted", "extension_defined", "fact_limit_exceeded", "file_limit_exceeded", "ghsa_cache_replay", "ghsa_covered_through_out_of_range", "ghsa_window_held", "ghsa_window_no_progress", "ghsa_window_unarmed", "identity_mismatch", "input_limit_exceeded", "invalid_claim", "invalid_result", "launch_failure", "memory_limit_exceeded", "non_retryable", "not_found", "nvd_baseline_seed_rollback", "nvd_baseline_window_writer_armed", "operator_retired_unclaimed", "permission_denied", "permission_hidden", "rate_limited", "registry_auth_denied", "registry_canceled", "registry_metadata_too_large", "registry_not_found", "registry_rate_limited", "registry_retryable_failure", "registry_terminal_failure", "retryable", "run_age_bound_exceeded", "source_state_record", "source_unavailable", "stale_fence", "status_record", "target_unavailable", "terminal", "timeout", "unsupported_permission", "unsupported_target", "waiting_on_git_generation", "unknown"], "description": "Bounded failure class. Owner: query.status listCollectors."},
                              "failure_operation": {"type": "string", "description": "Bounded operation token. Owner: query.status listCollectors."},
                              "failed_at": {"type": "string", "format": "date-time", "description": "When the failure became terminal. Owner: query.status listCollectors."},
                              "acknowledged_at": {"type": "string", "format": "date-time", "description": "When the operator acknowledged the failure. Owner: query.status listCollectors."}
                            }
                          },
                          "denied_services": {"type": "array", "items": {"type": "string"}, "description": "Sorted deduplicated AWS services rejected by permission_denied or access_denied aws_warning facts; omitted when empty. Owner: query.status listCollectors."},
                          "skipped_services": {"type": "array", "items": {"type": "string"}, "description": "Sorted deduplicated AWS services reported in service_skipped or non-permission loader_failed (throttled, not_found, network_timeout, loader_error) aws_warning facts; omitted when empty. Owner: query.status listCollectors."},
                          "warning_count": {"type": "integer", "description": "Count of active aws_warning facts surfaced for this collector runtime; omitted when zero. Owner: query.status listCollectors."},
                          "warnings_truncated": {"type": "boolean", "description": "True when per-row active aws_warning rollups exceeded the per-row cap (256) and were truncated in newest-first order; omitted when false. Owner: query.status listCollectors."}
                        }
                      }
                    },
                    "count": {"type": "integer", "description": "Collector rows returned. Owner: query.status listCollectors."},
                    "collector_counts": ` + collectorCountsSchema + `,
                    "classification_basis": {"type": "string", "description": "What classified the rows. Owner: query.status listCollectors."},
                    "updated_at": {"type": "string", "format": "date-time", "nullable": true, "description": "When the snapshot was taken. Owner: query.status listCollectors."}
                  }
                }`

// Routes is the OpenAPI path fragment documenting the `/api/v0/*` routes.
// openapi.Spec concatenates it into the published document; keep it in
// lockstep with the handlers and docs/public/reference/http-api.md.
const StatusReads = `
    "/api/v0/status/pipeline": {
      "get": {
        "tags": ["status"],
        "summary": "Get pipeline status",
        "description": "Returns the full pipeline status report. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; a 503 without Retry-After means a configuration state: the status reader is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.pipeline_status.",
        "operationId": "getPipelineStatus",
        "responses": {
          "200": {
            "description": "Pipeline status",
            "content": {
              "application/json": {
                "schema": {"type": "object", "properties": {"active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"}, "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"}, "terraform_state_source": {"$ref": "#/components/schemas/TerraformStateSource"}}}
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/status/ingesters": {
      "get": {
        "tags": ["status"],
        "summary": "List ingesters",
        "description": "Returns known ingesters with basic health info.",
        "operationId": "listIngesters",
        "x-scoped-token-support": true,
        "parameters": [
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "default": 100, "minimum": 1, "maximum": 500}, "description": "Maximum ingester rows to return (1-500, default 100)."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0}, "description": "Zero-based ingester row offset for paging."}
        ],
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "200": {
            "description": "List of ingesters",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Known ingesters with basic health info. Owner: query.status listIngesters.",
                  "properties": {
                    "version": {"type": "string", "description": "Server build version. Owner: query.status listIngesters via buildinfo.AppVersion."},
                    "active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"},
                    "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"},
                    "ingesters": {"type": "array", "description": "Known ingesters with basic health info. Owner: query.status listIngesters.", "items": {"type": "object", "description": "One known ingester row. Owner: query.status listIngesters.", "required": ["name", "runtime_family", "aliases"], "properties": {"name": {"type": "string", "description": "Ingester name; the only known ingester is repository. Owner: query.status listIngesters."}, "runtime_family": {"type": "string", "description": "Runtime family; always ingester. Owner: query.status listIngesters."}, "aliases": {"type": "array", "description": "Accepted ingester name aliases (repository, bootstrap-index, repo-sync, workspace-index). Owner: query.status listIngesters.", "items": {"type": "string"}}, "health": {"type": "string", "description": "Ingester health state from the status report; present only when a status reader is configured. Owner: query.status listIngesters via report.Health.State."}, "queue_outstanding": {"type": "integer", "description": "Fact-work-item outstanding depth (pending+claimed+running+retrying), the same canonical headline /status/operations reports as queue.outstanding on one snapshot; excludes shared-projection pending intents, which domain_backlog_outstanding_total includes (#931). Present only when a status reader is configured. Owner: query.status listIngesters via report.Queue.Outstanding."}, "collector_instances": {"type": "integer", "description": "Registered collector instances from the status report (coordinator instances). A different universe from the collector-readiness entry count, which also lists known families with no configured instance (#931). Present only when a status reader is configured and the report carries a coordinator. Owner: query.status listIngesters."}, "domain_backlog_outstanding_total": {"type": "integer", "description": "Sum of outstanding over the complete domain backlog list (fact domains plus shared-projection pending intents), reconciled against queue_outstanding which counts fact work items only (#931). Present only when a status reader is configured. Owner: query.status listIngesters via domainBacklogTotals."}, "domain_backlog_in_flight_total": {"type": "integer", "description": "Sum of in_flight over the complete domain backlog list (fact claimed/running plus shared-projection live leases) (#931). Present only when a status reader is configured. Owner: query.status listIngesters via domainBacklogTotals."}}}},
                    "count": {"type": "integer", "description": "Ingesters returned. Owner: query.status listIngesters."},
                    "limit": {"type": "integer", "description": "Applied page limit (1-500, default 100). Owner: query.status listIngesters."},
                    "offset": {"type": "integer", "description": "Applied zero-based offset. Owner: query.status listIngesters."},
                    "truncated": {"type": "boolean", "description": "True when more ingesters exist past offset+count. Owner: query.status listIngesters."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: query.status listIngesters."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by query.status listIngesters via pagination.OffsetExact."}
                  }
                }
              }
            }
          }
        }
      }
    },
    "/api/v0/status/collectors": {
      "get": {
        "tags": ["status"],
        "summary": "List collectors",
        "description": "Returns collector runtime status classified by workflow coordinator registration, direct status evidence, and persisted source, reducer, or clean_scan fact evidence (active, non-stream-dropped zero-fact generations report health=observed with observation_count=0 and readiness blocker 'clean scan completed with zero facts'). An unresolved terminal fetch failure marks the instance health degraded and adds last_failure_class, last_failure_operation, last_failure_terminal, and last_failure_at. An operator can acknowledge a failure (POST /api/v0/admin/collector-failures/acknowledge): the instance then reads promotion_state partial with an acknowledged_failure object instead of degraded, and its health reads at least partial (never healthy): a stale vulnerability source or a degraded failure on the same instance keeps the higher health. Scoped callers receive only the per-kind health aggregate; last_failure_* fields are withheld from them. Each scoped row carries collector_kind, runtime_mode, status_category, and health plus the per-kind counts (collector_count, coordinator_registered_count, enabled_count, bootstrap_count, claims_enabled_count), evidence_sources, observation_count, last_observed_at, and updated_at; bootstrap, display_name, and deactivated_at stay unscoped-only. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; a 503 without Retry-After means a configuration state: the status reader is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.collector_status.",
        "operationId": "listCollectors",
        "x-scoped-token-support": true,
        "parameters": [
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "default": 100, "minimum": 1, "maximum": 500}, "description": "Maximum collector rows to return (1-500, default 100)."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0}, "description": "Zero-based collector row offset for paging."}
        ],
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "403": {"$ref": "#/components/responses/Forbidden"},
          "200": {
            "description": "List of collector runtimes",
            "content": {
              "application/json": {
                "schema": ` + collectorsListSchema + `
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/status/ingesters/{ingester}": {
      "get": {
        "tags": ["status"],
        "summary": "Get ingester status",
        "description": "Returns detailed status for a specific ingester. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; a 503 without Retry-After means a configuration state: the status reader is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.ingester_status.",
        "operationId": "getIngesterStatus",
        "x-scoped-token-support": true,
        "parameters": [
          {
            "name": "ingester",
            "in": "path",
            "required": true,
            "schema": {"type": "string"},
            "description": "Ingester name"
          }
        ],
        "responses": {
          "403": {"$ref": "#/components/responses/Forbidden"},
          "200": {
            "description": "Ingester status",
            "content": {
              "application/json": {
                "schema": {"type": "object", "description": "Detailed status for one ingester. Owner: query.status getIngesterStatus.", "properties": {
                  "version": {"type": "string", "description": "Server build version. Owner: query.status getIngesterStatus via buildinfo.AppVersion."},
                  "ingester": {"type": "string", "description": "Ingester name echoed from the path. Owner: query.status getIngesterStatus."},
                  "runtime_family": {"type": "string", "description": "Runtime family; always ingester. Owner: query.status getIngesterStatus."},
                  "health": ` + healthSchema + `,
                  "queue": ` + queueSnapshotSchema + `,
                  "coordinator": ` + coordinatorSchema + `,
                  "scope_activity": ` + scopeActivitySchema + `,
                  "stage_summaries": {"type": "array", "description": "Per-stage pipeline summaries. Owner: query.status getIngesterStatus via stageSummariesToSlice.", "items": ` + stageSummaryItemSchema + `},
                  "domain_backlogs": {"type": "array", "description": "Per-domain backlog aggregates with the blocked share. Owner: query.status getIngesterStatus via domainBacklogsToSlice.", "items": ` + domainBacklogItemSchema + `},
                  "active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"},
                  "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"}}}
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/ingesters": {
      "get": {
        "tags": ["status"],
        "summary": "List ingesters",
        "description": "Legacy compatibility alias for the Go-owned ingester status list. Serves the identical listIngesters payload as the canonical route.",
        "operationId": "listIngestersLegacy",
        "parameters": [
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "default": 100, "minimum": 1, "maximum": 500}, "description": "Maximum ingester rows to return (1-500, default 100)."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0}, "description": "Zero-based ingester row offset for paging."}
        ],
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "200": {
            "description": "List of ingesters",
            "content": {
              "application/json": {
                "schema": {
                  "type": "object",
                  "description": "Known ingesters with basic health info. Owner: query.status listIngesters.",
                  "properties": {
                    "version": {"type": "string", "description": "Server build version. Owner: query.status listIngesters via buildinfo.AppVersion."},
                    "active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"},
                    "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"},
                    "ingesters": {"type": "array", "description": "Known ingesters with basic health info. Owner: query.status listIngesters.", "items": {"type": "object", "description": "One known ingester row. Owner: query.status listIngesters.", "required": ["name", "runtime_family", "aliases"], "properties": {"name": {"type": "string", "description": "Ingester name; the only known ingester is repository. Owner: query.status listIngesters."}, "runtime_family": {"type": "string", "description": "Runtime family; always ingester. Owner: query.status listIngesters."}, "aliases": {"type": "array", "description": "Accepted ingester name aliases (repository, bootstrap-index, repo-sync, workspace-index). Owner: query.status listIngesters.", "items": {"type": "string"}}, "health": {"type": "string", "description": "Ingester health state from the status report; present only when a status reader is configured. Owner: query.status listIngesters via report.Health.State."}, "queue_outstanding": {"type": "integer", "description": "Fact-work-item outstanding depth (pending+claimed+running+retrying), the same canonical headline /status/operations reports as queue.outstanding on one snapshot; excludes shared-projection pending intents, which domain_backlog_outstanding_total includes (#931). Present only when a status reader is configured. Owner: query.status listIngesters via report.Queue.Outstanding."}, "collector_instances": {"type": "integer", "description": "Registered collector instances from the status report (coordinator instances). A different universe from the collector-readiness entry count, which also lists known families with no configured instance (#931). Present only when a status reader is configured and the report carries a coordinator. Owner: query.status listIngesters."}, "domain_backlog_outstanding_total": {"type": "integer", "description": "Sum of outstanding over the complete domain backlog list (fact domains plus shared-projection pending intents), reconciled against queue_outstanding which counts fact work items only (#931). Present only when a status reader is configured. Owner: query.status listIngesters via domainBacklogTotals."}, "domain_backlog_in_flight_total": {"type": "integer", "description": "Sum of in_flight over the complete domain backlog list (fact claimed/running plus shared-projection live leases) (#931). Present only when a status reader is configured. Owner: query.status listIngesters via domainBacklogTotals."}}}},
                    "count": {"type": "integer", "description": "Ingesters returned. Owner: query.status listIngesters."},
                    "limit": {"type": "integer", "description": "Applied page limit (1-500, default 100). Owner: query.status listIngesters."},
                    "offset": {"type": "integer", "description": "Applied zero-based offset. Owner: query.status listIngesters."},
                    "truncated": {"type": "boolean", "description": "True when more ingesters exist past offset+count. Owner: query.status listIngesters."},
                    "next_offset": {"type": ["integer", "null"], "description": "Next zero-based offset when truncated; null otherwise. Owner: query.status listIngesters."},
                    "pagination": {"$ref": "#/components/schemas/PaginationMetadata", "description": "Canonical pagination metadata emitted by query.status listIngesters via pagination.OffsetExact."}
                  }
                }
              }
            }
          }
        }
      }
    },
    "/api/v0/collectors": {
      "get": {
        "tags": ["status"],
        "summary": "List collectors",
        "description": "Legacy compatibility alias for collector runtime status. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; a 503 without Retry-After means a configuration state: the status reader is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.collector_status.",
        "operationId": "listCollectorsLegacy",
        "parameters": [
          {"name": "limit", "in": "query", "required": false, "schema": {"type": "integer", "default": 100, "minimum": 1, "maximum": 500}, "description": "Maximum collector rows to return (1-500, default 100)."},
          {"name": "offset", "in": "query", "required": false, "schema": {"type": "integer", "default": 0, "minimum": 0}, "description": "Zero-based collector row offset for paging."}
        ],
        "responses": {
          "400": {"$ref": "#/components/responses/BadRequest"},
          "200": {
            "description": "List of collector runtimes",
            "content": {
              "application/json": {
                "schema": ` + collectorsListSchema + `
              }
            }
          },
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
    "/api/v0/ingesters/{ingester}": {
      "get": {
        "tags": ["status"],
        "summary": "Get ingester status",
        "description": "Legacy compatibility alias for the Go-owned ingester status detail route. A 503 with Retry-After means a transient condition that is safe to retry: the status snapshot read hit a stale or timed-out PostgreSQL reader; a 503 without Retry-After means a configuration state: the status reader is not configured on this API instance. No 5xx body carries backend error text. A reader-verdict 503 error envelope names capability operations.ingester_status.",
        "operationId": "getIngesterStatusLegacy",
        "parameters": [
          {
            "name": "ingester",
            "in": "path",
            "required": true,
            "schema": {"type": "string"},
            "description": "Ingester name"
          }
        ],
        "responses": {
          "200": {
            "description": "Ingester status",
            "content": {
              "application/json": {
                "schema": {"type": "object", "description": "Detailed status for one ingester. Owner: query.status getIngesterStatus; the legacy alias serves the identical payload.", "properties": {
                  "version": {"type": "string", "description": "Server build version. Owner: query.status getIngesterStatus via buildinfo.AppVersion."},
                  "ingester": {"type": "string", "description": "Ingester name echoed from the path. Owner: query.status getIngesterStatus."},
                  "runtime_family": {"type": "string", "description": "Runtime family; always ingester. Owner: query.status getIngesterStatus."},
                  "health": ` + healthSchema + `,
                  "queue": ` + queueSnapshotSchema + `,
                  "coordinator": ` + coordinatorSchema + `,
                  "scope_activity": ` + scopeActivitySchema + `,
                  "stage_summaries": {"type": "array", "description": "Per-stage pipeline summaries. Owner: query.status getIngesterStatus via stageSummariesToSlice.", "items": ` + stageSummaryItemSchema + `},
                  "domain_backlogs": {"type": "array", "description": "Per-domain backlog aggregates with the blocked share. Owner: query.status getIngesterStatus via domainBacklogsToSlice.", "items": ` + domainBacklogItemSchema + `},
                  "active_work_source": {"$ref": "#/components/schemas/ActiveWorkSource"},
                  "coordinator_source": {"$ref": "#/components/schemas/CoordinatorSource"}}}
              }
            }
          },
          "400": {"$ref": "#/components/responses/BadRequest"},
          "404": {"$ref": "#/components/responses/NotFound"},
          "500": {"$ref": "#/components/responses/InternalError"},
          "503": {"$ref": "#/components/responses/ServiceUnavailable"}
        }
      }
    },
`
