# W5 entity/impact/story/packet latency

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
(`api/impact_resource_bench_test.go`) pairs the would-be local
lane (library mux over the shared-pool QueryRunner shape, fast
fake sessions) against the relay through the production chain.
Dest-side cost only, 2000 iterations: relay ~260 us/op vs local
standalone ~167 us/op sequential; at concurrency 4, relay
~84 us/op vs local ~65 us/op. Those local numbers do not carry
a served-work claim under load: the fan-out probe
(`api/impact_resource_pool_test.go`, 10 ms fake sessions so
statements overlap) measured a lone request peaking at exactly
4 in-flight statements — the whole 4-slot shared semaphore —
and concurrent requests starved (0 of 4 in every run; 0 of 2 in
most runs, 1 of 2 when scheduling avoided overlap — the probe
uses no start barrier; whenever legs do overlap, each losing
request answers the retryable verdict). Verdict:
the shared pool cannot carry this route's 4-wide fan-out
alongside any other graph consumer, so #424 keeps forwarding
(census L4 outcome); the route reopens only with the
graph-pool split/sizing decision the arbiter deferred to this
evidence.
