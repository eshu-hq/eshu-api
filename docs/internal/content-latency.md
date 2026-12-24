# Wave-2 Content point-read latency evidence

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

Wave-2 Content point reads termination lane latency record (Refs
`eshu-hq/eshu#9669`, D13 tracker `eshu-hq/eshu#10491`, satellite
`eshu-hq/eshu-api#72`). The census assigns the satellite this gate:
core keeps the contract-registry and static-contract gates; this repo
proves the terminated reads are not slower than the relay they
replace.

## Method

Hermetic stub-core comparison, same binary, same caller shape:

- Before leg: the explicit relay (`BenchmarkContentRelayRead`),
  foreign-bearer POST (`/api/v0/impact/change-surface`) on its
  wave-mounted route through the full production chain. The legs
  compare different routes by necessity (the wave paths now
  terminate, and change-surface has since terminated natively in the
  impact lane's Wave-3, so the shared-key shape would run
  terminated-vs-terminated); every leg does exactly one
  server-side fetch, so the 1.50 bound stays a real pathology check.
- After legs: the terminated Wave-2 reads
  (`BenchmarkContentTerminatedRead`), shared-key POSTs
  (`/api/v0/content/files/read`,
  `/api/v0/content/files/lines`,
  `/api/v0/content/entities/read` with representative bodies,
  including a line-range slicing body) through the full production
  chain with the wave gate and family authorizer.
- Every leg hits the same in-process stub core, so the numbers isolate
  dest-side cost, not core or network time.
- `bash scripts/measure-content-latency.sh` runs each leg
  `-count=5`, takes the median ns/op, and fails when terminated
  exceeds relay by more than 50% on any leg. The threshold is generous
  on purpose: every leg does exactly one server-side fetch, so any
  real pathology (a double fetch, a retry, a body re-read) exceeds it
  loudly while scheduling noise does not.

## Relay-route disclosure

The Wave-2 lane terminates the point reads, and the W4 lane the
search legs, so the relay leg rides `POST
/api/v0/impact/change-surface` (Impact family) via foreign-bearer
explicit relay on its wave-mounted route — change-surface has since
terminated natively in the impact lane's Wave-3, so the shared-key
shape would run terminated-vs-terminated. Same-method legs, so every
lane gates terminated-vs-relay again instead of
terminated-vs-terminated.

## Numbers (local, 2026-11-12 W4 re-point; relay leg re-pointed 2026-11-15)

Shared host, in-process stub core (`go test` benchmarks, 2000x5).
Re-measured when the W4 lane re-pointed the relay leg from the
terminated file search POST to the code bundles POST (historical; the
W6 scan lane later re-pointed the relay leg to the impact
change-surface POST when it terminated the last code POST —
change-surface has since terminated natively in the impact lane's
Wave-3, and the leg now rides foreign-bearer explicit relay):

| Leg | Terminated (median ns/op) | Relay (median ns/op) | Ratio | Budget |
| --- | --- | --- | --- | --- |
| Files-read POST | 91875 | 92625 | 0.99 | ≤ 1.50 |
| Files-lines POST | 92760 | 92625 | 1.00 | ≤ 1.50 |
| Entities-read POST | 92158 | 92625 | 0.99 | ≤ 1.50 |

Re-measured 2026-11-15 after the W6 scan lane re-pointed the relay
leg from the terminated code bundles POST to the impact
change-surface POST (then the relay leg; change-surface has since
terminated natively in the impact lane's Wave-3, and the leg now
rides foreign-bearer explicit relay).

Within budget on all three legs: the lane adds the gate branch and one
authorizer call around the same single fetch. Absolute deployment
numbers against a pinned core image ride flip prep (D11); this gate
runs hermetically on every PR and in CI.
