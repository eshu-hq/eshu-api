# Secrets/IAM read census (epic #69, P0)

P0 record for the 5 `GET /api/v0/secrets-iam/*` operations of
eshu-hq/eshu-api#69 (#269–#273), taken against `origin/main`
b8b089e. At that point all 5 forward to the core origin: the
wave rows are `api/w8a_wave.go:105-109`, `w8aWaveTerminal`
(`api/status_compute.go:167-176`) sends them to its default
`serveW8aTerminated`, and that ends in `forwardToCore`
(`api/w8a_terminate.go`). Forwarding behind the local gate is not
compute ownership (ADR-0002 section 1). All five issues were OPEN
when this was written.

Pins (`go list -m all`): `github.com/eshu-hq/eshu/go/coreserve`
v0.8.0 and `github.com/eshu-hq/eshu/go`
v0.0.0-20261202222436-ee2db95fe2ec. Re-verified at coreserve
v0.8.1 (tag on eshu-hq/eshu 8de5177c20, parent
6c4ebd579a0a): all 15 digest-pinned sources in
`internal/findingsread/grants_secretsiam_pin_test.go` are
byte-identical, so only its version constants move. Re-verified at coreserve
v0.8.2 (tag on eshu-hq/eshu d798d26acc), parent 96d23482bb2d: of the 15
digest-pinned sources only `internal/query/secrets/doc.go` moved, and
only in a comment, so no grant row changes. Paths below that start with
`query/` are under `internal/query/` of that module. The pin
surface is `SecretsIAMReadAdmission` v0
(`contracts/secretsiam-read-admission.md`, 5 read methods, no
mutation surface). The S3 grant-posture graph leg is explicitly
outside that pin. All five handlers are read-only: their stores
issue only `SELECT` or `MATCH … RETURN`, with no audit append and
no work claiming.

## Binding arbiter ruling

Recorded as dispatched to this census; later PRs are bound by it.

- Vehicle: `coreserve.NewCoreServeMux` at the pinned v0.8.0, with
  a per-route selector behind the untouched `w8aReadGate`, one
  `case` per route. One shared mux serves the documentation,
  secrets-iam, and iac families. No upstream PR.
- `GovernanceAudit` is nil.
- `Getenv` is filtered to the keys this census names. For
  secrets-iam that is the empty set (see "Environment").
- One shared reader package, `internal/findingsread`: DSN
  `ESHU_API_FINDINGS_READ_DSN`, pool ceiling
  `ESHU_API_FINDINGS_READ_MAX_CONNS` (default 2), one SELECT-only
  column-grant role, one `poolbudget` term, pinned to the primary,
  no replica routing without proof.
- Grants are declared per family; this family's live in
  `grants_secretsiam.go` with a digest pin.
- Graph: the existing `graphread` source and `QueryRunner`. Only
  the posture-summary grant leg uses the graph; it answers a local
  503 while the graph is not ready.
- Flag `ESHU_API_SECRETS_IAM_COMPUTE`, default OFF.
- Credential scope: the shared key is served locally; a non-key
  Bearer and a session cookie relay; a credential-less request is
  401 with zero core contact.
- PR train: PR1 is the shared seam plus the four PG-only GETs;
  posture-summary follows. PR1 creates the shared mux, the
  `internal/findingsread` package, its boot probe and its pool term;
  the documentation and IaC families depend on it. Their route flips
  add a `case` in `api/d4_family_terminal.go` and need no
  `api/router.go` edit, so PR #699 blocks neither them nor PR1.
- The boot probe judges the union of every grant manifest compiled
  into the binary, whatever flags are on.

## Leaves and classification

`PG` is the pinned handler's PostgreSQL store; `Graph` is
`GraphQuery`. Handler files are `query/secrets/`.

| Issue | Route (`/api/v0/secrets-iam/…`) | Store class | Pin store method | Handler / SQL file | PR |
|---|---|---|---|---|---|
| #269 | `identity-trust-chains` | PG only | `ListSecretsIAMIdentityTrustChains` | `handler.go` / `trust_chain.go` | PR1 |
| #270 | `posture-gaps` | PG only | `ListSecretsIAMPostureGaps` | `posture_handlers.go` / `posture_stores.go` | PR1 |
| #271 | `posture-summary` | PG + Graph | `SummarizeSecretsIAMPosture`, then `SummarizeS3ExternalPrincipalGrantPosture` (not pinned) | `summary.go`, `grant_posture.go` | follow-up |
| #272 | `privilege-posture-observations` | PG only | `ListSecretsIAMPrivilegePostureObservations` | `posture_handlers.go` / `posture_stores.go` | PR1 |
| #273 | `secret-access-paths` | PG only | `ListSecretsIAMSecretAccessPaths` | `posture_handlers.go` / `posture_stores.go` | PR1 |

The router wiring is `query/serve_router.go:367-375`: five
Postgres stores over the shared read store, `GrantPosture` over
`CoreServeDeps.Graph`, and `Profile`. The read store is
`NewSQLReadStore(deps.DB)` (`serve_router.go:101`), a direct pass
to `*sql.DB.QueryContext` with no extra statements and no
transaction.

## PostgreSQL legs

### Statement shape

Every SQL statement in this family has the same join:

```sql
FROM fact_records AS fact
JOIN ingestion_scopes AS scope
  ON scope.scope_id = fact.scope_id
 AND scope.active_generation_id = fact.generation_id
JOIN scope_generations AS generation
  ON generation.scope_id = fact.scope_id
 AND generation.generation_id = fact.generation_id
WHERE fact.fact_kind = $1
  AND fact.is_tombstone = FALSE
  AND generation.status = 'active'
```

The four list statements select `fact.fact_id, fact.payload`, add
one `($n = '' OR …)` predicate per filter, end the filters with
the keyset predicate `($n = '' OR fact.fact_id > $n)`, and
`ORDER BY fact.fact_id ASC LIMIT $m` where the bound limit is the
caller's limit plus one.

| Route | `fact_kind` | Optional predicates, in bind order |
|---|---|---|
| identity-trust-chains | `reducer_secrets_iam_identity_trust_chain` | `fact.scope_id`, `fact.fact_id`, `payload->>` `workload_object_id`, `service_account_join_key`, `iam_role_fingerprint`, `state`; after: `after_chain_id` |
| privilege-posture-observations | `reducer_secrets_iam_privilege_posture_observation` | `fact.scope_id`, `fact.fact_id`, `payload->>` `risk_type`, `severity`, `state`; after: `after_observation_id` |
| secret-access-paths | `reducer_secrets_iam_secret_access_path` | `fact.scope_id`, `fact.fact_id`, `payload->>` `chain_id`, `vault_mount_join_key`, `state`; after: `after_path_id` |
| posture-gaps | `reducer_secrets_iam_posture_gap` | `fact.scope_id`, `fact.fact_id`, `payload->>` `gap_type`, `service_account_join_key`, `state`; after: `after_gap_id` |

posture-summary runs one template five times, sequentially:

```sql
SELECT COALESCE(NULLIF(fact.payload->>'<field>', ''), 'unknown') AS bucket,
       COUNT(*) AS bucket_count
-- same join and base WHERE as above
  AND fact.scope_id = $2
GROUP BY bucket
ORDER BY bucket ASC
```

The pairs are: identity trust chain by `state`; privilege
observation by `risk_type`; privilege observation by `severity`;
secret access path by `state`; posture gap by `gap_type`. `<field>`
comes from a closed allow-list, never from the caller.

### Tables, columns, privileges

The same set covers all five routes, including every column used
only in `WHERE`, `JOIN`, `ORDER BY`, or `GROUP BY`:

| Object | Privilege | Columns |
|---|---|---|
| `public` (schema) | `USAGE` | — |
| `public.fact_records` | `SELECT` | `fact_id, fact_kind, generation_id, is_tombstone, payload, scope_id` |
| `public.ingestion_scopes` | `SELECT` | `active_generation_id, scope_id` |
| `public.scope_generations` | `SELECT` | `generation_id, scope_id, status` |

No SQL function needs an `EXECUTE` grant: the statements use only
built-ins (`COALESCE`, `NULLIF`, `COUNT`, `->>`). No view and no
row-level security statement was found in the pinned migrations.
`payload` is `jsonb` and the three tables are defined by
migrations `001_ingestion_scopes.sql`, `002_scope_generations.sql`,
and `003_fact_records.sql`. A live fixture or boot probe that
follows the sibling reader lanes also needs `SELECT` on
`eshu_schema_migrations (checksum_sha256, path, variant)`; no
secrets-iam statement reads it.

Digest pin set for `grants_secretsiam.go`: `query/secrets/` (every
non-test `.go` file), `query/serve_router.go`,
`internal/storage/postgres/adapters.go`, the three migrations
above, and the two module versions by name.

### Query plan risk (UNVERIFIED)

No `EXPLAIN` was run. The pinned migrations hold no index built
for these fact kinds. Scope-anchored reads can use
`fact_records_scope_generation_idx (scope_id, generation_id,
fact_kind, …)` and then sort by `fact_id`. Anchors that bind
`fact.fact_id` (`observation_id`, `path_id`, `gap_id`, and the
trust-chain route's `chain_id`) can use the primary key. Requests
anchored only on a payload key (`workload_object_id`,
`service_account_join_key`, `iam_role_fingerprint`,
`vault_mount_join_key`, and the access-path route's `chain_id`)
have no scope predicate and may read far more rows than they
return. The upstream comment says reads never scan the whole fact
store; that claim is not proven here. A plan check on a populated
database is required before flag ON.

## Graph leg (posture-summary only)

Method: `GraphQuery.Run` only, five sequential calls, no
`RunSingle`. Parameters are `{"scope_id": <scope_id>}`. Exact
rendered text, as captured by the probe:

```cypher
MATCH (:CloudResource)-[rel:GRANTS_ACCESS_TO]->(:ExternalPrincipal)
WHERE rel.scope_id = $scope_id
RETURN CASE WHEN rel.grant_outcome IS NULL OR rel.grant_outcome = '' THEN 'unknown' ELSE rel.grant_outcome END AS bucket,
       count(*) AS bucket_count
ORDER BY bucket ASC
```

```cypher
MATCH (:CloudResource)-[rel:GRANTS_ACCESS_TO]->(:ExternalPrincipal)
WHERE rel.scope_id = $scope_id
RETURN CASE WHEN rel.resolution_mode IS NULL OR rel.resolution_mode = '' THEN 'unknown' ELSE rel.resolution_mode END AS bucket,
       count(*) AS bucket_count
ORDER BY bucket ASC
```

```cypher
MATCH (:CloudResource)-[rel:GRANTS_ACCESS_TO]->(:ExternalPrincipal)
WHERE rel.scope_id = $scope_id
  AND rel.is_public = true
RETURN count(*) AS total
```

The last statement repeats twice more with `rel.is_cross_account`
and `rel.is_service_principal` in place of `rel.is_public`.

The posture-summary leaf adds all five to the scanner corpus
(`api/secretsiam_summary_corpus_test.go`). It shares the
`graphread.QueryRunner` slots with the impact lane and records its own
span name, `graphread.findings_graph_query`; the impact lane keeps
`graphread.impact_graph_query`.

All five pass the dest write-token scanner
(`graphread.WriteFindings` returned no findings; the relationship
type name `GRANTS_ACCESS_TO` is not mistaken for `GRANT`). The
handler bounds all five with one 10 s context
(`grant_posture.go:19`); `graphread` bounds each statement too.
The upstream comment states relationship properties carry no
graph index, so each statement scans the relationship type; the
edge count in a real deployment is UNVERIFIED.

Rows of the PG legs are not joined with graph rows. The grant
counts are attached to the response, and the truth basis becomes
`hybrid`.

## Authorization

### Dest gate (`w8aReadGate`, unchanged)

| Credential presented | Flag OFF (today) | Flag ON, flipped route |
|---|---|---|
| Bearer equal to the shared key | forward to core | local compute, zero core calls |
| any other Bearer (scoped token, OIDC, wrong key) | relay | relay |
| session cookie (`eshu_session` / `__Host-eshu_session`), no Bearer | relay | relay |
| junk cookie only, or no credential | dest 401, zero core contact | same |
| server has no configured key | dest 401 | same |

A Bearer header wins over a cookie. With no core origin, today's
relay and terminate paths answer a local 503, and so does the ON lane
(`serveFindingsLocalAs`, the sibling-lane convention): it makes zero
core-origin calls for a request but still requires a configured core
origin. That is not core independence; the binary also refuses to
start without `--core-base-url`. Pinned by
`TestFindingsOnStillRequiresACoreOrigin`.

Planned zero-core proof: one `RouteClaim{Pattern: "GET
/api/v0/secrets-iam/<route>", Handler: <local terminal>,
Credential: "shared-key"}` per flipped route under
`AssertNoCorePath`. Handler names are chosen in PR1. No claim for
any other credential class: those still reach core by design.

### Library behavior behind the gate

All five routes are listed for scoped tokens
(`query/auth/scoped_routes_secrets_iam.go`). Each handler checks
`scope_id` against the scoped grant
(`query/secrets/authz.go`): a missing or out-of-grant `scope_id`
is 403 before any store call, including a request anchored only on
a non-scope key. The shared key resolves to all scopes. Dest never
hands a scoped caller to the local mux, so the 403 is observable
only in a library-level differential, not through dest.

## Environment

The five handlers and their stores read no environment variable.
The router construction path does. A probe build with a recording
`Getenv` that returned empty saw these 16 keys:

```text
ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED
ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED
ESHU_INFRA_SEARCH_KEY_READ
ESHU_SEMANTIC_PROVIDER_PROFILES_JSON
ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER
ESHU_SOURCE_BACKPRESSURE_DEPTH_FLOOR
ESHU_SOURCE_BACKPRESSURE_ENGAGE_AGE
ESHU_SOURCE_BACKPRESSURE_GRANT_DELAY
ESHU_SOURCE_BACKPRESSURE_MAX_ENGAGEMENT
ESHU_SOURCE_BACKPRESSURE_RELEASE_AGE
ESHU_SOURCE_BACKPRESSURE_SIGNAL_CACHE_TTL
ESHU_SSM_HOST_MAX_CAPTURE_AGE
ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW
ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE
ESHU_STATUS_SUMMARY_READ_ENABLED
ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ
```

More keys sit behind non-empty values and so did not appear (for
example the status summary staleness bound and the semantic
provider selection). None of them reaches the secrets-iam handler
struct, and the build succeeded with every key empty. So the
secrets-iam contribution to the shared mux's `Getenv` allow-list
is **the empty set**. The documentation and iac censuses may add
keys; the shared mux takes the union.

Separate from `CoreServeDeps.Getenv`: the sibling mux builders
derive `Governance` with
`coreserve.GovernanceStatusConfigFromEnv` over the unfiltered
`getenv` (`cmd/eshu-api/repositories_boot.go`), which reads the
`ESHU_GOVERNANCE_*` keys. `ESHU_GOVERNANCE_MODE` only changes
which routes scoped or browser callers may reach, and those never
reach the local mux. PR1 should follow the sibling pattern.

Flag and reader keys are dest's own: `ESHU_API_SECRETS_IAM_COMPUTE`,
`ESHU_API_FINDINGS_READ_DSN`,
`ESHU_API_FINDINGS_READ_MAX_CONNS`, and the existing
`ESHU_API_GRAPH_READ_*` set. The graph source is opened by the
first lane that asks the memoized `graphReadRuntime`
(`cmd/eshu-api/graph_read_boot.go`). The shared findings mux has one
`Graph` field, so the shared boot step asks for it when either the
secrets-iam or the IaC flag needs it.

## P1 empirical probe (v0.8.0)

A throwaway `api` test, `TestP1ProbeSecretsIAM`, built
`coreserve.NewCoreServeMux` (production profile, neo4j backend,
shared key, a one-scope scoped-token resolver) over a `*sql.DB`
with a fake driver and a fake `GraphQuery`, then was deleted. It
passed. Variants: a recording DB returning zero rows, a DB whose
every connect fails ("dead"), a nil graph, and a nil DB.

All five routes are mounted; no valid GET returned a mux 404.

| Case | 4 list routes | posture-summary |
|---|---|---|
| shared key, empty rows | 200, 1 SQL | 200, 5 SQL + 5 Cypher |
| dead DB | 500, fixed message | 500, fixed message |
| nil graph | 200 | **500** after 5 SQL |
| nil DB | **500** | **500** |
| scoped, `scope_id` in grant | 200 | 200 |
| scoped, out of grant or non-scope anchor | 403, no store call | 403, no store call |
| no credential / wrong key | 401 | 401 |
| trailing slash | 404 | 404 |
| `/api/v1/…` straight to the library | 404 | 404 |
| `POST` | 405 | 405 |

Consequences for the seam:

- A nil graph does **not** omit the grant section. The router
  always sets a non-nil `GrantPosture`, so the OpenAPI text
  ("omitted on deployments without a graph reader") and the
  `summary.go` fallback are unreachable through this vehicle. The
  local 503 for a not-ready graph is therefore required.
- A nil DB answers 500, not 503. Flag ON with no ready reader must
  answer the local 503 before the library is touched.
- Dest rewrites `/api/v1/` to `/api/v0/` before routing
  (`api/v1alias.go`), so the library's v1 404 is not reachable
  through dest. The wave also registers slash twins; the library
  answers them 404, and the differential suite should pin that the
  ON lane does the same.

## Handler-valid differential request set

Run each against the ON lane, a standalone library mux, and the
OFF forward, with and without
`Accept: application/eshu.envelope+json`; bodies must be byte
equal. All paths start `/api/v0/secrets-iam/`.

Success:

- each list route with `?scope_id=S&limit=10`, and with
  `limit=1` and `limit=200`;
- every non-scope anchor: trust chains `chain_id`,
  `workload_object_id`, `service_account_join_key`,
  `iam_role_fingerprint`; observations `observation_id`; paths
  `path_id`, `chain_id`, `vault_mount_join_key`; gaps `gap_id`,
  `service_account_join_key`;
- every optional filter (`state`, `risk_type`, `severity`,
  `gap_type`) and every `after_*` cursor;
- `posture-summary?scope_id=S`.

Shaped rows: a scripted driver returning more than `limit` rows,
so `truncated` and `next_cursor` appear; summary buckets and graph
rows with non-zero counts; a malformed payload (decode failure).

Empty: zero rows. Lists answer `[]`. The summary answers `null`
for each empty bucket array, although the OpenAPI schema marks the
arrays required. This is upstream behavior; preserve the bytes.

400, no store call:

| Request | `detail` |
|---|---|
| list without `limit` | `limit is required` |
| `limit=0`, `201`, `x` | `limit must be between 1 and 200` |
| trust chains with no anchor | `scope_id, chain_id, workload_object_id, service_account_join_key, or iam_role_fingerprint is required` |
| observations with no anchor | `scope_id or observation_id is required` |
| access paths with no anchor | `scope_id, path_id, chain_id, or vault_mount_join_key is required` |
| gaps with no anchor | `scope_id, gap_id, or service_account_join_key is required` |
| summary without or blank `scope_id` | `scope_id is required` |

The limit check runs before the anchor check.

Scoped denial: in the library, an out-of-grant `scope_id`, and each
non-scope anchor without `scope_id`, answer 403
`scope is outside the scoped token grant`. Library-level rows for
it were never written: no eshu-api test produces that 403. Dest
never computes a 403 on these routes. Scoped callers relay to core:
`TestSecretsIAMParityRelayClasses` (`api/secretsiam_parity_test.go`)
compares the flag-on relay with the flag-off forward (status, headers,
body) for a scoped bearer and a browser session on two routes, and
`TestSecretsIAMFlagOnRelayPreservation`
(`api/secretsiam_zero_test.go`) pins that the flag-on gate relays
them on every flipped list route. For posture-summary the
counterparts are `TestSecretsIAMSummaryParityRelayClasses`
(`api/secretsiam_summary_parity_test.go`) and
`TestSecretsIAMSummaryFlagOnRelayPreservation`
(`api/secretsiam_summary_zero_test.go`).

Live differential over PostgreSQL: `TestFindingsReaderLive`
(`cmd/eshu-api/secretsiam_reader_live_parity_test.go`, CI job
`live-postgres`) compares status, body bytes, `Content-Type`, and
`Retry-After` in both `Accept` shapes between dest, reading as the
least-privilege role, and the pinned library mux as the fixture
superuser. It covers 200 with shaped rows, 200 empty, 400, and 404.
The 16 answers that are 404 (the slash and subtree spellings of the
four list routes) are routing misses, not denial rows.
posture-summary's graph leg is the same empty fake on both sides
there, so only its PostgreSQL statements are differenced.

Denial behavior is the dest gate's 401 plus that relay. Both are
proven in memory by the two tests above (the 401 by
`TestSecretsIAMFlagOnRelayPreservation`), not over PostgreSQL. Dest never computes a 403 on these routes, and
no eshu-api test produces the library's 403.

## Error shapes

| Status | Source | Body | Seen in probe |
|---|---|---|---|
| 400 | handler | `{"detail":…,"error":"Bad Request"}` | yes |
| 401 | dest gate | dest's standing unauthorized body | no (dest) |
| 403 | handler | `{"detail":"scope is outside the scoped token grant","error":"Forbidden"}` | yes |
| 500 | store failure | `{"detail":"<fixed message>","error":"Internal Server Error"}` | yes |
| 503 | graph unavailable, `Retry-After` | shared graph-read envelope | no (code) |
| 504 | graph deadline: the runner's own statement budget or a server-side transaction timeout only | shared graph-read envelope | no (code) |
| 499 | caller canceled | written by the shared failure helper | no (code) |
| 501 / 503 | unsupported profile, nil store | contract error | no; unreachable with this wiring |
| 503 | dest: flag ON, lane not ready | `backend_unavailable`, no `Retry-After` | no (dest) |
| 500 | request budget expired during a PG leg | the library's fixed 500; the seam writes its 503 only when the library wrote nothing | no (code) |
| 500 | caller deadline (seam budget or the handler's 10 s bound) expired in the graph leg | the fixed grant-posture 500, as core (`secrets-iam-graph-errors.md`) | no (code) |

Fixed 500 messages: `secrets/IAM identity trust chain query
failed`, `… privilege posture observation query failed`,
`… secret access path query failed`, `… posture gap query failed`,
`… posture summary query failed`, `… S3 external-principal grant
posture query failed`. Store error text never reaches the client.
The 400, 403, and 500 bodies stay plain even when the envelope is
requested.

Graph 503/504 depend on the `graphread.CoreGraphError` text
bridge (`internal/graphread/query_runner.go`).

The arbiter rulings on that bridge and on deadlines inside the graph
leg (dest mirrors core's caller-deadline 500) are recorded in
[secrets-iam-graph-errors.md](secrets-iam-graph-errors.md).

## Consistency, pool cost, bounds

- Consistency class: current active generation, read on the
  primary. Each list request is one autocommit statement, so one
  snapshot. Pages are keyset by `fact_id`; a generation switch
  between two pages can skip or repeat rows.
- posture-summary is **not** snapshot-consistent: five PG
  statements and five graph statements each see their own state,
  so a concurrent generation switch can produce a torn rollup.
- Pool cost per request: lists use one connection for one
  statement. posture-summary uses one connection at a time for
  five sequential statements, then one graph slot at a time for
  five statements on the shared `graphread` semaphore (shared with
  the impact, repositories, and delta-union lanes). The
  shared-key auth path issued no SQL in the probe (exactly one
  statement per list request).
- The findings pool (default 2) is shared with documentation and
  iac, so a slow family can queue this one.
- Time bounds: the PG legs have no handler timeout; the seam needs
  a whole-request budget, 30 s as in sibling lanes. The graph leg
  has the 10 s handler bound above.
- Telemetry: handlers open their own route spans
  (`query/secrets/handler_tracing.go`). Dest owes the per-route
  dispatch outcome and a reader store span, as sibling lanes do.

## Live-enablement blockers

Merging dark needs none of these; flag ON live needs all.

1. Pool budget. The primary line totals 55 per replica against a
   share of 33 (`internal/poolbudget/primary.go`), twenty-two over:
   49 before PR1, plus the findings reader's default 2 (51), plus
   the package-registry reader's default 2 (53), plus the content
   reader's default 2. Live enablement needs a re-census or a
   smaller set of enabled pools. PR1 placed the boot term after the
   repositories reader, as the twelfth term
   (`cmd/eshu-api/d4_lanes_boot.go`). The package-registry reader
   (#248-#254) opens after it as the thirteenth term and the content
   reader (#400-#406) after that as the fourteenth and last, so the
   findings check validates a twelve-term prefix and the content
   check validates the full sum (see `content-census.md`).
2. Migration set. The target database's migration ledger must
   match the pinned module's migration set. UNVERIFIED: no
   database was contacted.
3. Grant first. The role and column grants above must exist before
   the DSN and flag are set; a boot probe must refuse an
   incompatible or absent schema.
4. posture-summary only: owner consent extending the shared graph
   credential to this route, recorded at
   https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517
   (also cited in `internal/graphread/doc.go`, security boundary). It
   covers the QA environment only, not production; a production
   flag-ON needs a new consent. The graph error sentinel follow-up no
   longer gates this route: the arbiter ruling in
   `secrets-iam-graph-errors.md` accepts the text bridge, with the
   status-class tests as the drift guard on every pin bump. The
   graph-leg deadline answer now matches core (fixed 500), same file.
5. Query plan check for the non-scope anchors on populated data.
6. Live shared-key proof with the flag ON (PG, and PG plus graph
   for posture-summary).
7. posture-summary only: graph slot contention under concurrent
   impact/summary load. The summary's five statements share the one
   per-replica `graphread` slot cap with the impact, repositories,
   and delta-union lanes; measure the queueing on the target before
   flag ON.

## Not verified

- Query plans, row counts, and latency on any real database or
  graph.
- Live database, role, or migration state.
- Whether code outside `internal/query` reads `os.Getenv`
  directly during router construction, and whether construction
  issues any SQL.
- The 499, 503, and 504 rows of the error table (read from code).
- The probe used empty rows; shaped-row byte parity is the PR
  differential suites and the live differential above, over seeded
  rows, not rows from a real deployment.
