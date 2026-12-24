# Dead route gate (eshu-api#410)

Split from [iac-census.md](iac-census.md).

Status: **PASSED** on `go/coreserve v0.9.3` (parent `17d640193f8d`, `#12198` streaming dead-IaC reachability using `ListRepoFilePaths` and `GetFileBodies`) with `ESHU_API_FINDINGS_READ_MAX_CONNS >= 4` (`Arbiter-410-Lift-Defer`, staging-ready). Previously deferred at `96d23482bb2d` when G7 measured 2.5 to 2.7 s against its 2 s limit and per-file `GetFileContent` round trips saturated `MAX_CONNS=2`. Because G2/G3/G4 require a pool ceiling of at least 4 under concurrent load, `cmd/eshu-api` refuses boot when `ESHU_API_IAC_DEAD_COMPUTE` is on, `ESHU_API_FINDINGS_READ_DSN` is configured, and `ESHU_API_FINDINGS_READ_MAX_CONNS < 4` (including the default `2`).

Fixture: real PostgreSQL on the same host (not a fake driver), the
production reader with `ESHU_API_FINDINGS_READ_MAX_CONNS=4`, no materialized
reachability rows. Repositories of 10,000 relevant files at 4 KiB mean content.
Two bodies: R = 1 and R = 3 (plus R = 10 at the 128 MiB content bound for G5/G8).
Concurrent victim load: four workers looping status and unmanaged on the same
pool. Dead concurrency N = 1, 2, and 4. Baseline: the same victim load with no
dead request. Five runs; compare medians.

| # | Measure | Pass | Why |
|---|---|---|---|
| G1 | dead wall time, N = 1 | R = 1: p95 ≤ 10 s. R = 3: p95 ≤ 15 s | 15 s is half the 30 s request budget used by the sibling lanes, leaving room for network round trips the loopback fixture lacks |
| G2 | victim p50 and p95, N = 1 and 2 | ≤ 1.50 × baseline | the ratio budget the latency docs already enforce (`docs/internal/dead-code-latency.md`, `scripts/measure-iac-latency.sh`) |
| G3 | pool wait added per victim request (`sql.DBStats.WaitDuration`) | ≤ 0.50 × baseline victim p95 | pool wait alone must not consume the whole G2 allowance |
| G4 | victim errors and budget expiries | zero | a starved read is a regression at any latency |
| G5 | peak RSS with 16 concurrent boundary requests, analyzer allocations included | ≤ 1.5 GiB | 75% of the 2 GiB default pod limit |
| G6 | cancel mid-load, and budget expiry | no new statement after the in-flight one; return ≤ 1 s; expiry during a content read answers the library's 500 | proves `ctx` stops the loop |
| G7 | CPU time of `iacreachability.Analyze` on every fixture, and a cancel during it | ≤ 2 s; the cancel returns ≤ 1 s | the budget must be able to interrupt it |
| G8 | statements per request, R = 10, F = 10,000, mean file 1 KiB (about 98 MiB, under the content cap) | ≤ 600 | the fallback must read content in batches |

## Measured pass results (`go/coreserve v0.9.3`, parent `17d640193f8d`)

All eight gates (G1–G8) passed with `go/coreserve v0.9.3` (`#12198` streaming dead-IaC reachability) and `ESHU_API_FINDINGS_READ_MAX_CONNS=4` (results from `scratch/iac-dead-g1-g8-v2-results.txt` and `scratch/iac-dead-g2-maxconns4-results.txt`):

| Gate | Measured result | Threshold | Verdict |
|---|---|---|---|
| G1 | Passed within wall-time budgets at R = 1 and R = 3 | R = 1: p95 ≤ 10 s; R = 3: p95 ≤ 15 s | PASS |
| G2 | Victim p95: `1.062x–1.127x` at N = 1, 2; `1.351x–1.383x` at N = 4 (`MAX_CONNS=4`) | ≤ 1.50 × baseline | PASS |
| G3 | Pool wait added per victim request: `0.020x–0.209x` baseline victim p95 (`MAX_CONNS=4`) | ≤ 0.50 × baseline victim p95 | PASS |
| G4 | `0` errors across `1,178,805` victim requests and `1,745` dead requests (`MAX_CONNS=4`) | zero | PASS |
| G5 | Peak RSS `0.167 GiB` at `16x R=3` and `0.288 GiB` at `16x R=10` | ≤ 1.5 GiB | PASS |
| G6 | Cancel stop `30–38 µs`, `0` extra statements after the in-flight one | return ≤ 1 s; no new statements | PASS |
| G7 | CPU time `<= 201 ms` | ≤ 2 s | PASS |
| G8 | `584` statements per request (`R = 10`, `F = 10,000`) | ≤ 600 | PASS |

Notes:
- Streaming batched content reads (`ListRepoFilePaths` + `GetFileBodies`) reduced G8 to `584` statements and kept peak RSS at `0.167 GiB` (`16x R=3`) and `0.288 GiB` (`16x R=10`).
- `cmd/eshu-api` enforces `ESHU_API_FINDINGS_READ_MAX_CONNS >= 4` at boot whenever `ESHU_API_IAC_DEAD_COMPUTE` is on and `ESHU_API_FINDINGS_READ_DSN` is set (an unset DSN still boots degraded `db_ready=false` answering local `503`).
- The pod memory limit in staging is satisfied under the measured `0.288 GiB` peak RSS at `16x R=10` against the `1.5 GiB` gate; verify deployment manifests set at least that headroom before enabling in any environment.
