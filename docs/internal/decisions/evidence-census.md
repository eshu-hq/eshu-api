# Evidence family read census (epic #69, Wave 2B)

Census and architecture record for the four `evidence` D4-wave routes
(`eshu-hq/eshu-api#221`, `#222`, `#223`, `#409`; epic `#69`), taken
against Wave 1 HEAD `d8348dbc`.

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.2`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205232949-4670f146b535`.
Upstream paths below (`pin:`) are under `internal/` of that module unless
noted otherwise.

## Route classification and store topology

All four routes are mounted by `coreserve.NewCoreServeMux` at `v0.9.2`
and are pure reads (zero writes, zero transactions, zero audit appends).
They split into two cleanly separated store classes behind independent
per-route flags (all default OFF):

| Issue | Route | Flag | Handler (`pin:`) | Store class | Boot backing |
|---|---|---|---|---|---|
| `#221` | `GET /api/v0/evidence/admission-decisions` | `ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE` | `evidence.Handler.listAdmissionDecisions` (`query/evidence/admission_decisions.go`) | PostgreSQL only | `evidenceReaderFor(deps)` (`internal/evidenceread`) |
| `#222` | `GET /api/v0/evidence/bundle` | `ESHU_API_EVIDENCE_BUNDLE_COMPUTE` | `evidence.Handler.getLiveEvidenceBundle` (`query/evidence/bundle_live.go`) | PostgreSQL + Neo4j | `b.statusReader.source()` + `b.statusGraph.source()` |
| `#223` | `GET /api/v0/evidence/relationships/{resolved_id}` | `ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE` | `evidence.Handler.getRelationshipEvidence` (`query/evidence/handler.go`) | PostgreSQL only | `evidenceReaderFor(deps)` (`internal/evidenceread`) |
| `#409` | `POST /api/v0/evidence/citations` | `ESHU_API_EVIDENCE_CITATIONS_COMPUTE` | `evidence.Handler.buildEvidenceCitations` (`query/evidence/citation.go`) | PostgreSQL only | `evidenceReaderFor(deps)` (`internal/evidenceread`) |

Each route also serves its `/api/v1/...` alias and trailing-slash `404`
spelling; GET routes (`#221`, `#222`, `#223`) also serve `HEAD`.

## Binding boot, mux-sharing, and fail-closed gates

All four Wave lanes register from `init()` in `cmd/eshu-api/evidence_boot.go`
via `registerWaveLaneWirer` without modifying `cmd/eshu-api/boot.go`,
`internal/poolbudget/`, or any frozen wave table (`d4Family` stays byte-identical).

- **Per-`*boot` weak-memoized muxes (`evidenceMuxRuntime`):**
  - `#221`, `#223`, and `#409` share ONE PG-only `coreserve.NewCoreServeMux`
    and ONE `internal/evidenceread` pool per `*boot` via `evidenceReaderFor(deps)`
    (`cmd/eshu-api/evidence_reader_boot.go`). Enabling one, two, or all three
    flags opens at most one PostgreSQL pool, runs one boot probe, registers one
    `evidence_read_pool` closer, and builds one `coreserve` mux.
  - `#222` builds ONE dual-store `coreserve.NewCoreServeMux` per `*boot` over
    `b.statusReader.source()` and `b.statusGraph.source()`, adding zero new
    reader packages and zero new `poolbudget` terms.
- **Fail-closed readiness gates (closing library degradation/panic paths):**
  - **PG-only lanes (`#221`, `#223`, `#409`):** require `dbReady` (`reader != nil
    && reader.DB != nil` and compatible boot probe). If `ESHU_API_KEY` is empty,
    `ESHU_API_EVIDENCE_READ_DSN` is unset, or the schema probe does not pass, the
    wirer returns `(nil, missing, nil)` — never constructing a mux with `DB == nil`.
    This closes `#221`'s boxed-nil panic (`NewPostgresAdmissionDecisionReadStoreWithReadStore(nil)`
    wrapped in an interface) and `#223`/`#409`'s `501 Not Implemented` degradation.
  - **Evidence bundle (`#222`):** requires BOTH `statusStoreReady && statusGraphReady`.
    If either `statusReader` or `statusGraph` is unset, unprobed, or incompatible,
    the wirer returns `(nil, missing, nil)` — never constructing a mux with `DB == nil`
    or `Graph == nil`. This closes `#222`'s silent `repository_count = 0` degradation
    in `repositoryCountForEvidenceBundle` when `Neo4j == nil`.
- **Environment allowlists (`coreserve.CoreServeDeps.Getenv`):**
  - `#221`, `#223`, `#409`: empty allowlist (`func(string) string { return "" }`),
    `Graph: nil`, `GraphDriven: false`, `Profile: production`, `ScopedTokenResolver: nil`,
    `GovernanceAudit: nil`, `Governance: GovernanceStatusConfigFromEnv(getenv, apiKey != "")`.
  - `#222`: reuses `statusGateGetenv(getenv)` (`cmd/eshu-api/status_boot.go`),
    forwarding ONLY `ESHU_STATUS_SUMMARY_READ_ENABLED` and
    `ESHU_STATUS_SUMMARY_STALE_AFTER` (an invalid stale-after value while `#222`
    is ON refuses boot inside `coreserve.NewCoreServeMux`; OFF refuses nothing),
    with `GraphBackend: coreserve.GraphBackendNeo4j`, `GraphDriven: false`,
    `Profile: production`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`,
    `Governance: GovernanceStatusConfigFromEnv(getenv, apiKey != "")`.
- **Lazy-reuse safeguards (from Wave 1):**
  - `wireWaveComputeLane` invokes `validateCurrentPrimaryLine()` after every
    wirer returns, catching cumulative primary-line budget overflow if `#222`
    lazily warms `b.statusReader` after earlier Wave 2 pools were reserved.
  - `statusReaderRuntime.laneTelemetry()` checks `existingWaveTelemetry(rt.b)`,
    preserving `b.waveTelemetry` and avoiding duplicate `otel_providers` closers
    when `#221`/`#223`/`#409` warm `evidenceread` before `#222` warms `statusReader`.

## PostgreSQL census: shared 7-table `evidenceread` (`#221`, `#223`, `#409`)

`internal/evidenceread` (shared with Wave 2D deployable-unit packet `#240`)
holds the 25th primary-line slot (`poolbudget.EvidenceReadDefaultMaxConns = 2`;
26-consumer `PrimaryDefaultDemand() = 79 <= 124`, `45` spare on 1+1 replicas,
`910/1000` at 1+1 and `989/1000` at 2+1 in the QA environment).

Least-privilege manifest (`internal/evidenceread.Grants()`, role
`eshu_api_evidence_read`, digest-pinned across 24 upstream source/migration files
in `internal/evidenceread/grants_pin_test.go`): `USAGE` on `public` plus
column-level `SELECT` on 68 columns across 7 tables (zero views, zero SQL
functions, zero writes):

| Table (`public.*`) | Cols | Consuming route(s) | Columns |
|---|---|---|---|
| `admission_decisions` | 24 | `#221` (and `#240`) | `anchor_id, anchor_kind, candidate_id, candidate_kind, canonical_write, confidence_basis, confidence_bucket, confidence_score, decided_at, decision_id, domain, domain_state, freshness_cause, freshness_observed_at, freshness_state, generation_id, payload_version, recommended_action, redaction_reason, redaction_state, scope_id, source_handles, state, updated_at` |
| `admission_decision_evidence` | 6 | `#221` (and `#240`) | `created_at, decision_id, detail, evidence_id, evidence_kind, source_handle` |
| `resolved_relationships` | 12 | `#223` | `confidence, details, evidence_count, generation_id, rationale, relationship_type, resolution_source, resolved_id, source_entity_id, source_repo_id, target_entity_id, target_repo_id` |
| `relationship_generations` | 4 | `#223` | `generation_id, run_id, scope, status` |
| `ingestion_scopes` | 4 | `#223` | `payload, scope_id, scope_kind, source_key` |
| `content_files` | 8 | `#409` | `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id` |
| `content_entities` | 10 | `#409` | `end_line, entity_id, entity_name, entity_type, language, metadata, relative_path, repo_id, source_cache, start_line` |

The boot probe (`internal/evidenceread/probe.go`) verifies PostgreSQL 18
`pg_catalog` OIDs, `relkind IN ('r', 'p')`, and `pg_catalog.jsonb` on all 7
JSONB columns before admitting traffic.

## Dual-store reuse: `statusread` + `statusGraph` (`#222`)

`GET /api/v0/evidence/bundle` composes its `evidence_bundle.v1` artifact from
the exact same status providers backing `GET /api/v0/status/pipeline`,
`GET /api/v0/status/index`, and `GET /api/v0/status/collectors`:

- **PostgreSQL (`internal/statusread`):** reuses `b.statusReader.source()`
  (`ESHU_API_STATUS_READ_DSN`, `eshu_api_status_read`, `status_read` pool).
  `getLiveEvidenceBundle` runs `ReadStatusSnapshotFiltered` with
  `IncludeCollectorFactEvidence: true, SkipTerraformStateEvidence: true`
  (a strict subset of the already-censused `statusread.Grants()` in
  `docs/internal/decisions/status-read-census.md`).
- **Neo4j (`internal/graphread` via `b.statusGraph.source()`):** executes one
  exact allowlisted read-only Cypher statement:
  `MATCH (r:Repository) RETURN count(r) as count`
  (`graphread.StatusRepositoryCountCypher`), identical to `GET /api/v0/status/index`.
  When the delta-union lane opened the shared graph pool, `statusGraph` derives
  from it (one Bolt budget); otherwise it opens its own read-only status runner
  and probes that statement once at boot.
- **QA-only `graphread` consent scope (`#222`):** reusing the shared
  `ESHU_API_GRAPH_READ_*` credential for `#222` is scoped to the QA environment
  only; production is not granted. On Neo4j Community Edition (which lacks RBAC
  roles), production requires a dedicated Community user and a separate owner
  consent before any live enablement.

## Auth matrix and `#69` shared-key carve-out

All four routes sit behind the untouched `d4ReadGate` (`api/d4_family_terminal.go`):

| Credential class | Flag OFF | Flag ON |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute (`viaNative`), zero core contact |
| Non-key Bearer (scoped token, OIDC) | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | explicit relay (`viaRelay`), core judges | explicit relay (`viaRelay`), core judges |
| No credential, junk cookie, or empty server `ESHU_API_KEY` | dest `401` externally at `d4ReadGate`, zero core contact | dest `401` externally at `d4ReadGate`, zero core contact (empty server `ESHU_API_KEY` also leaves the lane unwired, with local `503 backend_unavailable` applying only to direct terminal calls) |

**`#69` shared-key identity-lookup / zero-audit carve-out:** both evidence
muxes mount `ScopedTokenResolver: nil` and `GovernanceAudit: nil`. No
PostgreSQL identity-token lookup runs locally and no governance-audit row is
appended, excluding three edge cases from byte parity with core:

1. Identity store unavailable (`503` + `DecisionUnavailable` audit row on core
   vs local served).
2. Other identity-store resolution error (`401` + denial row on core vs local
   served).
3. Shared key also issued as a scoped token (scoped principal on core vs shared
   principal locally).

## Pre-live environment parity checks and rollback

Before turning any `ESHU_API_EVIDENCE_*_COMPUTE` flag ON in a live environment:

1. **Grant first, deploy second:**
   - For `#221`, `#223`, `#409`: provision `eshu_api_evidence_read` with
     `internal/evidenceread.Grants()` before setting `ESHU_API_EVIDENCE_READ_DSN`.
   - For `#222`: ensure `eshu_api_status_read` (`ESHU_API_STATUS_READ_DSN`) and
     `ESHU_API_GRAPH_READ_*` are provisioned and compatible.
2. **Pre-live env parity checks:**
   - `ESHU_QUERY_PROFILE`: unset or `production` on both `eshu-api` and core
     (any other value refuses boot).
   - `ESHU_API_V0_SUNSET_DATE`: identical on `eshu-api` and core.
   - `ESHU_SCOPED_TOKENS_FILE` and identity token table: confirm shared-key hash
     is absent from both.
   - `ESHU_STATUS_SUMMARY_READ_ENABLED` and `ESHU_STATUS_SUMMARY_STALE_AFTER`:
     identical on `eshu-api` and core before enabling `#222` (invalid stale-after
     refuses boot).
   - Owner acceptance of the `#69` shared-key carve-out and operator alerting
     confirmed on `DecisionUnavailable` /
     `eshu_dp_auth_identity_store_unavailable_total`.
3. **Graph read consent (`#222`):** QA environment only; production not granted
   without a new owner sign-off and (on Community Edition) a dedicated user.
4. **Rollback:** unset the corresponding `ESHU_API_EVIDENCE_*_COMPUTE` flag(s).
   All routes return immediately to their untouched `d4ReadGate` core forwards
   and no pools open at boot.
