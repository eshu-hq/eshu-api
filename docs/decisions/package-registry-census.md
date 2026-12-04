# Package registry read census (epic #69, vehicle and L0)

L0 record for the seven `GET /api/v0/package-registry/*` operations
in the `package_registry` section of eshu-hq/eshu-api#69
(#248-#254), taken against the pins
`github.com/eshu-hq/eshu/go/coreserve` v0.8.0 and
`github.com/eshu-hq/eshu/go`
v0.0.0-20261202222436-ee2db95fe2ec. At this pin all seven rows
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
  handed to the library. No route is flipped in this vehicle, so
  nothing answers that 503 yet.
- `internal/packageregistryread`: lazily connecting primary-pinned
  pool (`ESHU_API_PACKAGE_REGISTRY_READ_DSN`,
  `ESHU_API_PACKAGE_REGISTRY_READ_MAX_CONNS`, default 2), grant
  census in coreserve's `AdminMutationGrant` vocabulary for
  `fact_records` (`fact_id`, `fact_kind`, `schema_version`,
  `payload`, `scope_id`, `generation_id`, `is_tombstone`),
  `ingestion_scopes` (`scope_id`, `active_generation_id`),
  `scope_generations` (`scope_id`, `generation_id`, `status`) and
  `collector_instances` (`collector_kind`, `enabled`,
  `deactivated_at`) taken from `correlations.go:214-246` and
  `collector_list_readiness_postgres.go:28-34`, a dest-owned
  presence/privilege/shape probe, and a digest pin over the 27
  censused core files.
- The thirteenth term of the primary-line joint check
  (`cmd/eshu-api/package_registry_reader_boot.go`): it opens after
  the findings reader (the twelfth term) and validates the final full
  sum. Share stays 33 per replica; the thirteen consumers at defaults
  demand 53 (`internal/poolbudget`), twenty over, so the full set
  needs sibling pools reduced by at least 20 first, and only
  configured pools count.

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

## Deferred to the #248 census

Whether `ResolveExactForAccess` reaches a Content read for a
`repository_id` selector under the shared key, and the Content
grant columns that read would need. The vehicle grants name none:
the probe is at-least and additive, so the #248 leaf adds those
columns to `internal/packageregistryread.Grants` and re-pins if its
census finds a Content read. Until then `correlations` and
`dependency-chains` must not flip.
