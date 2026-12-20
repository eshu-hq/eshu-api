# W4 Content search latency evidence

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

W4 Content search termination lane latency record (Refs
`eshu-hq/eshu#9669`, satellite `eshu-hq/eshu-api#111`). The census assigns
the satellite this gate: core keeps the contract-registry and
static-contract gates; this repo proves the terminated search reads are
not slower than the relay they replace.

## Method

Hermetic stub-core comparison, same binary, same caller shape:

- Before leg: the explicit relay (`BenchmarkContentSearchRelayPOST`),
  foreign-bearer POST (`/api/v0/impact/change-surface`) on its
  wave-mounted route through the full production chain. The legs
  compare different routes by necessity (the 4 search paths now
  terminate, and change-surface has since terminated natively in the
  impact lane's Wave-3, so the shared-key shape would run
  terminated-vs-terminated); every leg does exactly one
  server-side fetch, so the 1.50 bound stays a real pathology check.
- After legs: the terminated W4 search reads
  (`BenchmarkContentSearchTerminatedPOST`), shared-key POSTs
  (`/api/v0/content/files/search`,
  `/api/v0/content/entities/search`,
  `/api/v0/content/dockerfile-installs/search`,
  `/api/v0/content/php-config/search` with representative scoped and
  unscoped bodies) through the full production chain with the wave gate
  and family authorizer.
- Every leg hits the same in-process stub core, so the numbers isolate
  dest-side cost, not core or network time.
- `bash scripts/measure-content-search-latency.sh` runs each leg
  `-count=5`, takes the median ns/op, and fails when terminated
  exceeds relay by more than 50% on any leg. The threshold is generous
  on purpose: every leg does exactly one server-side fetch, so any
  real pathology (a double fetch, a retry, a body re-read) exceeds it
  loudly while scheduling noise does not.

## Relay-route disclosure

The W4 lane terminates the search legs, so the relay leg rides
`POST /api/v0/impact/change-surface` (Impact family) via
foreign-bearer explicit relay on its wave-mounted route —
change-surface has since terminated natively in the impact lane's
Wave-3, so the shared-key shape would run
terminated-vs-terminated. Same-method legs, so every lane gates
terminated-vs-relay again instead of terminated-vs-terminated.

## Numbers (local, 2026-11-12 W4 lane; relay leg re-pointed 2026-11-15)

Shared host, in-process stub core (`go test` benchmarks, 2000x5):

| Leg | Terminated (median ns/op) | Relay (median ns/op) | Ratio | Budget |
| --- | --- | --- | --- | --- |
| Files-search POST | 90996 | 91572 | 0.99 | ≤ 1.50 |
| Entities-search POST | 91995 | 91572 | 1.00 | ≤ 1.50 |
| Dockerfile-search POST | 91726 | 91572 | 1.00 | ≤ 1.50 |
| PHP-config-search POST | 92210 | 91572 | 1.01 | ≤ 1.50 |

Re-measured 2026-11-15 after the W6 scan lane re-pointed the relay
leg from the terminated code bundles POST to the impact
change-surface POST (then the relay leg; change-surface has since
terminated natively in the impact lane's Wave-3, and the leg now
rides foreign-bearer explicit relay).

Within budget on all four legs: the lane adds the gate branch and one
authorizer call around the same single fetch. Absolute deployment
numbers against a pinned core image ride flip prep (D11); this gate
runs hermetically on every PR and in CI.
