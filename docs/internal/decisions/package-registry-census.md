# Package registry read census (epic #69, vehicle and L0)

L0 record for the seven `GET /api/v0/package-registry/*` operations
in the `package_registry` section of eshu-hq/eshu-api#69
(#248-#254), taken against the pins
`github.com/eshu-hq/eshu/go/coreserve` v0.8.0 and
`github.com/eshu-hq/eshu/go`
v0.0.0-20261202222436-ee2db95fe2ec. Re-verified at coreserve
v0.8.1 (tag on eshu-hq/eshu 8de5177c20, parent
6c4ebd579a0a): the 32 sources then digest-pinned matched their
digests, unchanged from v0.8.0, so only the version constants in
`internal/packageregistryread/grants_pin_test.go` moved
(`internal/query/selector/selector.go` moved later, at v0.8.2). Re-verified at coreserve
v0.8.2 (tag on eshu-hq/eshu d798d26acc), parent 96d23482bb2d: of the 32
digest-pinned sources only `internal/query/selector/selector.go`
moved, and only in a comment, so no grant row changes. At this pin all seven rows
still forward to the core origin (`api/d4_wave.go:117-123`, family
`package_registry`, `d4ServeGated`); the vehicle flips none.
Forwarding behind the local gate is not compute ownership
(ADR-0002 section 1). This file is the L0 section only: each leaf
appends its own Outcome section when it flips its route.

## Classification

Store class is the pinned handler's actual store use
(`internal/query/package/registry`, pinned in
`internal/packageregistryread/grants_pin_test.go`). `needsDB` is the
value each leaf passes to `servePackageRegistryLocalAs`
(`api/package_registry_compute.go`); `graphReady` is required on all
seven.

| Issue | Operation | Store class | Pinned stores exercised | needsDB |
|---|---|---|---|---|
| #252 | `GET /package-registry/packages/count` | Graph | `Aggregates.CountPackageRegistryPackages` | false |
| #253 | `GET /package-registry/packages/inventory` | Graph | `Aggregates.PackageRegistryPackageInventory` | false |
| #251 | `GET /package-registry/packages` | Graph + PG | `Neo4j.Run` + `CollectorReadiness` (`collector_instances`) | true |
| #254 | `GET /package-registry/versions` | Graph + PG | `Neo4j.Run` + `CollectorReadiness` | true |
| #249 | `GET /package-registry/dependencies` | Graph + PG | `Neo4j.Run` + `CollectorReadiness` | true |
| #248 | `GET /package-registry/correlations` | PG (+ selector resolution) | `Correlations.ListPackageRegistryCorrelations` (`fact_records`, `ingestion_scopes`, `scope_generations`) + `CollectorReadiness` + Content resolution | true |
| #250 | `GET /package-registry/dependency-chains` | PG (+ selector resolution) | `ResolvePackageDependencyChains` over `Correlations` + Content resolution | true |

Why graph-only without the pool is rejected for `packages`,
`versions`, and `dependencies`. The library builds
`CollectorReadiness` only when `CoreServeDeps.DB` is set
(`serve_router.go:97-101,327`); with a nil DB the store returns
"collector list readiness database is required"
(`collector_list_readiness_postgres.go:67-69`), and on an empty
page the handler ships a 200 `readiness_unavailable` body instead
of core's verdict. So these three need the pool even though their
rows come from the graph, and the vehicle gates them on `dbReady`
like the PG-only routes. `packages/count` and `packages/inventory`
read only `Aggregates` over the graph and carry no readiness
probe, so they stay `needsDB=false`.

## Vehicle

ADR-0002 section 2: one extracted implementation, no fork. The
pinned coreserve library already mounts the package registry
handler from `deps.DB` and `deps.Graph` (`serve_router.go:325-329`:
`Neo4j`, `Content`, `Correlations`, `Aggregates`,
`CollectorReadiness`). The dest owes boot wiring and the reader
pool, not handlers.

The vehicle PR contains, and flips no route:

- Flag `ESHU_API_PACKAGE_REGISTRY_COMPUTE`, read once at boot
  (`api/package_registry_compute.go`, `WithPackageRegistryCompute`,
  `Library`, `GraphReady`, `DBReady`, `RequestBudget`), with
  `packageRegistryWaveTerminal` empty: ON and OFF both leave every
  row on the core forward until a leaf adds its `case`.
- `cmd/eshu-api/package_registry_boot.go`
  (`applyPackageRegistryCompute`, hooked into `applyD4FamilyLanes`
  after the repositories block). OFF reads only the flag. ON builds
  a package-registry coreserve mux (Profile production, GraphBackend
  neo4j, `GovernanceAudit` nil, empty getenv mirror: no package
  registry handler reads the environment) over the shared graph
  source and the probed reader pool, and only when both are
  present. A missing piece leaves the library nil, so a flipped
  route answers its own local 503, never a nil-dependency mux
  handed to the library. No route is flipped in the vehicle PR, so
  nothing answered that 503 there; the first leaf to flip a route
  (#252, below) is the first to answer it.
- `internal/packageregistryread`: lazily connecting primary-pinned
  pool (`ESHU_API_PACKAGE_REGISTRY_READ_DSN`,
  `ESHU_API_PACKAGE_REGISTRY_READ_MAX_CONNS`, default 2), grant
  census in coreserve's `AdminMutationGrant` vocabulary for
  `fact_records` (`fact_id`, `fact_kind`, `schema_version`,
  `payload`, `scope_id`, `generation_id`, `is_tombstone`),
  `ingestion_scopes` (`active_generation_id`, `payload`, `scope_id`,
  `scope_kind`; the vehicle granted only `scope_id` and
  `active_generation_id`, and #248 added `payload` and `scope_kind`
  for the repository-selector catalog read, so provision the role
  from the four-column set),
  `scope_generations` (`scope_id`, `generation_id`, `status`) and
  `collector_instances` (`collector_kind`, `enabled`,
  `deactivated_at`) taken from `correlations.go:214-246`,
  `collector_list_readiness_postgres.go:28-34` and, for #248, the
  Content catalog read in `content_reader_repository_catalog.go`, a
  dest-owned presence/privilege/shape probe, and a digest pin over
  the 32 censused core files (27 in the vehicle, five added by #248;
  see the #248 outcome below).
- The thirteenth term of the primary-line joint check
  (`cmd/eshu-api/package_registry_reader_boot.go`): it opens after
  the findings reader (the twelfth term) and validates the final full
  sum. Share stays 33 per replica; the thirteen consumers at defaults
  demand 53 (`internal/poolbudget`), twenty over, so the full set
  needs sibling pools reduced by at least 20 first, and only
  configured pools count.
- Correction (append-only, 2026-12-04): the content reader
  (#400-#406, `cmd/eshu-api/content_reader_boot.go`) then joined as
  the fourteenth and last term. The package-registry check now
  validates a thirteen-term prefix and the content check validates
  the full sum; the fourteen consumers at defaults demand 55, twenty-two
  over, so the full set needs sibling pools reduced by at least 22.
- Correction (append-only, 2026-12-05): the ops-qa primary-line
  re-census (`internal/poolbudget/primary.go`) replaced the stale 873
  standing fleet with 692 against live `max_connections = 1000`,
  raising `PrimaryPerReplicaShare()` from 33 to 124 (all fourteen
  defaults = 55 fit with 69 per replica to spare; ops-prod remains
  uncensused).

Vehicle posture: the library mux is built only when both the graph
source and the probed package-registry reader pool are present
(`cmd/eshu-api/package_registry_boot.go`), so a missing pool
leaves every flipped route on the local 503, including the
graph-only count and inventory routes. In this vehicle no route is
flipped: `packageRegistryWaveTerminal` names no path, so all seven
routes still forward to core, flag on or off, and the not-configured
503 (`servePackageRegistryLocalAs`) is unreachable until a leaf adds
a case. Each leaf's flip is what turns a missing piece into the
local 503. `needsDB` is the per-route gate a flipped route will
use. The #252 and #253 leaves may relax the boot (build the mux
with a nil DB when only the graph is ready) only with parity and
zero-core evidence that count and inventory never touch PG.

Rollback for the whole family is unsetting the one flag: no data
migrates, and the forwards return byte for byte.

Leaf order: #252, #253, #251, #254, #249, #248, #250 (graph-only
aggregates first, then the graph-plus-readiness lists, then the
correlation-store routes whose Content selector resolution needs
its own census).

## Deferred live proof (all package-registry leaves)

Every flipped route was initially proven at the handler level: the real
pinned coreserve library mux, driven through `Server.Handler`, against
hermetic scripted stores (a scripted graph and a `database/sql` Postgres
driver). Live-store proof across real PostgreSQL 18.7 and Community
Neo4j has now been added and wired into CI:

- **CLOSED in CI (`live-postgres`) — Readiness-probe SQL against a real
  role.** `internal/packageregistryread/probe_live_test.go`
  (`TestPackageRegistryReadProbeLive`, selected by `live-postgres` via
  `./internal/packageregistryread/`) proves `packageregistryread.Open`
  and `Probe` against disposable PostgreSQL 18.7: least-privilege role
  from exact `Grants()` probes `compatible` and `Open` succeeds;
  per-column necessity sweep over all 17 granted columns (explicitly
  including `#248`'s `ingestion_scopes.payload` and
  `ingestion_scopes.scope_kind`, plus schema `USAGE`) returns
  `incompatible`; superuser and read-only sessions are refused by
  `Open`; `fact_records.payload` rejects both `text` and a user
  `public.jsonb` domain; a same-named view returns `incompatible`; and a
  missing census table returns `absent`. Running live against PostgreSQL
  18.7 also caught and closed a probe bug where text-form
  `to_regclass`/`has_column_privilege` raised `SQLSTATE 42501` without
  schema `USAGE`; `probeQuery` now resolves OIDs via `pg_catalog` joins.
- **CLOSED in CI (`live-impact`) — Collector readiness on an empty
  page.** `cmd/eshu-api/package_registry_combined_live_test.go`
  (`TestPackageRegistryCombinedLive`, selected automatically by
  `live-impact` under `^Test.*CombinedLive$`) proves
  `collector_instances` readiness transitions (`not_configured` with
  disabled/deactivated/other-kind rows to `ready_zero_results` once an
  enabled, non-deactivated `package_registry` row is present) across
  `packages`, `versions`, `dependencies`, and `correlations` (and that
  `dependency-chains` omits `collector_readiness`), byte-identical to
  direct `coreserve.NewCoreServeMux`.
- **CLOSED in CI (`live-impact`) — Correlation SQL semantics.**
  `TestPackageRegistryCombinedLive` proves active-generation join
  (`ingestion_scopes.active_generation_id` + `scope_generations.status =
  'active'`), `is_tombstone = FALSE`, `fact_kind` filtering, keyset
  pagination (`after_correlation_id`), JSONB filters, two-phase
  `dependency-chains` array filters (`package_ids`,
  `relationship_kinds`), Content catalog `MatchRepositories` over
  `ingestion_scopes.{scope_id,scope_kind,payload}`, and Neo4j
  `(:Repository)` fallback against live PostgreSQL 18.7 + Community
  Neo4j, byte-identical to direct `coreserve.NewCoreServeMux`.
- **CLOSED in CI (`live-impact`) — Graph reads against Neo4j.**
  `TestPackageRegistryCombinedLive` proves live Neo4j reads across
  `(:Package)`, `(:PackageVersion)` + `[:HAS_VERSION]`,
  `(:PackageDependency)-[:DEPENDS_ON_PACKAGE]->(:Package)`, and
  `(:Repository)` for all seven routes (`#248`–`#254`), with zero
  core-origin HTTP calls flag-ON and verified flag-OFF forward rollback.
- **DEFER: Boot coupling (`cmd/eshu-api/package_registry_boot.go`).**
  The library mux still requires both graph and probed PG reader pool at
  boot (graph-only `#252`/`#253` do not mount with a nil DB); relaxing
  that boot coupling remains deferred per arbiter ruling.
- **DEFER: Inventory `offset=10000` suppression boundary (`#253`).**
  The live and hermetic seeds test pagination and offset-past-the-end
  rather than seeding >10,000 inventory buckets to exercise `next_offset`
  suppression at the offset cap.
- **DEFER: Production latency.** Absolute numbers against production
  scale. The in-process benchmarks in `docs/internal/w5-latency.md` are dest-side
  only and exclude both stores; they carry an ordering, not a wall-time
  claim.
- **Deploy-time grant (operator step).** A role granted from the vehicle
  manifest probes `incompatible` once #248 adds the `ingestion_scopes`
  columns (`payload`, `scope_kind`), so the role must be re-granted
  before the flag is enabled; `TestPackageRegistryReadProbeLive` proves
  the `incompatible` verdict, while the operator rollout step itself
  happens at deploy time.

## Deferred to the #248 census

Whether `ResolveExactForAccess` reaches a Content read for a
`repository_id` selector under the shared key, and the Content
grant columns that read would need. The vehicle grants name none:
the probe is at-least on sufficiency (not on destructive
or uncensused privilege, #709) and additive on the census,
so the #248 leaf adds those
columns to `internal/packageregistryread.Grants` and re-pins if its
census finds a Content read. Until then `correlations` and
`dependency-chains` must not flip.

Resolved by #248 (see its Outcome section): yes. Every
`repository_id` value that is not a canonical id reads
`ingestion_scopes` (`scope_id`, `scope_kind`, `payload`) through the
Content catalog. The grant manifest and the digest pin now cover that
read for both routes that resolve a selector.

## Outcome (#252 packages/count, pilot leaf)

#252 flips `GET /api/v0/package-registry/packages/count` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_count.go`
(`servePackageRegistryPackagesCountRouted`,
`servePackageRegistryPackagesCountLocal`). It is the first flipped
route of the family; the other six keep forwarding.

- Store class: graph-only. The pinned handler
  (`internal/query/package/registry/aggregates_handler.go`) reads
  `Aggregates.CountPackageRegistryPackages` over `(:Package)` (two
  graph reads: the filtered total and the per-ecosystem rollup) and
  nothing else; `needsDB=false`, so readiness requires `graphReady`
  only. The library's own `query.package_registry_aggregate` span and
  the dest's `graphread.impact_graph_query` neo4j store span are the
  local evidence.
- Boot posture unchanged (this leaf does not touch
  `cmd/eshu-api/package_registry_boot.go` or the pool): the library
  mux exists only when the boot built it over both the graph and the
  probed reader pool, so in a deployment without the pool the route
  still answers the local 503. The seam is ready for relaxing that
  later; this leaf proves the route never reads Postgres by serving
  every spelling over a deliberately dead DB handle and getting the
  handler 200 (`TestPackageRegistryCountOnUsesNoCore`), and that an
  unready reader flag still serves when a library is attached
  (`TestPackageRegistryCountReadiness`). Relaxing the boot remains a
  separate decision with its own evidence.
- Twins: no package-registry row is in `d4SlashSkip`, so
  `/packages/count/` is registered on the same gated terminal. The
  library mounts the exact path only, so the slash spelling answers the
  library's local 404, byte-identical to the core forward (parity
  corpus); `/api/v1/...` rides the alias middleware to the same result.
- Parity (`api/package_registry_count_parity_test.go`): ON through
  the lane vs the pinned library mounted directly behind the same
  middleware over one scripted graph, and the flag-OFF forward to a
  core origin running that library vs ON, with per-leg core-origin
  counting so a stuck switch cannot pass. Corpus: default, both
  Accepts, each of the five scope filters, padded value, combined and
  contradicting scope, no-match and empty-corpus zero 200s, the closed
  visibility enum 400 (including case), ignored inventory params,
  trailing-slash twin, v1 alias; graph failures (total read, ecosystem
  rollup) answer the fixed 500 with no backend text, and a graph
  deadline answers its shared 5xx verdict. Status, every handler-set
  header, and the body compare exactly; no clock field needed
  normalizing.
- Deny: foreign and session credentials relay to core explicitly;
  junk and no credential take the standing 401 with zero core contact;
  the library is never entered by a non-shared-key class
  (`TestPackageRegistryCountDenyMatrix`, all four spellings). The
  authorizer allow (shared key) and deny (non-all-scopes caller on the
  local seam) observations and the matching dispatch outcomes are
  pinned in `TestPackageRegistryCountDenyTelemetry`.
- Flag-OFF identity: every spelling forwards exactly once and returns
  the core status, header, and body untouched, library never entered
  (`TestPackageRegistryCountFlagOffIdentity`, plus the narrowed vehicle
  matrix, which at this outcome held the six then-unflipped rows to the
  forward and OFF to all seven; later outcomes shrink that set).
- Zero-core: `RouteClaim{shared-key}` for
  `Server.servePackageRegistryPackagesCountLocal` with
  `AssertNoCorePath`, plus the runtime proof (core counter, stub core,
  and `http.DefaultTransport` tripwire all zero on the real library
  serve).
- Budget: a library that never answers under a short budget answers
  the fixed 503 with `Retry-After: 1`, zero core contact, dispatch
  filed as `local_retryable_503` from the answer written; unready graph
  and absent library answer the not-configured 503 (`local_503`).
- Telemetry: no new metric or span. `dispatchOutcome` is filed from the
  written answer, the family authorizer observation rides
  `servePackageRegistryLocalAs`, and the library span is observed on
  the ON leg.
- Latency (`api/package_registry_count_bench_test.go`, 2000
  iterations x3, dest-side only, fixed-body library vs stub core):
  local 5.8-6.4 us/op vs relay 44.4-45.5 us/op. See
  `docs/internal/w5-latency.md`; absolute numbers ride live proof.
- Read-only: the flipped path performs no writes; the pinned count
  store runs two read-only graph queries.
- Rollback: unset the flag. No data migrates; the forward returns byte
  for byte (OFF leg of the dual differential).
- Reusable scaffolding for the sibling leaves lives in
  `api/package_registry_leaf_helpers_test.go` (scripted graph fake,
  direct-mount builder, ON-lane harness, dual differential runner,
  library span observer). Each leaf adds its path to
  `packageRegistryFlippedPaths` (`api/package_registry_flipset_test.go`).

## Outcome (#253 packages/inventory)

#253 flips `GET /api/v0/package-registry/packages/inventory` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`, the second flipped route of the
family and the sibling of the #252 pilot: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_inventory.go`
(`servePackageRegistryPackagesInventoryRouted`,
`servePackageRegistryPackagesInventoryLocal`) and the path added to
`packageRegistryFlippedPaths`. It builds on #252: the flip set is now
two paths (`packages/count` from #252, `packages/inventory` from #253)
and the other five keep forwarding.

- Store class: graph-only. The pinned handler
  (`internal/query/package/registry/aggregates_handler.go`,
  `packageRegistryPackageInventory`) reads
  `Aggregates.PackageRegistryPackageInventory`
  (`aggregates.go`) and nothing else: one grouped `(:Package)` read
  over the closed `group_by` enum with `SKIP $offset LIMIT $limit`
  (the handler asks `limit+1` to detect truncation). It touches no
  `Content`, `Correlations`, or `CollectorReadiness` store, so
  `needsDB=false` and readiness requires `graphReady` only. The
  library's own `query.package_registry_aggregate` span (the count
  route shares the name; the `http.route` attribute names this route)
  and the dest's `graphread.impact_graph_query` neo4j store span are
  the local evidence.
- Boot posture unchanged (no edit to `cmd/eshu-api`): the library mux
  exists only when the boot built it over both the graph and the
  probed reader pool, so without the pool the route still answers the
  local 503. The route is proven never to read Postgres by serving
  every spelling over a deliberately dead DB handle and getting the
  handler 200 (`TestPackageRegistryInventoryOnUsesNoCore`), and an
  unready reader flag still serves when a library is attached
  (`TestPackageRegistryInventoryReadiness`). Relaxing the boot
  remains a separate decision with its own evidence.
- Twins: `/packages/inventory/` rides the same gated terminal and
  answers the library's local 404, byte-identical to the core forward;
  `/api/v1/...` rides the alias middleware to the same result.
- Parity (`api/package_registry_inventory_parity_test.go`): the same
  dual differential as #252 (ON vs the pinned library mounted directly
  behind the same middleware, and flag-OFF forward to a core origin
  running that library vs ON, with per-leg core-origin counting).
  Corpus: default and both Accepts, every `group_by` dimension (empty
  and padded value), the `limit`/`offset` page window (truncation with
  `next_offset`, second and last page, exact fit, offset past the end,
  both bounds, and a `limit=1&offset=10000` row that exercises
  offset-past-the-end only: the seed has 5 buckets, so the library's
  `next_offset` suppression at the offset cap is not reached by this
  corpus), the five
  scope filters alone and combined, no-match and empty-corpus zero
  buckets, ignored unknown parameters, every 400 shape (`group_by`
  enum and case, visibility enum and case, limit text/zero/negative/over
  max, offset text/negative/over max), trailing-slash twins and the v1
  alias; graph failures: the grouped read answers the fixed 500 with no
  backend text, a graph deadline answers the 504 verdict, and
  graph-unavailable answers the retryable 503 with `Retry-After`. The
  handler's 400s answer before any graph read
  (`TestPackageRegistryInventoryValidationNeverReadsGraph`). There is
  no cursor: `offset`/`next_offset` is the continuation. Status,
  every handler-set header, and the body compare exactly; no clock
  field needed normalizing.
- Deny: foreign and session credentials relay to core explicitly; junk
  and no credential take the standing 401 with zero core contact; the
  library is never entered by a non-shared-key class
  (`TestPackageRegistryInventoryDenyMatrix`, all four spellings). The
  authorizer allow (shared key) and deny (non-all-scopes caller on the
  local seam) observations and the matching dispatch outcomes are
  pinned in `TestPackageRegistryInventoryDenyTelemetry`.
- Flag-OFF identity: every spelling forwards exactly once and returns
  the core status, header, and body untouched, library never entered
  (`TestPackageRegistryInventoryFlagOffIdentity`, plus the vehicle
  matrix, which at this outcome held the five then-unflipped rows to the
  forward and OFF to all seven; later outcomes shrink that set).
- Zero-core: `RouteClaim{shared-key}` for
  `Server.servePackageRegistryPackagesInventoryLocal` with
  `AssertNoCorePath`, plus the runtime proof (core counter, stub core,
  and `http.DefaultTransport` tripwire all zero on the real library
  serve).
- Budget: a library that never answers under a short budget answers
  the fixed 503 with `Retry-After: 1`, zero core contact, dispatch
  filed as `local_retryable_503`; unready graph and absent library
  answer the not-configured 503 (`local_503`). The dispatch outcome
  follows the written answer: the handler 500 and the graph 504 file
  `local_ok`, the graph-unavailable retryable 503 files
  `local_retryable_503`
  (`TestPackageRegistryInventoryGraphFailureFilesFromWrittenAnswer`).
- Telemetry: no new metric or span; same signals as #252.
- Latency (`api/package_registry_inventory_bench_test.go`, 2000
  iterations x3, dest-side only, fixed-body library vs stub core):
  local 5.9-6.2 us/op vs relay 44.3-45.0 us/op, 41 vs 133 allocs/op
  (an earlier run under host load read 8.1-13.1 vs 76.5-85.2; the
  paired ratio held). See
  `docs/internal/w5-latency.md`; absolute numbers ride live proof.
- Read-only: the flipped path performs no writes; the pinned store
  runs one read-only graph query.
- Rollback: unset the flag. No data migrates; the forward returns byte
  for byte (OFF leg of the dual differential).
- Scaffolding: reused from `api/package_registry_leaf_helpers_test.go`
  unchanged; the scripted graph's bucket arm already serves the grouped
  read with its ordering and `SKIP`/`LIMIT`, so no `extra` hook was
  needed.

## Outcome (#251 packages list)

#251 flips `GET /api/v0/package-registry/packages` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_packages.go`
(`servePackageRegistryPackagesRouted`,
`servePackageRegistryPackagesLocal`). It is the first Graph + PG leaf
and the third flipped route of the family, stacked on #252 and #253:
the flip set is now three paths (`packages/count` from #252,
`packages/inventory` from #253, `packages` from #251) and the other
four (`correlations`, `dependency-chains`, `versions`, `dependencies`)
keep forwarding.

- Store class: graph + PG, `needsDB=true`. The pinned handler
  (`internal/query/package/registry/handler.go`, `listPackages`) reads
  the package page with `Neo4j.Run` (anchored by `package_id`, by
  `ecosystem` + `name`, or by `ecosystem`; ordered `ecosystem`,
  `normalized_name`, `uid`; `LIMIT limit+1`), then the version counts
  for the page with one `MATCH (v:PackageVersion) WHERE v.package_id
  IN $package_ids` read (skipped on an empty page), and on an EMPTY
  page only attaches the collector readiness envelope through
  `CollectorReadiness` (`collector_readiness.go`; a non-empty page
  never probes). The probe is a single existence read over
  `collector_instances` (`collector_list_readiness_postgres.go`).
- Why `needsDB=true`: with no pool the library still mounts this route
  and its readiness store errors "collector list readiness database is
  required", which the handler turns into a 200 `readiness_unavailable`
  body where core, with a pool, answers `ready_zero_results` or
  `not_configured`. Serving that locally would be a silent parity
  break, so readiness requires `graphReady` AND `dbReady`; an unready
  pool is the local 503, never a library answer
  (`TestPackageRegistryPackagesReadiness/db_unready` first pins the
  poolless library's `readiness_unavailable` 200 as the premise, then
  proves the gate keeps it off the wire with zero library contact).
- Grants: the library's readiness probe needs `collector_instances`
  (`collector_kind`, `enabled`, `deactivated_at`), which the vehicle
  grant manifest already names
  (`internal/packageregistryread/grants.go`, the `collector_instances`
  row: `Columns: collector_kind, deactivated_at, enabled`), so this
  leaf changes no grant, no probe, and no pin. The shared key is the
  all-scopes caller (`RepositoryAccessFilterFromContext` returns
  `AllScopes` for the shared mode), so the handler's scoped gates, the
  correlation store and the name-anchor candidate reads, are never
  entered on this lane; the page reads touch only the graph and the
  one probe table.
- Boot posture unchanged (this leaf does not touch
  `cmd/eshu-api/package_registry_boot.go`, `internal/packageregistryread`,
  `server.go`, or `boot.go`): the library mux exists only when the
  boot built it over both the graph and the probed reader pool.
- Twins: no package-registry row is in `d4SlashSkip`, so `/packages/`
  is registered on the same gated terminal. The library mounts the
  exact path only, so the slash spelling answers the library's local
  404, byte-identical to the core forward (parity corpus);
  `/api/v1/...` rides the alias middleware to the same result.
- Parity (`api/package_registry_packages_parity_test.go`, scripted
  Postgres world in `api/package_registry_pg_helpers_test.go`): ON
  through the lane vs the pinned library mounted directly behind the
  same middleware over one scripted graph and Postgres world, and the
  flag-OFF forward to a core origin running that library vs ON, with
  per-leg core-origin counting so a stuck switch cannot pass. Corpus:
  both Accepts; by-ecosystem, by-`package_id`, by-`name`, a shared
  name across registries; truncation at limit 1 and 2, exact fit, max
  limit 200, a row with no uid filed as an identity issue; the
  ignored `cursor` and unknown parameters; the 400 shapes (missing,
  zero, negative, over-max, non-numeric `limit`; `name` without
  `ecosystem`; no anchor); the empty page over four Postgres worlds, three
  verdicts (collector configured -> `ready_zero_results`, not configured or
  another kind only -> `not_configured`, probe failure -> the
  library's `readiness_unavailable` 200 with no backend text); page
  read, version-count read, and deadline graph failures answering the
  fixed 500s or the shared 5xx verdict; trailing-slash twin and v1
  alias. Status, every handler-set header, and the body compare
  exactly; no clock field needed normalizing. The probe is asserted to
  run only on an empty page and the version-count read only on a
  non-empty one.
- Deny: foreign and session credentials relay to core explicitly;
  junk and no credential take the standing 401 with zero core
  contact; the library is never entered by a non-shared-key class
  (`TestPackageRegistryPackagesDenyMatrix`, all four spellings). The
  authorizer allow and deny observations and the matching dispatch
  outcomes are pinned in `TestPackageRegistryPackagesDenyTelemetry`.
- Flag-OFF identity: every spelling forwards exactly once and returns
  the core status, header, and body untouched, library never entered
  (`TestPackageRegistryPackagesFlagOffIdentity`, plus the vehicle
  matrix, which now holds four unflipped rows to the forward and OFF
  to all seven). The vehicle seam test that used `packages` as its
  still-forwarding row now uses `dependency-chains`.
- Zero-core: `RouteClaim{shared-key}` for
  `Server.servePackageRegistryPackagesLocal` with `AssertNoCorePath`,
  plus the runtime proof (core counter, stub core, and
  `http.DefaultTransport` tripwire all zero on the real library
  serve); the empty-page serve proves the readiness probe read the
  scripted Postgres world.
- Budget and readiness: a library that never answers under a short
  budget answers the fixed 503 with `Retry-After: 1`, zero core
  contact, dispatch filed as `local_retryable_503`; unready graph,
  unready pool (the new gate), and absent library answer the
  not-configured 503 (`local_503`), library untouched.
- Telemetry: no new metric or span. `dispatchOutcome` is filed from the
  written answer, the family authorizer observation rides
  `servePackageRegistryLocalAs`, and the library span
  `query.package_registry_packages` plus the dest's
  `graphread.impact_graph_query` neo4j store span are the local
  evidence. The library's Postgres probe emits no dest store span;
  the repositories PG precedent asserts the graph span only.
- Latency (`api/package_registry_packages_bench_test.go`, 2000
  iterations x3, dest-side only, fixed-body library vs stub core):
  local 5.9-6.5 us/op vs relay 44.6-45.6 us/op. See
  `docs/internal/w5-latency.md`; absolute numbers ride live proof.
- Read-only: the flipped path performs no writes; the library runs
  read-only graph queries and one read-only existence probe.
- Rollback: unset the flag. No data migrates; the forward returns byte
  for byte (OFF leg of the dual differential).
- Reusable PG scaffolding for the sibling PG leaves (#254, #249,
  #248) is `api/package_registry_pg_helpers_test.go` (scripted
  `database/sql` driver: collector probe per kind, forced failure,
  an `extra` hook for other tables, statement and probe recording)
  with `runPackageRegistryDualDifferentialOver` in
  `api/package_registry_leaf_helpers_test.go`. The leaf adds its path
  to `packageRegistryFlippedPaths`.

## Outcome (#254 versions list)

#254 flips `GET /api/v0/package-registry/versions` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_versions.go`
(`servePackageRegistryVersionsRouted`,
`servePackageRegistryVersionsLocal`). It is the second Graph + PG leaf
and the fourth flipped route of the family (after #252 count, #253
inventory, and #251 packages), the same shape as #251; the other three
(`correlations`, `dependency-chains`, `dependencies`) keep forwarding.

- Store class: graph + PG, `needsDB=true`. The pinned handler
  (`internal/query/package/registry/handler.go`, `listVersions`)
  validates `limit` (1-200, required) and then `package_id`
  (required), reads the package's versions with one `Neo4j.Run`
  (`MATCH (p:Package {uid: $package_id})-[:HAS_VERSION]->(v:PackageVersion)`,
  `ORDER BY v.version, v.uid`, `LIMIT limit+1`), and on an EMPTY page
  only attaches the collector readiness envelope through
  `CollectorReadiness` (a non-empty page never probes). The probe is
  the same single existence read over `collector_instances` as #251.
  There is no second graph read.
- Why `needsDB=true`: identical to #251. With no pool the library
  still mounts the route and the handler turns the readiness store
  error into a 200 `readiness_unavailable` body where core answers
  `ready_zero_results` or `not_configured`. Readiness requires
  `graphReady` AND `dbReady`; an unready pool is the local 503
  (`TestPackageRegistryVersionsReadiness/db_unready` pins the poolless
  library's `readiness_unavailable` 200 as the premise, then proves
  the gate keeps it off the wire with zero library contact).
- Grants: unchanged. The probe needs only the `collector_instances`
  columns already in the vehicle grant manifest
  (`internal/packageregistryread/grants.go`); no grant, probe, or pin
  changes. The shared key is the all-scopes caller, so
  `packageRegistryVersionsGate` returns false at its `!access.Scoped()`
  check, so the scoped anchor resolution through the correlation
  store is never entered; the lane touches only the graph and the one
  probe table.
- Boot posture unchanged (no edit to
  `cmd/eshu-api/package_registry_boot.go`, `internal/packageregistryread`,
  `server.go`, or `boot.go`).
- Twins: no package-registry row is in `d4SlashSkip`, so `/versions/`
  is registered as a subtree on the same gated terminal, which also
  catches `/versions/probe`. The library mounts the exact path only,
  so the slash and subtree spellings answer the library's local 404,
  byte-identical to the core forward (parity corpus); `/api/v1/...`
  rides the alias middleware to the same result.
- Parity (`api/package_registry_versions_parity_test.go`, scripted
  Postgres world from `api/package_registry_pg_helpers_test.go`):
  ON through the lane vs the pinned library mounted directly, and the
  flag-OFF forward to a core origin running that library vs ON, with
  per-leg core-origin counting. Corpus: both Accepts; a five-version
  package carrying every flag (`is_yanked`, `is_unlisted`,
  `is_deprecated`, `is_retracted`) and string, `time.Time`, nil, and
  zero `published_at`; truncation at limit 1 and 2, exact fit, max
  limit 200, padded `limit` and `package_id`; ignored extra
  parameters; the 400 shapes (missing, zero, negative, over-max,
  non-numeric `limit`; missing, empty, and blank `package_id`; no
  parameters); the empty page (unknown package, package with no
  versions) over three Postgres worlds (collector configured ->
  `ready_zero_results`, not configured or another kind only ->
  `not_configured`, probe failure -> the library's
  `readiness_unavailable` 200 with no backend text); a graph read
  failure answering the fixed 500 and a deadline answering the shared
  5xx verdict; trailing-slash twin, `/versions/probe` subtree twin,
  and the v1 alias of each. Status, every handler-set header, and the
  body compare exactly; no clock field needed normalizing. The
  non-empty and 400 rows assert zero Postgres statements; the probe
  runs only on an empty page.
- Deny: foreign and session credentials relay to core explicitly;
  junk and no credential take the standing 401 with zero core
  contact; the library is never entered by a non-shared-key class
  (`TestPackageRegistryVersionsDenyMatrix`, all six spellings). The
  authorizer allow and deny observations and the dispatch outcomes
  are pinned in `TestPackageRegistryVersionsDenyTelemetry`.
- Flag-OFF identity: every spelling forwards exactly once and returns
  the core status, header, and body untouched, library never entered
  (`TestPackageRegistryVersionsFlagOffIdentity`, plus the vehicle
  matrix, now holding three unflipped rows to the forward and OFF to
  all seven).
- Zero-core: `RouteClaim{shared-key}` for
  `Server.servePackageRegistryVersionsLocal` with `AssertNoCorePath`,
  plus the runtime proof (core counter, stub core, and
  `http.DefaultTransport` tripwire all zero on the real library
  serve); the empty-page serve proves the readiness probe read the
  scripted Postgres world.
- Budget and readiness: a library that never answers under a short
  budget answers the fixed 503 with `Retry-After: 1`, zero core
  contact, dispatch filed as `local_retryable_503`; unready graph,
  unready pool, and absent library answer the not-configured 503
  (`local_503`), library untouched.
- Telemetry: no new metric or span. `dispatchOutcome` is filed from
  the written answer, the family authorizer observation rides
  `servePackageRegistryLocalAs`, and the library span
  `query.package_registry_versions` plus the dest's
  `graphread.impact_graph_query` neo4j store span are the local
  evidence.
- Latency (`api/package_registry_versions_bench_test.go`, 2000
  iterations x3, dest-side only, fixed-body library vs stub core):
  local 5.7-6.5 us/op vs relay 44.3-45.4 us/op. See
  `docs/internal/w5-latency.md`; absolute numbers ride live proof.
- Read-only: the flipped path performs no writes.
- Rollback: unset the flag. No data migrates.

## Outcome (#249 dependencies list)

#249 flips `GET /api/v0/package-registry/dependencies` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_dependencies.go`
(`servePackageRegistryDependenciesRouted`,
`servePackageRegistryDependenciesLocal`). It is the third Graph + PG
leaf (after #251 and #254) and the fifth flipped route of the family
(after #252 count, #253 inventory, #251 packages, and #254 versions);
the other two (`correlations`, `dependency-chains`) keep forwarding.

- Store class: graph + PG, `needsDB=true`. The pinned handler
  (`internal/query/package/registry/dependencies_handler.go`,
  `listDependencies`) reads one page with `Neo4j.Run`
  (`DependenciesCypher`: `(:PackageDependency)-[:DEPENDS_ON_PACKAGE]->(:Package)`,
  selected by `package_id` or `version_id`, windowed by the
  `(after_version_id, after_dependency_id)` cursor pair, ordered
  `version_id`, `uid`, `LIMIT limit+1`), then attaches the collector
  readiness envelope through `CollectorReadiness`
  (`attachCollectorListReadiness`, `dependencies_handler.go:105`).
  `collectorListReadiness` (`collector_readiness.go`) consults the
  probe only on an EMPTY page; a non-empty page is classified
  `ready_with_results` without it. Unlike packages there is no second
  graph read: no version-count statement exists on this route.
- Required parameters (handler order, all answered before any store
  read): `limit` (1..200), at least one of `package_id` or
  `version_id`, and `after_version_id` / `after_dependency_id` either
  both present or both absent; each violation is a 400. When both
  selectors are given the Cypher filters on both.
- Why `needsDB=true`: same as #251. With no pool the library still
  mounts this route and its readiness store errors, which the handler
  turns into a 200 `readiness_unavailable` body where core, with a
  pool, answers `ready_zero_results` or `not_configured`. Readiness
  therefore requires `graphReady` AND `dbReady`; an unready pool is the
  local 503, never a library answer
  (`TestPackageRegistryDependenciesReadiness/db_unready` pins the
  poolless library's `readiness_unavailable` 200 as the premise, then
  proves the gate keeps it off the wire with zero library contact).
- Grants: the only Postgres statement on this route is the readiness
  probe over `collector_instances`, already in the vehicle grant
  manifest (`internal/packageregistryread/grants.go`), so this leaf
  changes no grant, no probe, and no pin. The shared key is the
  all-scopes caller, so `packageRegistryDependenciesGate`
  (`scoped_gates.go`) falls through its `access.Scoped()` check: the
  `version_id` to owning-package anchor resolution and the scoped
  correlation reads are never entered on this lane.
- Boot posture unchanged (this leaf does not touch
  `cmd/eshu-api/package_registry_boot.go`, `internal/packageregistryread`,
  `server.go`, or `boot.go`).
- Twins: no package-registry row is in `d4SlashSkip`, so
  `/dependencies/` is registered on the same gated terminal. The
  library mounts the exact path only, so the slash spelling answers
  the library's local 404, byte-identical to the core forward (parity
  corpus); `/api/v1/...` rides the alias middleware to the same
  result.
- Parity (`api/package_registry_dependencies_parity_test.go`, scripted
  Postgres world from `api/package_registry_pg_helpers_test.go`, the
  graph answered through the shared fake's `extra` hook): ON through
  the lane vs the pinned library mounted directly behind the same
  middleware, and the flag-OFF forward to a core origin running that
  library vs ON, with per-leg core-origin counting. Corpus: both
  Accepts; by `package_id`, by `version_id`, both together; truncation
  at limit 1 and 2 with `next_cursor`, exact fit with none, max limit
  200; the cursor pair mid-version, across versions, and past the end;
  the ignored unknown parameter; the 400 shapes (missing, zero,
  negative, over-max, non-numeric `limit`; no selector; either cursor
  half alone; cursor without selector); the empty page over four
  Postgres worlds, three verdicts (collector configured ->
  `ready_zero_results`, not configured or another kind only ->
  `not_configured`, probe failure ->
  the library's `readiness_unavailable` 200 with no backend text); a
  graph read failure answering the fixed 500 and a deadline answering
  the shared 5xx verdict; trailing-slash twin and v1 alias. Status,
  every handler-set header, and the body compare exactly; no clock
  field needed normalizing.
- No Postgres on non-empty pages: the non-empty and 400 rows run over
  a world whose collector is configured and assert zero readiness
  probes and zero Postgres statements recorded; the zero-core serve
  asserts one probe on the empty page and none on the non-empty one.
- Deny: foreign and session credentials relay to core explicitly;
  junk and no credential take the standing 401 with zero core
  contact; the library is never entered by a non-shared-key class
  (`TestPackageRegistryDependenciesDenyMatrix`, all four spellings).
  The authorizer allow and deny observations and the matching dispatch
  outcomes are pinned in `TestPackageRegistryDependenciesDenyTelemetry`.
- Flag-OFF identity: every spelling forwards exactly once and returns
  the core status, header, and body untouched, library never entered
  (`TestPackageRegistryDependenciesFlagOffIdentity`, plus the vehicle
  matrix, which now holds two unflipped rows to the forward and OFF
  to all seven).
- Zero-core: `RouteClaim{shared-key}` for
  `Server.servePackageRegistryDependenciesLocal` with
  `AssertNoCorePath`, plus the runtime proof (core counter, stub core,
  and `http.DefaultTransport` tripwire all zero on the real library
  serve).
- Budget and readiness: a library that never answers under a short
  budget answers the fixed 503 with `Retry-After: 1`, zero core
  contact, dispatch filed as `local_retryable_503`; unready graph,
  unready pool, and absent library answer the not-configured 503
  (`local_503`), library untouched.
- Telemetry: no new metric or span. `dispatchOutcome` is filed from the
  written answer, the family authorizer observation rides
  `servePackageRegistryLocalAs`, and the library span
  `query.package_registry_dependencies` plus the dest's
  `graphread.impact_graph_query` neo4j store span are the local
  evidence. The library's Postgres probe emits no dest store span.
- Latency (`api/package_registry_dependencies_bench_test.go`, 2000
  iterations x3, dest-side only, fixed-body library vs stub core):
  local cost about 5 to 11 times less than the relay on two hosts
  (5.8-6.4 vs 45.2-46.4 us/op on one, ~22-38 vs ~211-249 on a slower
  one); the ordering is the claim, absolute figures are host-relative.
  See `docs/internal/w5-latency.md`; absolute numbers ride the deferred live
  proof.
- Read-only: the flipped path performs no writes; the library runs one
  read-only graph query and one read-only existence probe.
- Rollback: unset the flag. No data migrates; the forward returns byte
  for byte (OFF leg of the dual differential).

## Outcome (#248 correlations)

#248 flips `GET /api/v0/package-registry/correlations` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in `api/package_registry_compute_correlations.go`
(`servePackageRegistryCorrelationsRouted`,
`servePackageRegistryCorrelationsLocal`). It is the sixth flipped
route of the family (after #252 count, #253 inventory, #251 packages,
#254 versions, and #249 dependencies) and the first one that resolves
a repository selector; the remaining one (`dependency-chains`) keeps
forwarding.

- Store class: graph + PG + Content, `needsDB=true`. The L0 table
  lists this row as PG plus selector resolution. The pinned handler
  (`internal/query/package/registry/correlation_handler.go`
  `listCorrelations`, lines 40-132) answers the 400s first (limit at
  52-55, missing selector at 56-61). The shared key resolves
  `AllScopes` (`querycontract/repository_authz_context.go:26-27`), so
  the empty-access branch (62-66) is never taken. The handler then
  resolves the selector through
  `selector.ResolveForRequestWithAccess(h.Neo4j, h.Content, ...)`
  (67-78), reads the correlation store (93-105,
  `correlations.go:214-246`, active-generation filter `:216-225`), and
  attaches the collector readiness probe. The probe reads
  `collector_instances` only when the page is empty (125).
- Content-leg finding (the deferred item). The library builds
  `Content` from the same pool as the correlation store: with
  `deps.DB` set, `serve_router.go:98-106` wires
  `NewContentReaderWithReadStore(reader)`, and `serve_router.go:322-328`
  hands it to the package registry handler. With a nil DB, `Content`
  is nil. `ResolveExactForAccess` (`selector/selector.go:186-294`)
  behaves as follows, per selector form:
  - `package_id` only, or an empty or blank `repository_id`: returns
    at once (193-196). No catalog read and no graph read.
  - Canonical id (`repo://`, `repo-`, `repository:`,
    `LooksCanonicalRepositoryID` 392-396): returns the id after
    `AllowsRepositoryID` (197-202), which is always true for
    all-scopes. No catalog read and no graph read.
  - Any other value (a name, path, local path, remote URL, repo slug,
    or scope id): calls `content.MatchRepositories` (204-218). That is
    `content_reader_repository_catalog.go:147-200`, one SELECT over
    `ingestion_scopes` reading `scope_id`, `scope_kind` (the
    `scope_kind = 'repository'` predicate), and `payload` (the
    `repo_id`, `id`, `name`, `repo_name`, `repo_slug`, `path`,
    `local_path`, and `remote_url` JSONB subfields). One catalog match
    resolves the selector. More than one answers the 409 ambiguity
    body. Zero matches fall through to the graph `(:Repository)`
    lookup (220-291), with no access predicate for all-scopes
    (`repository_authz.go:131-159`). The graph lookup resolves, answers
    409, or answers 404.
  - A scope id is a catalog SQL match (`scope_id = $1`, line 165), but
    `CatalogMatches` has no scope-id basis (`selector.go:428-447`). So
    a scope-id selector reads the catalog and then the graph. It
    resolves only if the graph knows that value.
  - A catalog read failure answers the fixed 500 `repository selector
    lookup failed` (206-208, `writeResolveFailure` 337-353).
- Grants. The catalog read needs `ingestion_scopes.scope_kind` and
  `ingestion_scopes.payload`, which the vehicle manifest lacked.
  `internal/packageregistryread/grants.go` extends the
  `ingestion_scopes` row additively from (`active_generation_id`,
  `scope_id`) to (`active_generation_id`, `payload`, `scope_id`,
  `scope_kind`). `payload` is `jsonb` (`001_ingestion_scopes.sql`), so
  the probe's existing shape check covers it without a probe change.
  `grants_test.go` pins the rendered statement. `grants_pin_test.go`
  adds 5 digests, moving the census from 27 to 32 files:
  `content_reader.go`, `content_reader_repository_catalog.go`,
  `selector/selector.go`, `querycontract/repository_authz.go`, and
  `querycontract/repository_authz_context.go`. The selector and the
  access-context file join `legDispatchSources`. The same selector
  call sits in `dependency_chains_handler.go:74-78`, so this grant
  also covers the #250 catalog leg.
- Boot posture unchanged (`cmd/eshu-api`, `server.go`, and `boot.go`
  untouched): the library mux exists only when the boot built it over
  both the graph and the probed reader pool, so `Content` is always
  non-nil on the served lane. **Grant before deploy:** a role
  provisioned from the vehicle manifest probes `incompatible`
  (missing `ingestion_scopes.payload` and `ingestion_scopes.scope_kind`).
  That keeps the whole lane on the local 503 until the role is
  re-granted and the process restarted.
- Why `needsDB=true`: a poolless library answers a `package_id`
  request with a 500, because its correlation store has no database.
  It also skips the catalog leg for a name selector, because its
  `Content` is nil. Core answers neither shape.
  `TestPackageRegistryCorrelationsReadiness/db_unready` pins the 500
  as the premise. It then proves the gate answers the local 503 on
  every spelling and selector form, with no library contact. Mutating
  the leaf to `needsDB=false` fails that test.
- Parity (`api/package_registry_correlations_parity_test.go`, with
  the scripted world in
  `api/package_registry_correlations_world_test.go`). Each leg runs
  the library over the same scripted world: the correlation facts,
  the Content catalog, the graph `(:Repository)` nodes, and the
  collector probe. The ON lane is compared to the direct mount, and
  the flag-OFF forward to a core origin running that library is
  compared to ON, with per-leg core-origin counting. The corpus
  covers every selector form: `package_id` alone; canonical
  `repository:` and `repo-` ids; a catalog name, path, and padded
  name; a graph-only name; `package_id` with `repository_id`;
  `relationship_kind`; the `after_correlation_id` keyset with
  `next_cursor` and the last page; truncation, including a window
  holding a fact the typed decode drops (`truncated` and the cursor
  come from the raw fetch); max limit 200; both Accepts; the
  trailing-slash twin; and the v1 alias. It also covers the 400s
  (missing, zero, negative, over-max, and non-numeric `limit`; no or
  blank selector), the selector 404 (unknown repository; scope id
  with no graph match), and the selector 409s (catalog ambiguity and
  graph ambiguity). The empty page runs for each selector form over
  four collector worlds: configured, not configured, another kind
  only, and a failing probe. Store errors are covered too: the
  correlation read fails as a fixed 500; the catalog read fails as a
  fixed 500 only for a selector that reaches it, while `package_id`
  and canonical ids still answer 200; the graph selector read fails
  as a fixed 500; a graph deadline answers its 5xx verdict. No error
  case leaks backend text. `TestPackageRegistryCorrelationsSelectorLegs`
  pins which legs each selector form reaches, and the resolved id the
  correlation read receives.
- Deny, flag-OFF identity, zero-core, budget
  (`api/package_registry_correlations_zero_test.go`). Foreign and
  session callers relay to core explicitly. Junk and no credential
  take the standing 401 with no core contact. The library is never
  entered by those classes on any of the four spellings. Authorizer
  allow and deny observations and their dispatch outcomes are pinned.
  With the flag OFF, every spelling and selector form forwards
  exactly once, and the bytes come back untouched. `RouteClaim{shared-key}`
  for `Server.servePackageRegistryCorrelationsLocal` is asserted with
  `AssertNoCorePath`. The runtime proof keeps the core counter, the
  stub core, and the `http.DefaultTransport` tripwire at zero. It also
  shows the catalog, correlation, and probe reads hitting the local
  Postgres world, and the neo4j store span appearing only for the
  graph-fallback selector. Unready graph, unready pool, and an absent
  library each answer the not-configured 503 (`local_503`). Budget
  expiry answers the fixed 503 with `Retry-After: 1`
  (`local_retryable_503`).
- Telemetry: no new metric or span. The library span
  `query.package_registry_correlations` is observed on the ON leg.
  The dispatch outcome and the family authorizer observation ride
  `servePackageRegistryLocalAs`.
- Latency (`api/package_registry_correlations_bench_test.go`, 2000
  iterations x3, dest side only, fixed-body library against stub
  core): local cost about 7 times less than the relay on the
  development host (6.0-6.3 vs 44.3-45.1 us/op); the ordering is the
  claim, absolute figures are host-relative. See `docs/internal/w5-latency.md`.
  Absolute numbers depend on the deferred live proof.
- Read-only: the flipped path performs no writes.
- Rollback: unset the flag. No data migrates.
- Not closed here: the live least-privilege proof (a role holding
  only `Grants` serving this route against live Postgres and the
  graph) is listed in "Deferred live proof (all package-registry
  leaves)".

## Outcome (#250 dependency-chains)

#250 flips `GET /api/v0/package-registry/dependency-chains` behind
`ESHU_API_PACKAGE_REGISTRY_COMPUTE`: one `case` in
`packageRegistryWaveTerminal` (`api/package_registry_compute.go`),
with the leaf code in
`api/package_registry_compute_dependency_chains.go`
(`servePackageRegistryDependencyChainsRouted`,
`servePackageRegistryDependencyChainsLocal`). It is the seventh and
last flipped route, stacked on the #248 correlations leaf. The flip
set now holds all seven paths (#252, #253, #251, #254, #249, #248,
#250), so every `package_registry` wave row answers the shared-key
class locally behind the flag and none forwards for that class;
foreign and session credentials still relay.

- Store class: graph + PG + Content, `needsDB=true`. The pinned
  handler (`internal/query/package/registry/dependency_chains_handler.go`
  `listDependencyChains`, lines 48-146) answers the 400s first
  (`limit` at 60-63, missing `repository_id` at 64-68; `package_id`
  is not a selector here). The shared key resolves `AllScopes`
  (`querycontract/repository_authz_context.go:26-27`), so the
  empty-access branch (70-73) is never taken. The handler resolves the
  selector through `selector.ResolveForRequestWithAccess(h.Neo4j,
  h.Content, ...)` (74-85), the same call and the same Content and
  graph legs as #248. It then runs `ResolvePackageDependencyChains`
  (110, `dependency_chains.go:121-187`), which reads the correlation
  store twice through `listPackageRegistryCorrelationsQuery`
  (`correlations.go:214-246`): the consumption page anchored on the
  resolved repository with `relationship_kind = 'consumption'`, the
  `after_correlation_id` keyset, and limit+1 (`dependency_chains.go:136-143`);
  then, only when that page has rows, one batched read over the sorted
  distinct consumed package ids with `relationship_kind` in
  (`publication`, `ownership`) and limit 201 (`dependency_chains.go:199-215`).
- Readiness: none. Neither `dependency_chains_handler.go` nor
  `dependency_chains.go` references `CollectorReadiness`; the empty
  page (`dependency_chains.go:147-153`, and the access-empty page at
  `dependency_chains_handler.go:148-165`) carries no readiness block.
  `collector_instances` is never read on this route. The parity and
  runtime tests assert zero readiness probes on every row.
- Grants: no change. The two correlation reads run the same SQL as
  #248 (`fact_records` `fact_id`, `fact_kind`, `schema_version`,
  `payload`, `scope_id`, `generation_id`, `is_tombstone`;
  `ingestion_scopes` `scope_id`, `active_generation_id`;
  `scope_generations` `scope_id`, `generation_id`, `status`). The
  `package_ids` and `relationship_kinds` array filters (`$9`, `$10`)
  are JSONB path reads of `payload`. The selector catalog read is the
  #248 `ingestion_scopes` (`scope_id`, `scope_kind`, `payload`) read.
  Every column is already in `internal/packageregistryread.Grants`,
  and `dependency_chains.go` and `dependency_chains_handler.go` are
  already in the 32-file digest pin (the handler also in
  `legDispatchSources`), so the manifest and the pin are unchanged.
- Boot posture unchanged (`cmd/eshu-api`, `server.go`, and `boot.go`
  untouched).
- Why `needsDB=true`: a poolless library answers a canonical-id
  request with a 500, because its correlation store has no database.
  It also skips the catalog leg for a name selector, because its
  `Content` is nil. `TestPackageRegistryDependencyChainsReadiness/db_unready`
  pins the 500 as the premise, then proves the gate answers the local
  503 on every spelling and selector form with no library contact.
  Mutating the leaf to `needsDB=false` fails that test.
- Parity (`api/package_registry_dependency_chains_parity_test.go`,
  with the scripted world in
  `api/package_registry_dependency_chains_world_test.go`, which reuses
  the #248 catalog arm and graph fake). Each leg runs the library over
  the same world: the consumption and publisher facts, the Content
  catalog, and the graph `(:Repository)` nodes. The ON lane is
  compared to the direct mount, and the flag-OFF forward to a core
  origin running that library is compared to ON. The corpus covers a
  canonical `repository:` and a `repo-` id; a catalog name, path, and
  padded name; a graph-only name; the publisher self-reference and
  ambiguity; a publisher with no repository; the keyset cursor with
  `next_cursor`, a window the typed decode empties (`truncated` and
  the cursor come from the raw fetch), and the last page; max limit
  200; an ignored `package_id`; the publisher cap
  (`publishers_truncated` over 201 publication facts); both Accepts;
  the trailing-slash twin; and the v1 alias. It covers the 400s
  (missing, zero, negative, over-max, non-numeric `limit`; missing or
  blank `repository_id`; `package_id` alone), the selector 404s
  (unknown repository; scope id with no graph match), the selector
  409s (catalog and graph ambiguity), and the empty page per selector
  form. Store errors: the consumption read and the publisher read
  each fail as the fixed 500 `package dependency chain query failed`
  (an empty page never runs the publisher read and still answers
  200); the catalog read fails as the fixed selector 500 only for a
  selector that reaches it; the graph selector read fails as the
  fixed 500; a graph deadline answers its 5xx verdict. No error case
  leaks backend text. `TestPackageRegistryDependencyChainsSelectorLegs`
  pins which legs each selector form reaches and the exact arguments
  of both correlation reads.
- Deny, flag-OFF identity, zero-core, budget
  (`api/package_registry_dependency_chains_zero_test.go`): the same
  matrix as #248 on all four spellings. `RouteClaim{shared-key}` for
  `Server.servePackageRegistryDependencyChainsLocal` is asserted with
  `AssertNoCorePath`, and the runtime proof keeps the core counter,
  the stub core, and the `http.DefaultTransport` tripwire at zero
  while the catalog and correlation reads hit the local Postgres
  world and the neo4j store span appears only for the graph-fallback
  selector.
- Vehicle seam test: `TestPackageRegistryTerminalSeamKeepsRepositories`
  used `dependency-chains` as its still-forwarding row. No row of the
  family forwards once all seven leaves land, so it now asserts that
  `dependency-chains` answers the package-registry library while a
  repositories route answers the repositories library, with no core
  contact.
- Telemetry: no new metric or span. The library span
  `query.package_registry_dependency_chains` is observed on the ON
  leg. The dispatch outcome and the family authorizer observation
  ride `servePackageRegistryLocalAs`.
- Latency (`api/package_registry_dependency_chains_bench_test.go`,
  2000 iterations x3, dest side only, fixed-body library against stub
  core): local cost about 7 times less than the relay on the
  development host (6.2-6.4 vs 45.5-46.1 us/op); the ordering is the
  claim, absolute figures are host-relative. See `docs/internal/w5-latency.md`.
  Absolute numbers depend on the deferred live proof.
- Read-only: the flipped path performs no writes.
- Rollback: unset the flag. No data migrates.
- Not closed here: the live least-privilege proof (a role holding
  only `Grants` serving this route against live Postgres and the
  graph) is listed in "Deferred live proof (all package-registry
  leaves)".

## Amended at coreserve v0.9.22 (core #12729 vulnerability hints)

The v0.9.22 sync pins core 40e6120c, where the packages list attaches
registry vulnerability hints to every non-empty page.

- New Postgres read: `listPackageVulnerabilityHintsQuery` in
  `internal/query/package/registry/vulnerability_hints_store.go`. It
  runs once per non-empty page and never on an empty one. It reads
  `fact_records` (`fact_id`, `fact_kind`, `schema_version`, `payload`,
  `scope_id`, `generation_id`, `is_tombstone`), `ingestion_scopes`
  (`scope_id`, `active_generation_id`), and `scope_generations`
  (`scope_id`, `generation_id`, `status`).
- Grant delta: none. The correlation read already needs every one of
  those columns, so `Grants` is unchanged.
- Pins: the four new family files (`cursors.go`,
  `factschema_decode_package_vulnerability_hint.go`,
  `vulnerability_hints.go`, `vulnerability_hints_store.go`) join
  `grants_pin_test.go` (32 to 36 files). `vulnerability_hints.go` is a
  leg-dispatch source. `TestPinnedCensusCoversTheFamilyPackage` now
  fails when core adds a family file without a pin.
- Parity: the scripted Postgres world answers the hint read
  (`api/package_registry_pg_hints_test.go`).
  `TestPackageRegistryPackagesHintsPassThrough` proves seeded hints,
  the 50-hint cap, and the truncation flag reach the wire
  byte-identical to the direct library mount and the core forward.
  `TestPackageRegistryPackagesHintReadFailure` pins the fixed 500 with
  no backend text.
