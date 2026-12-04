# Findings lane latency (secrets/IAM, PR1)

Findings drive PR1 (epic `eshu-hq/eshu-api#69`, issues #269, #270,
#272, #273; census `docs/decisions/secrets-iam-census.md`). This
records the dest-side cost of the four flipped secrets/IAM GETs on the
flag-ON local lane against the flag-OFF forward they replace.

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

## Not measured

- PostgreSQL time for the four statements on populated data (census
  "Query plan risk", UNVERIFIED; a plan check is a live-enablement
  blocker).
- Pool wait under contention on the shared findings pool (default 2).
- Cold-client latency.
