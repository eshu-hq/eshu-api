# Documentation read census (epic #69, P0)

P0 record for the six `GET /api/v0/documentation/*` operations of
eshu-hq/eshu-api#69 (#213–#218), taken against `origin/main` b8b089e.
At that pin all six still forward to the core origin: `api/d4_wave.go`
lists them in `d4Wave`, and `api/d4_terminate.go` ends every
shared-key call in `forwardToCore(viaNative)`. This record changes no
behavior and claims no compute ownership (ADR-0002 section 1).

Pins: `github.com/eshu-hq/eshu/go/coreserve` v0.8.0,
`github.com/eshu-hq/eshu/go` v0.0.0-20261202222436-ee2db95fe2ec.
Re-verified at coreserve v0.8.1 (parent 6c4ebd579a0a): the sources
digest-pinned in `internal/findingsread/grants_documentation_pin_test.go`
are byte-identical, so only its version constants move.
Re-verified at coreserve v0.8.2 (tag on eshu-hq/eshu d798d26acc), parent 96d23482bb2d: the 20
sources in that file are byte-identical again, so nothing in it moves;
the shared version assertion in `grants_secretsiam_pin_test.go` moves.
`pin:` paths below are under `internal/query/` of that module. All six
issues were OPEN when this census was taken.

## Classification

Every operation is a PostgreSQL-only read. No handler touches the
graph or the content tables, writes, appends audit rows, or claims
work. Handlers come from `serve_router.go:237-241`
(`Content`, `Aggregates`, `Profile`).

| Issue | Route under `/api/v0/documentation/` | Capability | Handler (pin) | Store methods (pin) | Statements per request |
|---|---|---|---|---|---|
| #213 | `evidence-packets/{packet_id}/freshness` | `documentation_evidence_packet.freshness` | `documentation.go:194` | `DocumentationEvidencePacketFreshnessWithFilter` | 1 |
| #214 | `facts` | `documentation_facts.list` | `documentation_facts.go:106` | `DocumentationFacts`, `resolveDocumentationRepositoryScope`, `documentationFactPageState` | 1–3 |
| #215 | `findings` | `documentation_findings.list` | `documentation.go:77` | `DocumentationFindings`, `documentationTargetFacts`, `documentationSourceOnlySummary`, `documentationFactPageState` | 1–4 |
| #216 | `findings/count` | `documentation_findings.aggregate` | `documentation_finding_aggregates_handler.go:23` | `CountDocumentationFindings` | 4 |
| #217 | `findings/inventory` | `documentation_findings.aggregate` | `documentation_finding_aggregates_handler.go:83` | `DocumentationFindingInventory` | 1 |
| #218 | `findings/{finding_id}/evidence-packet` | `documentation_evidence_packet.read` | `documentation.go:146` | `DocumentationEvidencePacketWithFilter` | 1 |

Statements run one after another, never in a transaction. One pool
connection serves a whole request: the live probe ran every route with
`SetMaxOpenConns(1)`.

All five capabilities require profile `local_authoritative` and are
supported in `production` (`contract/capability_matrix.go:312-346`).

## Statements and columns

Table keys: `F` = `fact_records`, `S` = `ingestion_scopes`,
`G` = `scope_generations`. "Scoped" columns appear only for a
grant-filtered caller, a class the local lane never serves.

| # | Statement (pin builder) | Routes | Columns referenced anywhere in the body |
|---|---|---|---|
| Q1 | findings page (`documentation_read_model.go:235`) | #215 | F: `payload, scope_id, generation_id, fact_kind, is_tombstone, observed_at, fact_id`. S: `scope_id, payload, active_generation_id` |
| Q2 | target related facts (`documentation_target_read_model.go:446`) | #215 with a target selector | F: `fact_id, fact_kind, scope_id, generation_id, source_system, source_uri, source_record_id, observed_at, payload, is_tombstone`. S: `scope_id, active_generation_id`; scoped `payload` |
| Q3 | source-only counts (`documentation_source_only.go:70`) | #215 when Q1 and Q2 find nothing | F: `fact_kind, is_tombstone, payload, scope_id, generation_id`. S: `scope_id, active_generation_id`; scoped `payload`. G: `scope_id, generation_id, status` |
| Q4 | repository scope lookup (`documentation_repository_scope.go:47`) | #214 with `repo` and no `scope_id`, `generation_id`, `service_id`, `target_id` | S: `scope_id, source_key, payload` |
| Q5 | facts page (`documentation_read_model.go:353`) | #214 | F: the ten columns of Q2. S (active binding): `scope_id, active_generation_id`; scoped `payload` |
| Q6 | facts target union (`documentation_target_read_model.go:380`) | #214 anchor-only target read | same as Q5 |
| Q7 | generation label (`documentation_facts.go:282`) | #214, #215 with `generation_id` | G: `scope_id, status, generation_id`. S scoped: `scope_id, payload` |
| Q8 | empty-scope label (`documentation_facts.go:267`) | #214, #215 empty `scope_id` page | S: `status, active_generation_id, scope_id`; scoped `payload` |
| Q9 | packet by finding (`documentation_packet_read_model.go:162`) | #218 | F: `payload, fact_kind, is_tombstone, observed_at, fact_id`. Scoped: F `scope_id`; S `scope_id, payload` |
| Q10 | packet by packet id (`documentation_packet_read_model.go:177`) | #213 | same as Q9 |
| Q11 | count total (`documentation_finding_aggregates.go:239`) | #216 | F: `fact_kind, is_tombstone, payload`; `scope_id` when filtered. S scoped: `scope_id, payload` |
| Q12 | count buckets, three times (`documentation_finding_aggregates.go:248`) | #216 | same as Q11 |
| Q13 | inventory (`documentation_finding_aggregates.go:261`) | #217 | same as Q11 |

### Grant manifest

`USAGE` on schema `public`, then column `SELECT` only:

| Table | Columns |
|---|---|
| `public.fact_records` (10) | `fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_record_id, source_system, source_uri` |
| `public.ingestion_scopes` (6) | `active_generation_id, payload, scope_id, scope_kind, source_key, status` |
| `public.scope_generations` (3) | `generation_id, scope_id, status` |

SQL functions needing an `EXECUTE` grant: none. The bodies use only
built-ins (`jsonb_build_object`, `jsonb_build_array`, `jsonb_typeof`,
`COALESCE`, `NULLIF`, `LOWER`, `substr`, `length`, `COUNT`) and no
`eshu_*` function. The pinned migrations declare no row-level security.

Proven live on a disposable PostgreSQL 18: a role holding exactly this
manifest served the probe corpus, and revoking any one of the 19
columns changed at least one answer.

**A missing grant can be silent.** `resolveDocumentationRepositoryScope`
swallows lookup errors (`documentation_repository_scope.go:125-128`).
With `ingestion_scopes.source_key` revoked, no request failed:
`facts?repo=` answered 200 with a different body. With `payload`
revoked, other routes failed but `facts?repo=` still answered 200 with
a different body. The boot probe must judge every manifest column, and
the live least-privilege proof must compare bodies, not statuses.

Sibling reader lanes also grant the schema-probe rows
(`coreserve.AdminMutationSchemaProbeGrants`, `internal/supplyread`);
the leaf that adds the reader follows or explicitly rejects that.

## Auth matrix

The gate is the untouched `d4ReadGate` (`api/d4_terminate.go:114-139`).

| Credential class | Flag OFF | Flag ON, flipped route |
|---|---|---|
| Shared-key Bearer | forward (`viaNative`) | local compute, zero core contact |
| Non-key Bearer (scoped token, OIDC) | relay | relay, core judges |
| Session cookie (`eshu_session`, `__Host-eshu_session`) without Bearer | relay | relay, core judges |
| No credential, or a junk cookie | dest 401, zero core contact | same |
| Server with an empty API key | dest 401 | same |

The zero-core claim is `RouteClaim{Credential:"shared-key"}` only.

The shared key resolves to `AllScopes`, so the local lane runs no
grant-filter SQL (`querycontract/repository_authz_context.go:24-28`).
Core-side, all six routes are on the scoped-token allowlist as
grant-bound (`auth_scoped_routes_completeness.go:124-129`). An empty
grant answers an empty 200 on #214–#217 and 404 on #213 and #218. Those
verdicts stay core's, on the relay.

## Vehicle (binding arbiter ruling)

- `coreserve.NewCoreServeMux` at the pinned v0.8.0. No upstream PR.
- A per-route selector, one `case` per route, behind the untouched
  `d4ReadGate`.
- The documentation family adds one `case` in `d4FamilyTerminal`
  (`api/d4_family_terminal.go`, called from `api/router.go`), returning
  `documentationWaveTerminal` (`api/findings_documentation.go`). That
  terminal hands a flipped route to its flag switch and any other
  documentation row to `serveD4Terminated`. The switch also routes
  repositories to `repositoriesWaveTerminal` and package_registry to
  `packageRegistryWaveTerminal`, and everything else to
  `serveD4Terminated`. `api/repositories_compute.go` stays untouched.
- `api/router.go` needs no edit: its D4 wave loop is family-agnostic and
  calls `d4FamilyTerminal` for every entry, registering one gated
  handler for each route and, except for the two `d4SlashSkip`
  literals (`findings/count` and `findings/inventory`), its slash twin.
  Those two have no twin of their own: their slash spellings fall under
  the findings list's twin (`findings/`) and reach the findings switch.
  The documentation leaf
  edits `api/d4_family_terminal.go` (the one `case`) and the findings
  boot wiring (`cmd/eshu-api/findings_boot.go`), so it is not blocked
  on PR #699.
- The flag switch's OFF branch is `serveD4Terminated`, the same
  forward. The gate, authorizer judgment, telemetry, and flag-OFF bytes
  are unchanged.
- One mux shared with the iac and secrets-iam lanes.
- `GovernanceAudit` nil. The local lane appends no read-authz rows;
  relayed classes keep core's audit.
- `Getenv` filtered to named keys, never the whole environment.
- One shared reader, `internal/findingsread`: DSN
  `ESHU_API_FINDINGS_READ_DSN`, ceiling
  `ESHU_API_FINDINGS_READ_MAX_CONNS` (default 2), one `SELECT`-only
  column-grant role, one `poolbudget` term, primary-pinned.
- This lane's grants live in `grants_documentation.go` with a digest
  pin over the pinned source files.
- No graph.
- Flag `ESHU_API_DOCUMENTATION_COMPUTE`, default OFF. OFF is the
  current forward and is the whole rollback.
- `findings/count` and `findings/inventory` migrate byte-equal; the
  generation drift below is not fixed in this repo.

Implementation notes from this census (not part of the ruling):

- Set `APIKey`, `AuthEnforcementConfigured=true`, `Profile=production`,
  and `Governance` from `GovernanceStatusConfigFromEnv`. The library
  re-authenticates the forwarded Bearer.
- Flag ON without a ready reader must answer a dest 503 before the
  library. A nil-DB mux answers 501 on four routes and 500 on count
  and inventory.
- `d4Wave` registers each list path's slash subtree, and the selector
  keys on `entry.Path`. The #215 case therefore also receives
  `findings/count/`, `findings/inventory/`, and any unmatched path
  under `findings/`. The #214 case receives `facts/*`. The pinned mux
  answers a plain-text 404 for `findings/` and `findings/count/`.
- Sibling lanes bound the library call with a 30 s request budget
  (`api/repositories_compute.go`).

## Environment keys

New dest keys: `ESHU_API_DOCUMENTATION_COMPUTE`,
`ESHU_API_FINDINGS_READ_DSN`, `ESHU_API_FINDINGS_READ_MAX_CONNS`.

The six handlers read no environment: the probe saw zero `Getenv`
calls during requests. Router construction calls `deps.Getenv` for:

- `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED`
- `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED`
- `ESHU_INFRA_SEARCH_KEY_READ`
- `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`
- `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER`
- `ESHU_SOURCE_BACKPRESSURE_DEPTH_FLOOR`, `_ENGAGE_AGE`,
  `_GRANT_DELAY`, `_MAX_ENGAGEMENT`, `_RELEASE_AGE`,
  `_SIGNAL_CACHE_TTL`
- `ESHU_SSM_HOST_MAX_CAPTURE_AGE`, `_MAX_CROSS_TYPE_SKEW`,
  `_MAX_PLATFORM_OBSERVATION_AGE`
- `ESHU_STATUS_SUMMARY_READ_ENABLED`
- `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`

None of these feeds `DocumentationHandler`, so this lane's named set is
empty. The shared mux's set is the union with the iac and secrets-iam
censuses.

`GovernanceStatusConfigFromEnv`, called by the host on the real
environment, reads `ESHU_GOVERNANCE_` + `MODE`, `STATE`, `SOURCE_KIND`,
`POLICY_REVISION_HASH`, `AUTH_MODE`, `TENANT_MODE`, `WORKSPACE_MODE`,
`EGRESS_MODE`, `RETENTION_MODE`, `REDACTION_STATE`, `AUDIT_STATE`,
`EXTENSION_MODE`, `DENIED_DECISION_COUNT`, `POLICY_SECTION_COUNT`,
`STALE_SECTION_COUNT`, `REASONS`, `AUDIT_EVENT_COUNT`,
`AUDIT_DENIED_DECISION_COUNT`, `AUDIT_UNAVAILABLE_DECISION_COUNT`.

## Consistency and pool cost

Consistency class: eventual reads over ingested facts, primary-pinned,
no read-your-writes need, no cross-statement snapshot. The four
statements of #216 can disagree with each other during ingestion, as
can a page and its label on #214 and #215. No replica eligibility is
claimed.

Generation binding differs by route:

- #214 and #215 bind to the active generation unless `generation_id`
  names one.
- #216 and #217 have no generation predicate (see below).
- #213 and #218 have none either: they take the newest `observed_at`
  across all generations. Whether that is intended is UNVERIFIED.

Rendering parity: #214 `observed_at` (and #215 `related_facts`) is
built by `jsonb_build_object` over a `timestamptz`, so its offset
follows the session `TimeZone`. Verified live: `+00:00` under UTC,
`-05:00` under `America/New_York`. The dest reader role and DSN must
resolve the same `TimeZone` as core's.

Pool cost: one connection per request, held for 1–4 sequential
statements. `findingsread` adds one term of 2 to the primary line.
The primary line stood at 49 per replica against a share of 33; the
term makes it 51 of 33 (`internal/poolbudget/primary.go`, added by the
findings drive PR1). The package-registry reader (#248-#254) then
joins as the thirteenth term, so the default sum through it is 53
of 33 (spare -20), and the content reader (#400-#406) as the
fourteenth and last, making the full default sum 55 of 33 (spare
-22). The term is shared by the lanes
that share the reader, so it is counted once.

## Error shapes

Documentation shape: `{correlation_id, error_code, message}` plus
`capability` when set; with
`Accept: application/eshu.envelope+json`, the
`{data:null, truth:null, error:{code, message, correlation_id}}`
envelope.

| Status | When | Body |
|---|---|---|
| 400 | #213, #214, #215, #218 input checks | documentation shape, `invalid_argument` |
| 400 | #217 `group_by`, `limit`, `offset` | `{error:"Bad Request", detail}` (not the documentation shape) |
| 401 | gate | dest-written, library never reached |
| 403 | #213, #218 source-ACL denial | `permission_denied`; `message` is the packet's denial reason |
| 404 | #213, #218 no packet | `not_found`, `documentation evidence packet not found` |
| 404 | unmounted path | plain text `404 page not found` |
| 500 | store failure | `internal_error`, `documentation evidence request failed` |
| 499 | caller cancelled | from `tracing.ServerFailureEnvelope` |
| 501 | profile lacks the capability | `unsupported_capability` with `capability` |
| 501 | nil DB, #213–#215 and #218 | `documentation_read_model_unavailable` |

#216 never returns 400: it ignores unknown parameters, including
`generation_id`. The handlers' 503 `Aggregates == nil` branch is
unreachable through coreserve, which always builds the store. The
OpenAPI entry for #217 declares no 400 although the handler returns
one.

## P1 empirical settlement

A throwaway `TestP1ProbeDocumentation` in `api/` built
`coreserve.NewCoreServeMux` over a dead but non-nil `*sql.DB` and sent
shared-key requests. It passed and was deleted.

- Every one of the six routes reached its handler. No spec-valid
  request got a mux 404.
- Spec-valid requests answered the fixed 500, with no `Retry-After`.
- Input errors answered 400 before any store call.
- No credential, or a wrong Bearer, answered 401.
- `findings/`, `findings/count/`, and an unknown path answered the
  plain-text mux 404.

Verdict: v0.8.0 mounts all six standalone. No new pin and no upstream
PR are owed for reachability.

A second throwaway probe used a seeded disposable PostgreSQL 18
(migrations 001–003, 065, 066, 122, 124, 196) and produced the 200,
empty, 403, 404, and 501 rows below, the statement counts, and the
grant proof. It is not committed.

## Handler-valid differential requests

Send a fixed `X-Correlation-ID`; without one, error bodies carry a
random id. Cover both Accept shapes, the `/api/v1` alias, and the
trailing slash.

Seed: scope `s1` with `payload.repo`, superseded `g1`, active `g2`;
scope `s2` with no active generation; a readable finding in each of
`g1` and `g2` and a denied one in `g2`; a readable packet
(`find_1`/`pkt_1`/`v2`) and a denied one (`find_2`/`pkt_2`); a source
and a section fact.

| Route | 200 data | 200 empty | 400 | 403 / 404 |
|---|---|---|---|---|
| #213 | `evidence-packets/pkt_1/freshness`; `?packet_version=v1` (stale) | n/a | `evidence-packets/%20/freshness` | 403 `pkt_2`; 404 `nope` |
| #214 | `facts?scope_id=s1`; `?fact_kind=source`; `?target_id=t1`; `?source_id=src1&q=hello` | `?scope_id=s2`; `?scope_id=nope`; `?scope_id=s1&generation_id=g1`; `?repo=name1` | no anchor; `fact_kind=bogus`; `limit=0`; `cursor=-1`; `updated_since=x` | n/a |
| #215 | `findings`; `?scope_id=s1`; `?scope_id=s1&generation_id=g1`; `?repo=r1` | `?scope_id=s2`; `?target_id=zzz&scope_id=s1`; `?target_id=t1&target_kind=repository` | `limit=201`; `cursor=-1`; `updated_since=x` | n/a |
| #216 | `findings/count`; `?scope_id=s1&status=open` | `?scope_id=nope` | none | n/a |
| #217 | `findings/inventory`; `?group_by=source_id&limit=1` | `?scope_id=nope` | `group_by=bogus`; `limit=501`; `offset=10001` | n/a |
| #218 | `findings/find_1/evidence-packet` | n/a | `findings/%20/evidence-packet` | 403 `find_2`; 404 `nope` |

`facts?repo=name1` is the case that exposes a missing `source_key`
grant; keep it. 501 is reachable only by building both sides with
profile `local_lightweight` (all six) or a nil DB. A dead DB cannot
produce 200, 403, or 404; those need seeded PostgreSQL or a fake
`database/sql` driver.

Compare dest flag-ON against the standalone mux, and flag-ON against
the flag-OFF forward to a core origin running the same mux: status,
headers, and body byte-equal.

## Leaves

All six flip in one change behind one flag: one `documentation` case in
`d4FamilyTerminal` (`api/d4_family_terminal.go`) and its per-route
selector in `api/findings_documentation.go`. There are no further
per-route leaves.

| Step | Scope | State |
|---|---|---|
| L0 | this census | done |
| L1 | the six flips (#213–#218), the `documentation` case, and `grants_documentation.go` on the shared seam | in the documentation lane change |

Re-flipping or closing any of the six needs: runtime zero-core evidence,
the differential above, foreign-class relay and flag-OFF byte identity, a
paired bench, a flag-ON live shared-key proof, and a dest-side
`postgresql`/`read` store span.

The span is not free from the library. Its content reader emits OTEL
`postgres.query` spans for the main reads, but the aggregate store
(#216, #217), Q4, Q7, and Q8 emit none. `internal/findingsread` should
record `storespans` per statement, as `internal/codeflowread` does.

## Upstream drift: count and inventory span generations

`documentationFindingAggregateClauses`
(`documentation_finding_aggregates.go:279-319`) filters kind,
tombstone, permissions, request filters, and grants, but never
`generation_id`. The list route binds the active generation
(`documentation_read_model.go:308-323`). Verified live: with one
readable finding in the active generation and one in a superseded one,
count and inventory reported 2, while the default list returned only
the active-generation row (plus the denied finding, which aggregates
exclude by design). `eshu-hq/eshu` `main` 1de1ff6 still has no
generation predicate.

This migration copies the behavior byte-equal. The fix is deferred by
arbiter ruling as an upstream change; this drive does not make it.

## Live-enablement blockers

Dark merge is unblocked: flag OFF opens no pool.

1. Pool budget: the primary line was over share (51 of 33 with the
   findings reader, eighteen over; 53 of 33 with the package-registry
   reader's thirteenth term; 55 of 33 with the content reader's
   fourteenth term, so the required reduction of sibling pools was
   22). **Cleared for ops-qa (2026-12-05 re-census):**
   `internal/poolbudget/primary.go` replaces the stale 873 standing
   fleet with the configured-maxima ops-qa census of 692 against live
   `max_connections = 1000`, raising `PrimaryPerReplicaShare()` from 33
   to 124 (all 14 defaults = 55 fit with 69 per replica to spare;
   ops-prod remains uncensused).
2. Migration set: the target database's applied migrations must match
   the pinned library's set, read from the primary's ledger.
3. Grant first, deploy second: the role and column grants exist before
   any DSN is configured.
4. Reader `TimeZone` matches core's.
5. Flag-ON live shared-key proof: zero core-origin calls plus eshu-api
   store spans (ADR-0002 section 1). Epic ticks wait on it.

## Not verified

- Query plans and latency at production scale, including how #216 and
  #217 cost grows with retained generations.
- Byte parity against a live core origin.
- Core's verdicts for relayed credential classes.
- A deadline on a live PostgreSQL read. Over a fake driver,
  `TestDocumentationBudgetExpiresInPostgresLeg` (`api/`) pins the fixed
  500, not 504, when the request budget expires inside a statement; no
  live probe forced one.
- Environment reads that bypass `deps.Getenv` elsewhere in the library
  dependency tree.
- Whether production writes findings into more than one generation of a
  scope, and how long retention keeps superseded ones.
- Indexes beyond the migrations listed in the probe.

## Goal 5 Wave 3 re-census (`dabf57564bb7`, `eshu#12262`/`#12264`)

Re-censused against `github.com/eshu-hq/eshu/go@v0.0.0-20261214143752-dabf57564bb7` (`go/coreserve v0.9.22`):

- Added `GET /api/v0/documentation/search` behind `ESHU_API_DOCUMENTATION_COMPUTE` and `d4ReadGate` (PG-only, zero new pools or flags), reusing `DocumentationFacts` and repository access grants.
- Added optional `source_system`, `space_key`, and `document_class` filters to `GET /api/v0/documentation/facts`, `GET /api/v0/documentation/findings`, and `GET /api/v0/documentation/search`.
- Grant delta for documentation (`internal/findingsread.DocumentationGrants`): `+0` tables / `+0` columns (all referenced columns, including `fact_records.source_system`, are already in the 18-column documentation census). Digest pins in `grants_documentation_pin_test.go` and `grants_semantic_pin_test.go` re-pinned.

## Goal 5 query-fixes re-census (`0a8304a26733`, `eshu#12265`/`#12833`)

Re-censused against `github.com/eshu-hq/eshu/go@v0.0.0-20261214183607-0a8304a26733` (`go/coreserve v0.9.22`):

- Unscoped fleet-wide `active_join` documentation search and metadata reads (`q`, `source_system`, `space_key`, `document_class` without `scope_id`/`generation_id`/target refs) now route through a scope-driven `CROSS JOIN LATERAL` over canonical `ingestion_scopes` (`documentation_source`, `documentation`, `repository`) with inner `LIMIT limit+offset+1`.
- Grant delta for documentation (`internal/findingsread.DocumentationGrants`): `+0` tables / `+1` column (`public.ingestion_scopes.scope_kind`, `18 -> 19` columns) for the fleet lateral `scope_kind` filter and scope-major ordering. Role-level union (`internal/findingsread.Grants()`, `eshu_api_findings_read`): `+0` tables / `+0` columns (`iacGrants` already grants `public.ingestion_scopes.scope_kind`). Digest pins for `documentation_read_model.go` and `documentation_repository_scope.go` in `grants_documentation_pin_test.go` re-pinned.
