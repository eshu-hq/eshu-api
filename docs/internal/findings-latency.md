# Findings lane latency (secrets/IAM, documentation)

> **Historical pre-P8 latency record:** Benchmark and test names recorded in
> this file are `(pre-P8 name)` snapshots from before `eshu-hq/eshu-api#829`
> and `eshu-hq/eshu-api#830`; historical keys and measurements below are
> preserved verbatim and not regenerated.

Findings drive (epic `eshu-hq/eshu-api#69`, issues #213–#218 and
#269–#273; censuses `docs/internal/decisions/documentation-census.md` and
`docs/internal/decisions/secrets-iam-census.md`). This records the dest-side
cost of the five flipped secrets/IAM GETs on the flag-ON local lane
against the flag-OFF forward they replace. "Method", "Measured", and
"Reading the numbers" cover the four PG-only list routes (PR1);
`posture-summary` and the six documentation GETs (`#213`-`#218`) have
their own sections.

## Method

- Metric boundary: one shared-key GET through the full production
  chain (`Server.Handler` → W8a wave gate → findings seam → terminal),
  measured as Go benchmark ns/op.
- Local leg (`BenchmarkSecretsIAMLocalRead`, `api/secretsiam_bench_test.go`):
  flag ON, the real pinned coreserve library mux (v0.8.0) over the
  in-process scripted database (`secretsIAMSeed`, three rows per fact
  kind) behind the production span connector. It runs the handler, the
  store, payload decode, and response encode. No PostgreSQL and no
  network.
- Relay leg (`BenchmarkSecretsIAMRelayRead`): flag OFF, the W8a forward
  to an in-process stub core over loopback HTTP, which answers a fixed
  body.
- Target `?scope_id=S&limit=10` per route, `-benchtime=2000x -count=5`,
  median of five runs.
- Budget: the sibling 1.50 local/relay ratio bound.

## Measured (2026-12-04, shared host, load avg ~1.8–2.9)

Source: the lane and bench code of the change that added this record
(no production code changed between the measurement and the merge).

Command:

```bash
go test ./api/ -run '^$' -bench 'BenchmarkSecretsIAM(Local|Relay)Read' -benchtime=2000x -count=5
```

| Route | Local median | Relay median | Ratio |
|---|---|---|---|
| `identity-trust-chains` | 19.5 µs | 44.4 µs | 0.44 |
| `posture-gaps` | 17.3 µs | 43.3 µs | 0.40 |
| `privilege-posture-observations` | 18.6 µs | 43.8 µs | 0.42 |
| `secret-access-paths` | 17.8 µs | 43.8 µs | 0.41 |

Allocations: local 184–203 allocs/op (~20–23 KB), relay 128 allocs/op
(~49 KB). Run-to-run spread was under 4% on every leg.

## Reading the numbers

The local leg is cheaper because it makes no HTTP round trip, while the
relay leg pays one loopback request to the stub core. The local leg
also does the library's real work (decode three payloads, encode the
page), which the stub core skips. So the ratio shows that the seam
adds no pathology (no double serve, no retry, no extra fetch). It is
not a production speed-up claim: production local time adds one
PostgreSQL statement on the findings pool, and production relay time
adds core's own handler plus the same statement. No production
wall-time number rides these results.

## posture-summary (`#271`)

Same metric boundary and relay leg. The local leg
(`BenchmarkSecretsIAMSummaryLocalRead`) runs the real library over
the scripted database (`secretsIAMSummarySeed`: five GROUP BY answers)
and the real `graphread.QueryRunner` on fake sessions (five grant
statements: scanner, slot, read context, span), derived with the
findings span name as the boot derives it. The relay leg
(`BenchmarkSecretsIAMSummaryRelayRead`) is the flag-OFF forward to the
stub core. Target `?scope_id=S`.

### Measured (2026-12-04, shared host, load avg ~18.6–19.8)

Source: 1accd74 plus the bench in the commit that adds this section
(no production code changed between them). The host was heavily
loaded by other runs, so spread is wide; three alternating
local/relay rounds of `-benchtime=2000x -count=3` from one compiled
test binary:

```bash
go test -c -o api.test ./api/
./api.test -test.run '^$' -test.bench 'BenchmarkSecretsIAMSummaryLocalRead$' -test.benchtime=2000x -test.count=3
./api.test -test.run '^$' -test.bench 'BenchmarkSecretsIAMSummaryRelayRead$' -test.benchtime=2000x -test.count=3
```

| Round | Local median | Relay median | Ratio |
|---|---|---|---|
| 1 | 90.6 µs | 63.5 µs | 1.43 |
| 2 | 105.3 µs | 75.3 µs | 1.40 |
| 3 | 96.1 µs | 101.9 µs | 0.94 |

Allocations: local 621–622 allocs/op (~55 KB), relay 128–129 allocs/op
(~49 KB). Every round stays under the sibling 1.50 bound, but the
margin is thin and the loaded host makes the upper rounds the ones to
trust. Re-measure on a quiet host before any flag-ON decision.

The local leg costs more than the list routes (about 18 µs) because it
runs ten store calls, not one: five summary statements and five graph
statements, each graph statement with its own scanner pass, read
context, and slot acquisition. Relay time here excludes core's own
handler, which runs the same ten statements, so the ratio again shows
only that the seam adds no pathology. Production local time adds five
PostgreSQL round trips on the findings pool and five Neo4j round trips
on the shared graph slots.

## Not measured

- PostgreSQL time for the four statements on populated data (census
  "Query plan risk", UNVERIFIED; a plan check is a live-enablement
  blocker).
- Pool wait under contention on the shared findings pool (default 2).
- Cold-client latency.
- posture-summary graph time on real `GRANTS_ACCESS_TO` data. The
  dual-store live proof (`TestSecretsIAMSummaryCombinedLive`) proves the
  five statements and their value types on a real Neo4j over a
  four-edge seed, not their latency; the edge count in a real deployment
  is UNVERIFIED (census "Graph leg"). Graph slot wait when the impact,
  repositories, or delta-union lanes (the delta-union runner and the
  status runner derived from it) hold the shared cap is not measured
  either.

## Documentation (eshu-hq/eshu-api#213–#218)

Census `docs/internal/decisions/documentation-census.md`. Same method as the
secrets/IAM list routes under [Method](#method), with these
differences:

- Chain: `Server.Handler` → D4 wave gate → the flag switch
  `d4FamilyTerminal` picked at registration → findings seam →
  terminal.
- Local leg (`BenchmarkDocumentationLocalRead`,
  `api/documentation_bench_test.go`): flag ON, the pinned library mux
  over the in-process zero-row database (`documentationFakeDB`; the
  count total answers one zero) behind the production span connector.
  Answers are the empty 200s and the 404 packets, so this leg measures
  the seam and the handler plus encode, not row decode.
- Relay leg (`BenchmarkDocumentationRelayRead`): flag OFF, the D4
  forward to an in-process stub core.
- One handler-valid target per route (`documentationRouteTargets`).

Measured 2026-12-04 at commit 591d160 (the lane rebased onto the
posture-summary change, routed through `d4FamilyTerminal`), shared host,
load average 21–23:

```bash
go test ./api/ -run '^$' -bench 'BenchmarkDocumentation(Local|Relay)Read' -benchtime=2000x -count=5 -benchmem
```

| Route | Local median | Relay median | Ratio |
|---|---|---|---|
| `evidence-packets/{packet_id}/freshness` | 16.4 µs | 68.8 µs | 0.24 |
| `facts` | 27.6 µs | 60.2 µs | 0.46 |
| `findings` | 27.6 µs | 70.2 µs | 0.39 |
| `findings/count` | 25.8 µs | 68.4 µs | 0.38 |
| `findings/inventory` | 19.7 µs | 66.7 µs | 0.30 |
| `findings/{finding_id}/evidence-packet` | 16.7 µs | 70.2 µs | 0.24 |

Allocations: local 88–173 allocs/op (~12–22 KB), relay 126–129
allocs/op (~49 KB). Run-to-run spread on the local leg was 20–47% (the
host was heavily loaded, so absolute times are higher than the earlier
pre-rebase run at load 7–9 and are not comparable to it); every ratio
stays under the 1.50 bound by a wide margin even at the slowest local
run (worst 0.57).

The same reading applies: the ratio shows the seam adds no pathology,
not a production speed-up. Not measured: PostgreSQL time on populated
data (up to four statements per request; census "Not verified"),
including how `findings/count` and `findings/inventory` grow with
retained generations, and pool wait on the shared findings pool.

## IaC (`ESHU_API_IAC_COMPUTE`)

Issues #230, #411–#414; census `docs/internal/decisions/iac-census.md`. Same
method as the secrets/IAM list routes under [Method](#method), with
these differences:

- Chain: `Server.Handler` → `RequireAuth` → IaC route terminal →
  findings seam → library (no wave gate on these routes).
- Local leg (`BenchmarkIaCFindingsLocalRead`,
  `api/iac_compute_bench_test.go`): the library over the scripted
  database (`iacSeed`: three candidates, ready read model, three drift
  findings) and the production `QueryRunner` over an in-process
  session double that hydrates the candidate page. Resources runs two
  SQL statements and one graph statement; each POST runs two SQL
  statements. No PostgreSQL, no Neo4j, no network.
- Relay leg (`BenchmarkIaCFindingsRelayRead`): flag OFF, the IaC
  write-through forward to the in-process stub core.
- Requests: `iacValidRequests` (resources `?limit=10`; each POST with an
  account and ARN body).

### Measured (2026-12-04, shared 16-core host, load avg 3.0–3.7)

Source: the lane as dispatched from `iacWriteThrough` on `r.Pattern`,
with the findings runner derived by
`graphread.QueryRunner.ForFindingsLane`, on the `main` that includes the
documentation lane and the package-registry versions route. One-minute
load was 3.7 at the start, 3.6 between the runs and 3.0 at the end.

Run A, five runs per leg, median:

```bash
go test ./api/ -run '^$' -bench 'BenchmarkIaCFindings(Local|Relay)Read' -benchtime=2000x -count=5 -benchmem
```

Run B, three alternating relay-then-local passes (`-count=1` each),
median.

| Route | Local A | Relay A | Ratio A | Local B | Relay B | Ratio B |
|---|---|---|---|---|---|---|
| `resources` | 41.5 µs | 42.2 µs | 0.99 | 41.9 µs | 42.3 µs | 0.99 |
| `unmanaged-resources` | 38.4 µs | 44.5 µs | 0.86 | 38.6 µs | 44.7 µs | 0.86 |
| `management-status` | 32.6 µs | 44.4 µs | 0.73 | 32.7 µs | 44.0 µs | 0.74 |
| `management-status/explain` | 32.4 µs | 44.6 µs | 0.73 | 32.1 µs | 44.3 µs | 0.72 |
| `terraform-import-plan/candidates` | 42.5 µs | 44.7 µs | 0.95 | 42.5 µs | 44.4 µs | 0.96 |

Allocations (run A): local 300–371 allocs/op (~33–43 KB), relay 126–140
allocs/op (~49–50 KB).

Every ratio is under the 1.50 budget in both runs. Run-to-run spread
was at most 3% on the local leg and 4% on the relay leg. Resources sits
at about 1.0: the local leg does the most work there (two SQL statements
plus the graph hydration through the runner and the session double)
while the stub core does none, so local and relay cost the same
in-process. The import plan is next closest (HCL rendering). The other
three routes run below 1.0. The claim is that the seam adds no pathology, not that the
local leg is faster on every route. As above, no production wall-time
claim rides these numbers.

### Not measured

- PostgreSQL time on populated data: the not-ready inventory CTE and
  the drift count are the census's named plan risks (UNVERIFIED).
- Neo4j hydration time on a production-size graph.
- Pool wait on the shared findings pool (default 2) under mixed
  secrets/IAM and IaC load, and graph slot wait shared with the impact,
  repositories, delta-union, and posture-summary legs.

## AWS runtime drift (`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`)

Issue `eshu-hq/eshu-api#369` (`POST /api/v0/aws/runtime-drift/findings`).
Same method as the secrets/IAM list routes under [Method](#method), with
these differences:

- Chain: `Server.Handler` → W8a wave gate (`w8aReadGate`) →
  `w8aWaveTerminal` → `findingsTerminal` → `awsRuntimeDriftTerminal` →
  `serveAWSRuntimeDriftFindingsRouted` → findings seam → library.
- Local leg (`BenchmarkAWSRuntimeDriftLocalRead`,
  `api/aws_runtime_drift_bench_test.go`): flag ON, the pinned library
  mux (Graph `nil`) over the in-process scripted database
  (`awsRuntimeDriftSeed`, four drift findings spanning distinct
  management statuses and finding kinds, two SQL statements: count and
  ordered list, JSON decode/encode, safety-gate normalization, and
  outcome grouping; no PostgreSQL, no Neo4j, no network).
- Relay leg (`BenchmarkAWSRuntimeDriftRelayRead`): flag OFF, the W8a
  forward to the in-process stub core over loopback HTTP.
- Body: `{"account_id":"123456789012","limit":10}`.

### Measured (2026-12-05, shared 16-core arm64 host, load avg 8.3–9.2)

Source: the lane and bench code of the change that added this section.

Run A, five runs per leg, median:

```bash
go test ./api/ -run '^$' -bench 'BenchmarkAWSRuntimeDrift(Local|Relay)Read' -benchtime=2000x -count=5 -benchmem
```

Run B, three alternating relay-then-local passes (`-count=1` each),
median.

| Route | Local A | Relay A | Ratio A | Local B | Relay B | Ratio B |
|---|---|---|---|---|---|---|
| `aws/runtime-drift/findings` | 46.2 µs | 45.9 µs | 1.01 | 47.8 µs | 72.4 µs | 0.66 |

Allocations (Run A): local 374 allocs/op (~47.1 KB), relay 137 allocs/op
(~49.8 KB). Run-to-run spread in Run A was 1.4% on the local leg and
3.3% on the relay leg; Run B showed higher variance on the loaded host
(round 1 local 94.0 µs vs rounds 2–3 47.6–47.8 µs). Both medians stay
well under the sibling 1.50 bound. The local leg runs the library's real
work (two SQL statements, JSON decode/encode of four findings, safety
gates, and outcome grouping) while the stub core skips all of it, so the
ratio shows only that the seam adds no pathology — no production
wall-time claim rides these numbers.

### Not measured

- PostgreSQL time on populated `fact_records` / `ingestion_scopes` rows
  (account-only `LIKE 'aws:<account>:%'` prefix scan and `COUNT(*)`).
- Pool wait on the shared findings pool (default 2) under concurrent
  documentation, secrets/IAM, IaC, Terraform config-vs-state drift, and
  AWS runtime-drift load.
