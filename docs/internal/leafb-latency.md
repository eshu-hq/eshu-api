# Leaf B read-latency evidence

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

D2 latency record for the Native-now termination lane (Refs
`eshu-hq/eshu#9669`, part of `eshu-hq/eshu#6707`). The census assigns
the satellite this gate: core keeps the contract-registry and
static-contract gates; this repo proves the terminated wave is not
slower than the relay it replaces.

## Method

Hermetic stub-core comparison, same binary, same caller shape:

- Before leg: the generic byte-relay (`BenchmarkLeafBRelayRead`),
  shared-key GET (`/api/v0/repositories`) + POST
  (`/api/v0/repositories/search`) through the full production chain.
  Note the legs compare different routes by design (relay covers
  not-yet-terminated families); both do exactly one server-side fetch,
  so the 1.50 bound stays a real pathology check, not route-cost
  noise.
- After leg: the terminated wave (`BenchmarkLeafBTerminatedRead`),
  shared-key GET (`/api/v0/capabilities`) + POST (`/api/v0/ask`)
  through the full production chain with the wave gate and family
  authorizer.
- Both legs hit the same in-process stub core, so the numbers isolate
  dest-side cost, not core or network time.
- `bash scripts/measure-leafb-latency.sh` runs each leg `-count=5`,
  takes the median ns/op, and fails when terminated exceeds relay by
  more than 50% on any leg. The threshold is generous on purpose: both
  legs do exactly one server-side fetch, so any real pathology (a
  double fetch, a retry, a body re-read) exceeds it loudly while
  scheduling noise does not.

## Numbers (local, 2026-11-06 re-run)

Shared host, in-process stub core.
Re-run on 2026-11-06 via `bash scripts/measure-leafb-latency.sh`
(eshu-api#51 evidence-overclaim follow-up: the PR description had
quoted POST 0.98 while this doc committed 1.03 from the earlier run —
both under budget, but the figures disagreed). A second fresh run at
the review-fix HEAD supersedes the 1.05/0.92 figures below; future
quotes must cite the latest committed run.

| Leg | Terminated (median ns/op) | Relay (median ns/op) | Ratio | Budget |
| --- | --- | --- | --- | --- |
| GET | 91559 | 85801 | 1.07 | ≤ 1.50 |
| POST | 92500 | 94123 | 0.98 | ≤ 1.50 |

No measurable overhead: the lane adds the gate branch and one
authorizer call around the same single fetch. Absolute deployment
numbers against a pinned core image ride flip prep (D11); this gate
runs hermetically on every PR and in CI
(`.github/workflows/read-latency.yml`).

## Capabilities local compute vs relay (`#197`, 2026-12-05)

Paired benchmark for `GET /api/v0/capabilities`
(`api/capabilities_bench_test.go`): both legs execute the identical
pinned `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`,
`Getenv: nil`, `Profile: production`) through the full production
`Server.Handler` stack (`deprecation -> v1 rewrite -> telemetry ->
authG6Seam -> leafbWaveGate -> terminal`). The local leg serves
in-process (`ESHU_API_CAPABILITIES_COMPUTE=1`, zero HTTP hops); the
relay leg forwards over loopback to the same library mux (flag OFF,
one HTTP hop).

Command:

```bash
go test -run '^$' -bench 'BenchmarkCapabilities(Local|Relay)Read' -benchmem -benchtime=200ms -count=3 ./api/...
```

Measured on `linux/arm64` (16 cores, 3 runs, median reported):

| Leg | Median ns/op | B/op | allocs/op | Ratio vs Relay |
| --- | --- | --- | --- | --- |
| `BenchmarkCapabilitiesLocalRead` (flag ON, in-process) | 18488 | 16057 | 69 | 0.28 |
| `BenchmarkCapabilitiesRelayRead` (flag OFF, loopback relay) | 64940 | 58243 | 165 | 1.00 |

Default-OFF `BenchmarkLeafBTerminatedRead/get` remains untouched
(`45151 ns/op`, `44033 B/op`, `123 allocs/op` on the same host).
