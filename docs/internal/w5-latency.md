# W5 entity/impact/story/packet latency

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

Refs `eshu-hq/eshu#9669`, satellite `eshu-hq/eshu-api#97`, W5
entity/impact/story/packet. The terminated reader does the same single
server-side fetch as the generic relay plus the wave gate and the
family authorizer. The stub core answers from memory — the numbers
isolate dest-side cost, not core or network time.

## Measured (2026-11-16, `bash scripts/measure-w5-latency.sh`, Wave-3)

- `BenchmarkEntityTerminatedRead/entities-resolve`: ~94 us/op vs
  `BenchmarkImpactRelayRead/hold-change-surface`: ~92 us/op — ratio 1.02.
- `BenchmarkEntityTerminatedRead/workloads-wl_1-story`: ~88 us/op vs
  `BenchmarkImpactRelayRead/hold-change-surface-investigate`: ~93 us/op — ratio 0.95.
- `BenchmarkImpactTerminatedRead/trace-deployment-chain`: ~94 us/op
  vs `post-relay`: ~92 us/op — ratio 1.02.
- `BenchmarkStoryTerminatedRead/story-get`: ~88 us/op vs
  `hold-change-surface-investigate`: ~94 us/op — ratio 0.93.
- `BenchmarkPacketTerminatedRead/packet-get`: ~90 us/op vs `hold-change-surface-investigate`:
  ~94 us/op — ratio 0.96.
- `BenchmarkImpactRelayRead/hold-change-surface`: ~92 us/op vs
  `post-relay`: ~92 us/op — ratio 1.00.
- `BenchmarkImpactRelayRead/hold-change-surface-investigate`:
  ~93 us/op vs `post-relay`: ~92 us/op — ratio 1.01.

Wave-3 removed the last shared-key relay legs, so the comparators ride
the explicit relay lane via foreign-bearer callers (same single-fetch
shape): entity and story GETs compare against the change-surface
relay legs, terminated legs against post-relay. Ratios 0.93–1.02,
inside the 1.50 budget (`scripts/measure-w5-latency.sh`, wired into
`.github/workflows/read-latency.yml`).

The terminated legs ride at the relay cost on the same single-fetch
shape: no latency regression from the gate plus authorizer. Absolute
deployment numbers ride the pinned-core-image leg at flip prep.

## #415 local-compute pilot (paired bench, dest-side only)

`BenchmarkImpactBlastRadiusLocalRead` vs
`BenchmarkImpactBlastRadiusRelayRead` (`api/impact_blast_bench_test.go`)
pair the flag-ON local lane (fixed-body fake library) against the
flag-OFF forward (in-process stub core) through the same production
chain, so the numbers isolate the seam's dest-side cost — graph,
core, and network time are excluded and no production wall-time
claim rides them. Local ran below the relay bound at pilot time;
absolute numbers ride the escrowed live proof (census L8).

## #424 shared-pool re-census (paired bench + fan-out probe)

`BenchmarkImpactResourceInvestigation*`
(`api/impact_resource_bench_test.go`) pairs the local lane
(library mux over the shared-pool QueryRunner, fast fake
sessions) against the relay bound through the production
chain. History: under fail-fast admission the probe
(`api/impact_resource_pool_test.go`, 10 ms fake sessions)
measured a lone request peaking at exactly 4 in-flight
statements — the whole 4-slot semaphore — and concurrent
requests starved (0 of 4 in every run, 0 of 2 in most), so the
concurrency-4 local bench numbers were refusal cost, not
served work, and #424 kept forwarding (census L4 outcome).
The arbiter's bounded-wait ruling (c) flipped the route on
the same pool: the inverted probe now serves every request
at concurrency 2, 4, and 8 with peak ≤ 4 (peak recorded
across the 4-wide selector and the shaped 3-wide sections),
and every bench counts 200s on its warmup and measured path,
failing on any refusal. Re-run after the flip (dest-side
cost only, 2000 iterations, all served): relay ~274 us/op vs
local standalone ~171 us/op sequential (no concurrency-1
regression from the wait: the pre-flip sequential record was
~167 us/op); at concurrency 4, relay ~91 us/op vs local
~78 us/op — now served work under the fan-out, still below
the relay bound. Live latency of queued selector waves at
production statement latency stays L8 evidence.
## L5 change-surface quartet (paired bench, dest-side only)

`BenchmarkImpactQuartetLocalRead` vs
`BenchmarkImpactQuartetRelayRead`
(`api/impact_quartet_bench_test.go`) pairs the flag-ON local
lane (fixed-body fake library, graph- and db-ready) against
the flag-OFF forward (in-process stub core) per quartet route
through the same production chain, so the numbers isolate the
seam's dest-side cost — graph, Postgres, core, and network
time are excluded and no production wall-time claim rides
them. Dest-side cost only, 2000 iterations: local ~6.5-6.8
us/op per quartet route vs relay ~48-50 us/op — local ran
below the relay bound on every route; absolute numbers ride
the escrowed live proof (census L8).

## L6 trace-exposure-path (paired bench, dest-side only)

`BenchmarkImpactExposureLocalRead` vs
`BenchmarkImpactExposureRelayRead`
(`api/impact_exposure_bench_test.go`) pairs the flag-ON local
lane (fixed-body fake library, graph- and db-ready) against
the flag-OFF forward (in-process stub core) for both census
body forms of trace-exposure-path through the same production
chain, so the numbers isolate the seam's dest-side cost —
graph, Postgres, core, and network time are excluded and no
production wall-time claim rides them. Dest-side cost only,
2000 iterations: local ~6.3-6.6 us/op vs relay ~48-50 us/op
— local ran below the relay bound on both body forms;
absolute numbers ride the escrowed live proof (census L8).
## L7 dual-pin pair (paired bench + PG fan-out probe)

`BenchmarkImpactL7LocalRead` vs `BenchmarkImpactL7RelayRead`
(`api/impact_l7_bench_test.go`) pairs the flag-ON local lane
(fixed-body fake library, graph- and db-ready) against the
flag-OFF forward per dual-pin route through the same
production chain, same dest-side boundary as the quartet.
Dest-side cost only, 2000 iterations: local ~6.7-6.9 us/op
per route vs relay ~49 us/op — local ran below the relay
bound on both routes.

The consumer-search PG fan-out probe
(`api/impact_trace_pgfanout_test.go`) measures the
deployment-trace enrichment's 5-wide statement fan-out (one
service-name search plus at most four hostname searches, no
semaphore in the pin) against the impactread pool at its
default 2 connections, using a stub driver at 10 ms per
statement: a lone request peaks at exactly 2 in flight and
finishes in 3 waves (~30 ms); 2 and 4 concurrent requests
all serve with zero refusals. `database/sql` waits where
the #424 graph semaphore refused, so the fan-out costs a
bounded latency multiplier, not lost legs
(`BenchmarkImpactTraceConsumerSearchFanout`: ~3.7 ms/op at
pool 2 vs ~1.4 ms/op at pool 5 on 1 ms statements). Neither
route's flip is stopped by it (census L7 outcome).

## Repositories L1 PG pair (paired bench, dest-side only)

`BenchmarkRepositoriesL1LocalRead` vs
`BenchmarkRepositoriesL1RelayRead`
(`api/repositories_pg_bench_test.go`) pairs the flag-ON local
lane (fixed-body fake library, graph- and db-ready) against the
flag-OFF forward (in-process stub core) for the two flipped PG
routes (`GET /api/v0/repositories`, `GET
/api/v0/repositories/{repo_id}/freshness`) through the same
production chain, so the numbers isolate the seam's dest-side
cost — graph, Postgres, core, and network time are excluded and
no production wall-time claim rides them. Dest-side cost only,
2000 iterations: local ~6.2-6.3 us/op per route vs relay
~45.8-46.1 us/op — local ran below the relay bound on both
routes; absolute numbers ride the escrowed live proof (census
L1 outcome).

## Repositories L2 branches pair (paired bench, dest-side only)

`BenchmarkRepositoriesBranchesLocalRead` vs
`BenchmarkRepositoriesBranchesRelayRead`
(`api/repositories_branches_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped
branches route (`GET
/api/v0/repositories/{repo_id}/branches`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations: local ~6.6 us/op vs
relay ~45.9 us/op — local ran below the relay bound;
absolute numbers ride the escrowed live proof (census L2
outcome).

## Repositories L3 content-A trio (paired bench, dest-side only)

`BenchmarkRepositoriesL3LocalRead` vs
`BenchmarkRepositoriesL3RelayRead`
(`api/repositories_content_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the three flipped
content-A routes (`GET /api/v0/repositories/by-language`,
`GET /api/v0/repositories/language-inventory`, `GET
/api/v0/repositories/{repo_id}/tree`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations: local ~5.9-6.2 us/op
per route vs relay ~45.4-47.6 us/op — local ran below the
relay bound on all three routes; absolute numbers ride the
escrowed live proof (census L3 outcome).

## Repositories L4 content-B trio (paired bench, dest-side only)

`BenchmarkRepositoriesL4LocalRead` vs
`BenchmarkRepositoriesL4RelayRead`
(`api/repositories_content_b_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the three flipped
content-B routes (`GET
/api/v0/repositories/{repo_id}/content`, `GET
/api/v0/repositories/{repo_id}/coverage`, `GET
/api/v0/repositories/{repo_id}/stats`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations: local ~5.8-6.6 us/op
per route vs relay ~43.9-46.1 us/op — local ran below the
relay bound on all three routes; absolute numbers ride the
escrowed live proof (census L4 outcome).

## Repositories L5 mixed single (paired bench, dest-side only)

`BenchmarkRepositoriesL5LocalRead` vs
`BenchmarkRepositoriesL5RelayRead`
(`api/repositories_context_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped
mixed route (`GET
/api/v0/repositories/{repo_id}/context`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations: local ~6.6 us/op vs
relay ~45.6 us/op — local ran below the relay bound;
absolute numbers ride the escrowed live proof (census L5
outcome).

## Package registry #252 packages/count (paired bench, dest-side only)

`BenchmarkPackageRegistryCountLocalRead` vs
`BenchmarkPackageRegistryCountRelayRead`
(`api/package_registry_count_bench_test.go`) pairs the flag-ON local
lane against the flag-OFF forward for the flipped route (`GET
/api/v0/package-registry/packages/count`) through the same production
chain and the same fixed-body/stub-core isolation. Dest-side cost
only, 2000 iterations x3: local ~5.8-6.4 us/op vs relay ~44.4-45.5
us/op, so local ran below the relay bound; absolute numbers ride
the escrowed live proof (package-registry census, #252 outcome).

## Package registry #253 packages/inventory (paired bench, dest-side only)

`BenchmarkPackageRegistryInventoryLocalRead` vs
`BenchmarkPackageRegistryInventoryRelayRead`
(`api/package_registry_inventory_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped route (`GET
/api/v0/package-registry/packages/inventory`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations x3: local ~5.9-6.2 us/op vs
relay ~44.3-45.0 us/op, so local ran below the relay bound; absolute
numbers ride the escrowed live proof (package-registry census, #253
outcome). An earlier run under host load read 8.1-13.1 vs 76.5-85.2
us/op; the paired ratio held.

## Package registry #251 packages list (paired bench, dest-side only)

`BenchmarkPackageRegistryPackagesLocalRead` vs
`BenchmarkPackageRegistryPackagesRelayRead`
(`api/package_registry_packages_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped route (`GET
/api/v0/package-registry/packages`) through the same production
chain and the same fixed-body/stub-core isolation. Dest-side cost
only, 2000 iterations x3: local ~5.9-6.5 us/op vs relay ~44.6-45.6
us/op, so local ran below the relay bound; graph and Postgres time
are excluded and absolute numbers ride the escrowed live proof
(package-registry census, #251 outcome).

## Package registry #254 versions list (paired bench, dest-side only)

`BenchmarkPackageRegistryVersionsLocalRead` vs
`BenchmarkPackageRegistryVersionsRelayRead`
(`api/package_registry_versions_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped route (`GET
/api/v0/package-registry/versions`) through the same production
chain and the same fixed-body/stub-core isolation. Dest-side cost
only, 2000 iterations x3: local ~5.7-6.5 us/op vs relay ~44.3-45.4
us/op, so local ran below the relay bound; graph and Postgres time
are excluded and absolute numbers ride the escrowed live proof
(package-registry census, #254 outcome).

## Package registry #249 dependencies list (paired bench, dest-side only)

`BenchmarkPackageRegistryDependenciesLocalRead` vs
`BenchmarkPackageRegistryDependenciesRelayRead`
(`api/package_registry_dependencies_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped route (`GET
/api/v0/package-registry/dependencies`) through the same production
chain and the same fixed-body/stub-core isolation. Dest-side cost
only, 2000 iterations x3: local cost about 5 to 11 times less than
the relay, so local ran below the relay bound. The
ratio is the claim. Absolute figures are host-relative (a development
host measured local ~5.8-6.4 us/op vs relay ~45.2-46.4 us/op; a slower
review host measured ~22-38 vs ~211-249 and kept the same ordering).
Graph and Postgres time are excluded and absolute numbers ride the
deferred live proof (package-registry census, "Deferred live proof").

## Repositories L6 story single (paired bench, dest-side only)

`BenchmarkRepositoriesL6LocalRead` vs
`BenchmarkRepositoriesL6RelayRead`
(`api/repositories_story_bench_test.go`) pairs the flag-ON
local lane against the flag-OFF forward for the flipped
story route (`GET
/api/v0/repositories/{repo_id}/story`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations: local ~6.6 us/op vs
relay ~46.0 us/op — local ran below the relay bound;
absolute numbers ride the escrowed live proof (census L6
outcome).

## Package registry #248 correlations (paired bench, dest-side only)

`BenchmarkPackageRegistryCorrelationsLocalRead` vs
`BenchmarkPackageRegistryCorrelationsRelayRead`
(`api/package_registry_correlations_bench_test.go`) pairs the
flag-ON local lane against the flag-OFF forward for the flipped route
(`GET /api/v0/package-registry/correlations`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations x3: local cost about 7 times
less than the relay on the development host (~6.0-6.3 us/op vs
~44.3-45.1 us/op), so local ran below the relay bound. The ratio is
the claim; absolute figures are host-relative. Graph, Postgres, and
selector catalog time are excluded and absolute numbers ride the
deferred live proof (package-registry census, "Deferred live
proof").

## Package registry #250 dependency-chains (paired bench, dest-side only)

`BenchmarkPackageRegistryDependencyChainsLocalRead` vs
`BenchmarkPackageRegistryDependencyChainsRelayRead`
(`api/package_registry_dependency_chains_bench_test.go`) pairs the
flag-ON local lane against the flag-OFF forward for the flipped route
(`GET /api/v0/package-registry/dependency-chains`) through the same
production chain and the same fixed-body/stub-core isolation.
Dest-side cost only, 2000 iterations x3: local cost about 7 times
less than the relay on the development host (~6.2-6.4 us/op vs
~45.5-46.1 us/op), so local ran below the relay bound. The ratio is
the claim; absolute figures are host-relative. Graph, Postgres, and
selector catalog time are excluded and absolute numbers ride the
deferred live proof (package-registry census, "Deferred live
proof").
