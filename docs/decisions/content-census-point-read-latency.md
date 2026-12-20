# Content census — point-read latency results (PR-2: #404, #403, #401)

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

Moved verbatim from the "Point reads proof (PR-2: #404, #403, #401)" list in
[`content-census.md`](content-census.md), which keeps a pointer to this file.

- Latency and pool waits: `TestContentPointReadsLatencyTable` (manual, gated on
  `ESHU_CONTENT_LATENCY_PG_DSN`; no CI lane runs it). One 200 row per op. Each cell makes 50
  warm-up calls, then 512 timed calls, both sequential or both over 16 goroutines. The clock covers
  dest's in-process `ServeHTTP`, request log included. Local is the flag-on lane over the manifest
  role's reader pool. Relay is the flag-off forward over loopback HTTP to the counting reference
  listener (the reference library mux in core-api's chain over a superuser pool sized like
  core-api's: 30 open, 10 idle, core `go/internal/runtime/data_stores.go:22-23` at
  `go/coreserve/v0.8.0`). The relay never opens the reader pool. Reader columns are the reader
  pool's `sql.DBStats` deltas over the timed calls. `ref MaxIdleClosed` is the reference pool's
  delta over the timed calls. Every call answered 200 from the expected side. A separate
  `log_statement=all` run of the same harness code logged 13,488 content read statements (8,992 on
  `content_files`, 4,496 on `content_entities`) for 13,488 calls (12,288 timed plus 1,200
  warm-up), so every call reached PostgreSQL.

  Two runs at `1df0d86` (measured as `3e2cec2` before a rebase; same patch), an earlier commit of
  this branch, before later restacks; local lane first, then relay first
  (`ESHU_CONTENT_LATENCY_RELAY_FIRST=1`), on a quiet 16-vCPU Neoverse-V3 host (1-minute load
  average under 0.9), PostgreSQL `ghcr.io/eshu-hq/ci-postgres-alpine@sha256:0115267a…` in Docker
  on loopback. The command is in the test's doc comment. Each table cell is run 1 / run 2. Since
  then the request path these cells time (`api/content_local.go`, `api/content_terminate.go`,
  `internal/contentread` code) is unchanged; this leaf's boot code gained the query-profile refusal
  (`cmd/eshu-api/content_boot.go`), and the lower layer's boot code changed (the findings and
  package-registry readers now open before the content reader, whose joint check sums fourteen
  terms). Neither runs per request; the cells were not re-measured.

  | op | max conns | callers | local p50 ms | local p95 ms | relay p50 ms | relay p95 ms | reader WaitCount | reader WaitDuration | ref MaxIdleClosed |
  | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
  | files/read | 2 | 1 | 0.046 / 0.045 | 0.060 / 0.052 | 0.085 / 0.086 | 0.142 / 0.123 | 0 / 0 | 0s / 0s | 0 / 0 |
  | files/read | 2 | 16 | 0.301 / 0.287 | 1.271 / 1.158 | 0.264 / 0.289 | 1.428 / 2.120 | 505 / 501 | 193.512ms / 179.468ms | 13 / 14 |
  | files/read | 4 | 1 | 0.045 / 0.045 | 0.064 / 0.053 | 0.083 / 0.082 | 0.120 / 0.107 | 0 / 0 | 0s / 0s | 0 / 0 |
  | files/read | 4 | 16 | 0.183 / 0.191 | 0.614 / 0.557 | 0.259 / 0.227 | 1.220 / 1.045 | 496 / 499 | 91.285ms / 87.41ms | 10 / 11 |
  | files/lines | 2 | 1 | 0.046 / 0.046 | 0.054 / 0.055 | 0.084 / 0.084 | 0.113 / 0.108 | 0 / 0 | 0s / 0s | 0 / 0 |
  | files/lines | 2 | 16 | 0.294 / 0.270 | 1.142 / 0.963 | 0.259 / 0.230 | 0.812 / 1.948 | 509 / 505 | 197.33ms / 165.8ms | 10 / 12 |
  | files/lines | 4 | 1 | 0.046 / 0.045 | 0.057 / 0.055 | 0.084 / 0.083 | 0.105 / 0.104 | 0 / 0 | 0s / 0s | 0 / 0 |
  | files/lines | 4 | 16 | 0.169 / 0.207 | 0.517 / 0.652 | 0.248 / 0.219 | 0.867 / 0.871 | 498 / 497 | 81.486ms / 101.743ms | 11 / 9 |
  | entities/read | 2 | 1 | 0.046 / 0.046 | 0.067 / 0.052 | 0.086 / 0.086 | 0.111 / 0.116 | 0 / 0 | 0s / 0s | 0 / 0 |
  | entities/read | 2 | 16 | 0.265 / 0.297 | 1.092 / 1.255 | 0.259 / 0.262 | 2.050 / 1.137 | 508 / 509 | 168.985ms / 190.53ms | 11 / 9 |
  | entities/read | 4 | 1 | 0.047 / 0.047 | 0.055 / 0.066 | 0.086 / 0.085 | 0.108 / 0.115 | 0 / 0 | 0s / 0s | 0 / 0 |
  | entities/read | 4 | 16 | 0.205 / 0.166 | 0.639 / 0.538 | 0.258 / 0.249 | 0.916 / 1.047 | 491 / 498 | 94.383ms / 83.65ms | 10 / 10 |

  What this shows on this host:

  - Sequential: the local lane is about 0.04 ms faster at p50 (0.045-0.047 ms against
    0.082-0.086 ms), and its p95 is lower in all 12 comparisons.
  - 16 callers, 4 reader connections: local p50 and p95 are lower in all 6 comparisons (p95
    0.52-0.65 ms against 0.87-1.22 ms).
  - 16 callers, 2 reader connections (the default): the local lane is not consistently faster.
    Relay p50 is lower in 5 of 6 comparisons (relay 0.230-0.289 ms, local 0.265-0.301 ms). Local p95
    is 0.96-1.27 ms and relay p95 0.81-2.12 ms; the relay's is lower in 2 of 6.
  - Pool waits: each timed call acquires one reader connection (one statement, no selector lookup
    for these requests), so `WaitCount` is the number of calls that waited: 491-509 of 512 at 16
    callers, none sequentially. `WaitDuration`, summed over callers, is 166-197 ms at 2
    connections and 81-102 ms at 4. The local lane queues on 2 or 4 connections; the reference
    pool never waited (`WaitCount` 0 in every relay cell).
  - The reference pool still closed 9-14 idle connections per 512 calls at 16 callers (16 callers,
    10 idle), so the relay figures include that reconnect cost, as core-api's own defaults would
    under this load. With `database/sql`'s default pool (2 idle), which an earlier version of this
    harness used, a check run closed 92-108 per relay cell and relay p95 was 7.2-9.1 ms: that
    earlier tail was the harness, not the relay.

  Limits: two runs, loopback relay with no network, a small corpus (files under 1 KiB), no other
  load on the reference pool, and both sides on one PostgreSQL. It says nothing about production
  latency, large files, or a remote core-api.
