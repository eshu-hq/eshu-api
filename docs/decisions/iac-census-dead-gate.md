# Dead route gate (eshu-api#410)

Split from [iac-census.md](iac-census.md).

Status: amended by arbiter ruling (2026-12-05) and not run; the dead
leaf is deferred (eshu-api#410, eshu-hq/eshu#12145). At parent
`96d23482bb2d`, G7 measured 2.5 to 2.7 s against its 2 s limit. The
table below is the amended gate: G5 and G7 changed and G8 is new. Run
it also with 10 repositories at the 128 MiB content bound.

Fixture: real PostgreSQL on the same host (not a fake driver), the
production reader with `MAX_CONNS=2`, no materialized reachability
rows. Repositories of 10,000 relevant files at 4 KiB mean content.
Two bodies: R = 1 and R = 3. Concurrent victim load: four workers
looping status and unmanaged on the same pool. Dead concurrency N = 1
and N = 2 (the pool size). Baseline: the same victim load with no dead
request. Five runs; compare medians.

| # | Measure | Pass | Why |
|---|---|---|---|
| G1 | dead wall time, N = 1 | R = 1: p95 ≤ 10 s. R = 3: p95 ≤ 15 s | 15 s is half the 30 s request budget used by the sibling lanes, leaving room for network round trips the loopback fixture lacks |
| G2 | victim p50 and p95, N = 1 and 2 | ≤ 1.50 × baseline | the ratio budget the latency docs already enforce (`docs/dead-code-latency.md`, `scripts/measure-iac-latency.sh`) |
| G3 | pool wait added per victim request (`sql.DBStats.WaitDuration`) | ≤ 0.50 × baseline victim p95 | pool wait alone must not consume the whole G2 allowance |
| G4 | victim errors and budget expiries | zero | a starved read is a regression at any latency |
| G5 | peak RSS with 16 concurrent boundary requests, analyzer allocations included | ≤ 1.5 GiB | 75% of the 2 GiB default pod limit |
| G6 | cancel mid-load, and budget expiry | no new statement after the in-flight one; return ≤ 1 s; expiry during a content read answers the library's 500 | proves `ctx` stops the loop |
| G7 | CPU time of `iacreachability.Analyze` on every fixture, and a cancel during it | ≤ 2 s; the cancel returns ≤ 1 s | the budget must be able to interrupt it |
| G8 | statements per request, R = 10, F = 10,000, mean file 1 KiB (about 98 MiB, under the content cap) | ≤ 600 | the fallback must read content in batches |

- Any miss means DEFER of dead only. The five other routes proceed.
- The blocker is then an upstream bound in eshu-hq/eshu (batch content
  read, file or repository cap, `ctx` in the analyzer). The batch
  statement `GetFilesStatement` already exists upstream but this
  handler does not use it.
- Report statements per request. At 0.5 ms network round trip, 30,007
  statements add about 15 s; G1 on loopback does not prove a live
  deployment.
- The pod memory limit is UNVERIFIED (no manifest in this
  repository). Check G5 against it before enabling.
- G5 assumes the fixture's 4 KiB mean. Real file sizes are UNVERIFIED.
