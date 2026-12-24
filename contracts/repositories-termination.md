# Repositories termination (repositories satellite record)

Refs eshu-hq/eshu#9669, satellite eshu-hq/eshu-api#69
(repositories wave L0). This lane will terminate the 10 D4
repositories legs natively ahead of the generic relay, one leaf
per the lane plan in `docs/internal/decisions/repositories-census.md`
(L1–L5); L0 flips nothing and closes no leaf.

## Pin

`RepositoryReadsReadAdmission` v0 (17 re-declared methods),
recorded satellite-side in
contracts/repositories-read-admission.md plus the vendored
upstream copies
(contracts/upstream/repositories_read_admission.go,
contracts/upstream/repositories_read_admission_contract_test.go,
byte-identical at core `d4df251f8d`). Enforcement:
`scripts/check-parity.sh` (`SRC_SHA_REPOSITORIESREADS` block)
plus the core-side frozen method-set test, satisfiability
witness, wire-shapes seal, seeded re-signed rejection, and
production-store mirror.

## Terminated (L0: none yet — all forward)

| Route | Family | Standing (L0) | Leaf |
|---|---|---|---|
| `GET /api/v0/repositories` | repositories | forward (D4 gate) | L1 #257 |
| `GET /api/v0/repositories/by-language` | repositories | forward (D4 gate) | L3 #258 |
| `GET /api/v0/repositories/language-inventory` | repositories | forward (D4 gate) | L3 #259 |
| `GET /api/v0/repositories/{repo_id}/branches` | repositories | forward (D4 gate) | L2 #260 |
| `GET /api/v0/repositories/{repo_id}/content` | repositories | forward (D4 gate) | L4 #261 |
| `GET /api/v0/repositories/{repo_id}/context` | repositories | forward (D4 gate) | L5 #262 |
| `GET /api/v0/repositories/{repo_id}/coverage` | repositories | forward (D4 gate) | L4 #263 |
| `GET /api/v0/repositories/{repo_id}/freshness` | repositories | forward (D4 gate) | L1 #264 |
| `GET /api/v0/repositories/{repo_id}/stats` | repositories | forward (D4 gate) | L4 #265 |
| `GET /api/v0/repositories/{repo_id}/tree` | repositories | forward (D4 gate) | L3 #267 |

The D4 wave gate (`api/d4_wave.go`, served by
`api/d4_terminate.go`) answers every credential shape per the
repositories rule: shared-key terminates, foreign classes relay
explicitly, credential-less 401 with zero core contact. The
family authorizer (`authorizeD4SharedKey`) allows only the
shared-key (AllScopes) identity; the only dest-synthesized
errors are the gate 401, the future-resolver family 403, and the
permanent local 503 (never Retry-After). The story single and the catalog route are separately gated:
story rides its own pin and gate (L6 #266), and
`GET /api/v0/catalog` shares this pin's shape and repositories
mux behind its own independent `ESHU_API_CATALOG_COMPUTE` flag
(#198, `docs/internal/decisions/catalog-census.md` Option 1A).

## Explicitly OUT

The story read (separately gated in L6 #266), the catalog read
(separately gated behind `ESHU_API_CATALOG_COMPUTE` in #198),
Profile, capability gates, grant-before-limit checks,
scoped-token node-by-node filtering, and fixed failure messages:
not flipped by `ESHU_API_REPOSITORIES_COMPUTE` (story/catalog),
or handler behavior proven at byte-parity time and never frozen
here. No serialization anywhere in this lane.

## Proofs (L0)

- Frozen pins: vendored upstream copies byte-identical at the
  mint SHA (`scripts/check-parity.sh`).
- Seam inert: the D4 loop routes through
  `d4FamilyTerminal`; the repositories switch names no
  route, so every terminal on the OFF leg is the locally written 503
  (post-P8 there is no forward transport).
- Wire framing (`eshu-hq/eshu-api#716`, post-P8): since ADR-0002 Phase
  P8 (`#818`) there is no relay leg that flushes as it copies — the
  flag-OFF leg on the flipped repositories routes is the locally
  written `503 backend_unavailable` (`serveD4Terminated` /
  `serveStoryTerminated` via `writeError` through `writeJSON`), and
  the flag-ON leg is the local library lane; both are single buffered
  writes with no flush. The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes — so a flag change changes status and body, and framing on large answers only.
  This lane's parity proofs compare status, headers and body through a
  recorder, which is framing-neutral by design; the shared wire
  mechanism is pinned over real HTTP/1.1 by
  `TestDispatchFallbackFramingIsContentLength`, `TestDispatchFallbackFramingFollowsSizeRule`, `TestContentLargeAnswerFramingChunked`, and `TestContentBoundaryAnswerFramingCutover`.
- Ahead of relay / byte parity / zero-core / latency-pool:
  owed per leaf (L1–L5), not claimed here.

## Rollback

Remove the `d4FamilyTerminal` call in the D4 loop of
`routes()` (or this lane's files): all 10 D4 repository GETs
return to the shared `serveD4Terminated` local 503 (post-P8 there is no
forward to restore). No data migrates and no other family moves.
