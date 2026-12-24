# Secrets/IAM differential request set

Split from [secrets-iam-census.md](secrets-iam-census.md).

## Handler-valid differential request set

Run each against the ON lane, a standalone library mux, and the
OFF forward, with and without
`Accept: application/eshu.envelope+json`; bodies must be byte
equal. All paths start `/api/v0/secrets-iam/`.

Success:

- each list route with `?scope_id=S&limit=10`, and with
  `limit=1` and `limit=200`;
- every non-scope anchor: trust chains `chain_id`,
  `workload_object_id`, `service_account_join_key`,
  `iam_role_fingerprint`; observations `observation_id`; paths
  `path_id`, `chain_id`, `vault_mount_join_key`; gaps `gap_id`,
  `service_account_join_key`;
- every optional filter (`state`, `risk_type`, `severity`,
  `gap_type`) and every `after_*` cursor;
- `posture-summary?scope_id=S`.

Shaped rows: a scripted driver returning more than `limit` rows,
so `truncated` and `next_cursor` appear; summary buckets and graph
rows with non-zero counts; a malformed payload (decode failure).

Empty: zero rows. Lists answer `[]`. The summary answers `null`
for each empty bucket array, although the OpenAPI schema marks the
arrays required. This is upstream behavior; preserve the bytes.

400, no store call:

| Request | `detail` |
|---|---|
| list without `limit` | `limit is required` |
| `limit=0`, `201`, `x` | `limit must be between 1 and 200` |
| trust chains with no anchor | `scope_id, chain_id, workload_object_id, service_account_join_key, or iam_role_fingerprint is required` |
| observations with no anchor | `scope_id or observation_id is required` |
| access paths with no anchor | `scope_id, path_id, chain_id, or vault_mount_join_key is required` |
| gaps with no anchor | `scope_id, gap_id, or service_account_join_key is required` |
| summary without or blank `scope_id` | `scope_id is required` |

The limit check runs before the anchor check.

Scoped denial: in the library, an out-of-grant `scope_id`, and each
non-scope anchor without `scope_id`, answer 403
`scope is outside the scoped token grant`. Library-level rows for
it were never written: no eshu-api test produces that 403. Dest
never computes a 403 on these routes. Scoped callers relay to core:
`TestSecretsIAMParityRelayClasses` (`api/secretsiam_parity_test.go`)
compares the flag-on relay with the flag-off forward (status, headers,
body) for a scoped bearer and a browser session on two routes, and
`TestSecretsIAMFlagOnRelayPreservation`
(`api/secretsiam_zero_test.go`) pins that the flag-on gate relays
them on every flipped list route. For posture-summary the
counterparts are `TestSecretsIAMSummaryParityRelayClasses`
(`api/secretsiam_summary_parity_test.go`) and
`TestSecretsIAMSummaryFlagOnRelayPreservation`
(`api/secretsiam_summary_zero_test.go`).

Live differential over PostgreSQL: `TestFindingsReaderLive`
(`cmd/eshu-api/findings_reader_live_test.go`, CI job
`live-postgres`; differential helpers in
`cmd/eshu-api/secretsiam_reader_live_parity_test.go`) compares
status, body bytes, `Content-Type`, and `Retry-After` in both
`Accept` shapes between dest, reading as the least-privilege role,
and the pinned library mux as the fixture superuser. It covers 200
with shaped rows, 200 empty, 400, and 404. The 16 answers that are
404 (the slash and subtree spellings of the four list routes) are
routing misses, not denial rows. posture-summary's graph leg is
the same empty fake on both sides there, so only its PostgreSQL
statements are differenced.

Denial behavior is the dest gate's 401 plus that relay. Both are
proven in memory by the tests named above, not over PostgreSQL. The
401 is asserted by `TestSecretsIAMFlagOnRelayPreservation` for the
four list routes and by
`TestSecretsIAMSummaryFlagOnRelayPreservation` for posture-summary.
Dest never computes a 403 on these routes, and no eshu-api test
produces the library's 403.
