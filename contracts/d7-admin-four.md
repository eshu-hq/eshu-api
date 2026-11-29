# D7 admin-four tier-C dispatch clones contract

Versioned pin record and clone-lane record for the four D7 operator
mutations (`POST /api/v0/admin/backfill`, `POST
/api/v0/admin/dead-letter`, `POST /api/v0/admin/reindex`, `POST
/api/v0/admin/skip`) (Refs `eshu-hq/eshu#9669`, part of
`eshu-hq/eshu#6707`). This lane registers the four explicit routes
inside `RequireAuth` ahead of the generic proxy with the AllScopes
family authorizer and forwards to the same core route with method,
path, query, headers, and body relayed; core bytes come back
unmodified and core re-judges every forwarded call as backstop. Dest
holds no backfill, dead-letter, reindex, or skip state.

## Pin records (satellite-side, D1/D6 precedent)

Pins minted core-side in `eshu-hq/eshu#10312` (merge
`19de7346d11a184bf88d8f307b5d7a9ced0a4657`) and amended by
`eshu-hq/eshu#11783` (merge
`1b0fb89a56270036d213f257f5a1e99d0ffed3ab`, the optional
Idempotency-Key header), unwired seams, recorded here byte-identical
under `contracts/upstream/` at `1b0fb89a56` (re-pinned by
`eshu-hq/eshu-api#535`; every input below is byte-identical at core
main `d148933fa2`):

| Core source at pin | Satellite record | sha256 | Treatment |
| --- | --- | --- | --- |
| `go/internal/query/admin/backfill_admission_contract_test.go` | `contracts/upstream/backfill_admission_contract_test.go` | `50fb9462a3aa2d4869bf43cab7e8af69a92dc5a7a9625339fd6b86be34b5efbe` | verbatim |
| `go/internal/query/admin/dead_letter_admission_contract_test.go` | `contracts/upstream/dead_letter_admission_contract_test.go` | `9c583e7ce8c06384b8c6642f1fea0c1d4581b40d84ca7dae3f94f2f192a56ddb` | verbatim |
| `go/internal/query/admin/reindex_admission_contract_test.go` | `contracts/upstream/reindex_admission_contract_test.go` | `061092ea83a6447af59298e3df5d49ff7878eff0df72bc43e3b7c8fafef44767` | verbatim |
| `go/internal/query/admin/skip_admission_contract_test.go` | `contracts/upstream/skip_admission_contract_test.go` | `e37e12fae27a7dd620d2b1e5233e2b218dc8c57db504ffdb662beb35ffaaab0d` | verbatim |
| `go/internal/query/openapi/paths/status/admin.go` | `contracts/upstream/openapi_status_admin.go` | `17069f5d54e55b33322d6fea1bb767e8c15cfa0593d8466b2621ab26f8b52d2a` | verbatim |
| `go/internal/query/openapi/paths/status/admin_queries.go` | `contracts/upstream/openapi_status_admin_queries.go` | `abc6f3bba763b9b56732f1443d9caf6cdb7685668e70509221bd3e3d7c11c9c0` | verbatim |
| `go/internal/query/openapi/paths/status/admin_schemas.go` | `contracts/upstream/openapi_status_admin_schemas.go` | `d8d014e833ef87d81849b2adfe0a72facce26c16f0508c2f44089dc6fadbcc76` | verbatim |

Each pinned test asserts one version and a frozen method set
(`TestD7ContractRecordsPins` derives both from the copies above and
fails when this list drifts):

- `BackfillAdmissionContractVersion = "v0"`: `RequestBackfill` only
  (call `facts.go:336`); `Store`-as-a-whole, `ReadStore`,
  `RecoveryService`, and `audit.Appender` explicitly out.
- `DeadLetterAdmissionContractVersion = "v0"`: `DeadLetterWorkItems`
  only (call `facts.go:166`); the sibling `dead-letters/query` read
  stays under the D1 `AdminReadAdmission`; `Store`-as-a-whole,
  `ReadStore`, `RecoveryService`, and `audit.Appender` explicitly out.
- `ReindexAdmissionContractVersion = "v0"`: embeds exactly the three
  branch ports: fleet `RequestReindex` (call `reindex.go:83`),
  repository `MatchRepositories` (call `reindex_repository.go:67`),
  and repository `RequestRepositoryReindex` (call
  `reindex_repository.go:112`); `Store`-as-a-whole, `ReadStore`,
  `RecoveryService`, `audit.Appender`, and the `reindex/progress`
  read explicitly out.
- `SkipAdmissionContractVersion = "v1"`: `SkipRepositoryWorkItems`
  (call `facts.go:234`) plus `ResolveReopenTarget` (call
  `facts.go:266`), added by `#11783` so a keyed skip resolves its
  selector before the idempotency claim and an ambiguous selector
  leaves the key unused; `Store`-as-a-whole, `ReadStore`,
  `RecoveryService`, and `audit.Appender` explicitly out.

`scripts/check-parity.sh` gates all seven files at `SRC_SHA_D7`
(`1b0fb89a56270036d213f257f5a1e99d0ffed3ab`).

## Arbiter binding conditions (eshu-hq/eshu#10312, APPROVED-WITH-CONDITIONS)

The ruling's clone-lane conditions are binding on this lane, and each
is discharged or recorded below:

1. **Client-stable idempotency keys with request fingerprints.**
   Tier-C clones neither mint nor validate keys. Core's key is the
   `Idempotency-Key` header, which crosses with every other non-hop
   header (`forwardToCore`); `TestD7Native_IdempotencyKeyHeaderReachesCore`
   pins it (once, omitted, blank, repeated). The ledger
   that makes a retried key safe is core's `admin_replay_requests`,
   not dest behavior. Dest invents, strips, or synthesizes no key.
2. **Finalize/audit bound stack.** The real model is `WithoutCancel` +
   2s `defaultFinalizeTimeout` with a nested 500ms `audit.AppendTimeout`
   per append — and it runs entirely core-side on every forwarded
   request, because the handlers that own it still serve the request.
   Dest adds no finalize of its own; the only dest-side bound on the
   lane is the shared 30s dispatch timeout. Audit posture per clone:
   best-effort-after-commit core-side, unchanged from direct core
   (parity, not a behavior change) — dest appends nothing. Since
   `eshu-hq/eshu#11783` core appends an accepted event after each
   commit and a deny event for an invalid or reused key. No
   fail-closed audit is introduced by this lane; the termination lane
   must state its choice explicitly.
3. **No single core object satisfies ReindexAdmission.** Dest composes
   nothing: this clone forwards to the already-composed core route
   (`POST /api/v0/admin/reindex`), which fans out to the fleet branch
   (default workspace scope: the fleet watermark, returned as
   `requested_at`) and the repository-scoped branch (each selector
   resolved to exactly one git default-branch scope; all-or-nothing —
   any unresolvable selector fails the request with 400 naming every
   such selector, and nothing is recorded). The per-backend fan-out
   the core handler waits for: the Postgres fleet watermark write, the
   repository catalog match reads, and the per-scope watermark writes,
   all behind the request checkpoint the 503 shapes name. Composing
   those ports dest-side belongs to the D0/transport lane, not here.
4. **Tier-C proof box.** Zero dest retries (single attempt in dest;
   transport 500s/503s retryable only end-to-end by the client, never
   by dest): every write-through case pins exactly one upstream hit,
   including the core-500, retryable-503, dead-core, pre-cancel, and
   mid-flight-cancel rows. Duplicate/no-worse-than-core proof:
   `TestD7Native_DuplicateIsNoWorseThanCore` delivers each route twice
   and pins 2 upstream hits with identical bodies and the pin's
   current-state effect count (backfill 2 — not even state-idempotent;
   dead-letter, reindex, and skip 1 — state-convergent). Scope-honesty
   label: tier-C dispatch only, not termination, not removal readiness
   (this document, `api/d7.go`, and the envelope below). Rollback:
   revert-to-relay (below).
5. **Serialization is not a substitute for the replay ledger.** Dest
   holds no queue, no dedup cache, no single-flight: the parallel
   probe pins 16 callers to 16 upstream hits. The ledger is core's and
   covers keyed requests only (see per-operation obligations).
6. **Termination stays last among mutations on D0-proven transport.**
   These are clones, not termination: the in-tree routes stay
   authoritative, and the served spec carries the clone label, not a
   termination claim.

## HTTP shape

- All four: an optional `Idempotency-Key` header, one value of 1 to
  255 visible ASCII bytes; blank, repeated, or longer answers 400.
- Backfill: `scope_id` or `generation_id`, plus the operator note. A
  200 carries the recorded request.
- Dead-letter: `work_item_ids`, `scope_id`, or `stage` (optional
  `failure_class`, `limit`), plus the operator note. A 200 carries the count and the items (a keyed duplicate omits them).
- Reindex: `ingester` (repository only), `scope` (workspace default,
  repository), `repositories` selectors (required with scope
  repository, rejected with scope workspace), `force` (must be true or
  omitted). A 202 carries the watermark(s); a re-run never lowers the
  watermark, and the repository-scoped path records nothing unless
  every selector resolves. Unknown body fields are rejected with 400.
- Skip: `repository_id` (a scope id or source key; a selector matching
  more than one scope fails closed with 409 naming the matched scopes)
  plus the operator note. A 200 counts only rows transitioned by the
  call; a re-run touches only rows still pending, retrying, or failed.
- Every mutating route gates on admin (all-scopes) authorization.
- Unconfigured handler (nil core origin): permanent 503
  `backend_unavailable`, never `Retry-After`.

## Per-operation idempotency/audit obligations (from the pin contracts)

Core discharged these in `eshu-hq/eshu#11783` (merge `1b0fb89a5627`);
the clone lane only forwards. The key is optional: a request with no
`Idempotency-Key` header runs as before. With one, core claims it on
`admin_replay_requests`: a same-key retry answers the recorded outcome,
an unfinished or reused key answers 409, and a failed mutation or
finalize leaves the key `in_progress` with no expiry.

- Backfill: keyless, a re-run records a second row, by decision.
  Keyed, one row per key. Accepted event `backfill_accepted`.
- Dead-letter: keyless, state-convergent, and concurrent duplicates
  both execute. Keyed, a retry answers the recorded count and ids.
  Accepted event `dead_letter_accepted`.
- Reindex: keyless, watermark-safe, and concurrent duplicates both
  execute. Keyed, a retry answers the recorded watermarks. Accepted
  events `reindex_accepted` and `repository_reindex_accepted`.
- Skip: keyless and keyed as dead-letter; accepted event
  `skip_accepted`. A keyed skip resolves its selector before the
  claim, so an ambiguous one answers 409 with the key unused
  (`skip_refused_ambiguous_scope`, the deny event on both paths).

## Native dispatch (tier C, D7)

`api/d7.go` registers the explicit routes inside `RequireAuth` ahead
of the generic proxy —

- `POST /api/v0/admin/backfill`,
- `POST /api/v0/admin/dead-letter`,
- `POST /api/v0/admin/reindex`,
- `POST /api/v0/admin/skip`

— each with the AllScopes family authorizer (plus the trailing-slash
twin on the same handler, so the family is never split across dispatch
paths). Method, path, query, headers (including the original
`Authorization` header), and body forward; core bytes come back
unmodified and core re-judges every forwarded call as backstop.

Scope honesty: dest holds the AllScopes authorizer, but with no
scoped/session resolver the deny branch is unreachable on the live
routes until one lands — the live 403s on these routes are core's.
The deny-shape test pins the contract for the resolver-landing day,
not a live path. Label the family tier-C dispatch (not termination,
not removal readiness) until the dest scoped resolver lands.

Cancel and timeout parity: dest never retries a forwarded mutation, so
a caller cancel or dispatch-timeout answer is the permanent local 503
`backend_unavailable` with exactly one upstream attempt
(`TestD7Native_CanceledContextFailsClosedWithoutRetry`, pinned on the
skip route; `TestD7Native_DeadCoreIs503WithoutRetry`, pinned on the
reindex route).

Audit parity: governance audit stays core-side on forwarded requests.
This lane re-implements nothing.
`scripts/check-parity.sh` gates the lane with the no-core-import proof
(`go list -deps` over the runtime packages must show no
`eshu-hq/eshu` import) alongside the carve-out, sealed-state, 401,
no-retry, envelope-parity, and duplicate proofs above.

OpenAPI: the four route entries move verbatim from the pinned core
files at the D7 merge (satellite-design Decision 5(c)): reindex from
`admin.go`, dead-letter, skip, and backfill from `admin_queries.go`,
with the five `admin_schemas.go` constants they splice
(`adminWorkItemSchema`, `adminBackfillRequestSchema`,
`adminIdempotencyKeyParameter`, `adminKeyedFields`,
`adminWorkItemMutationSchema`) kept as Go source in
`openapi/paths/status/admin_d7.go`. Because core splices those
constants with string concatenation, no line-presence subset proves the
served bytes: `scripts/check-parity.sh` pins the three core files
byte-for-byte, and `TestSpec_D7FragmentMatchesPinnedCore` evaluates the
pinned constants and requires `AdminD7` to equal the four entries byte
for byte. Each entry documents the optional `Idempotency-Key` header
(1 to 255 visible ASCII characters), a 409 for a key conflict, and the
optional `idempotency_key` and `duplicate` response fields
(`TestSpec_D7DocumentsIdempotencyKey`). The four path keys are unique
to this lane and separable from the C-c2, D3, and relayed keys sharing
those files. Assembly adds no new components: the entries reference
only `ErrorResponse` and the versioned response `$ref`s every lane
already carries, and `TestSpec_LocalRefsResolve` fails closed on a
dangling `$ref`. The served dest spec therefore covers exactly the
landed families, and no served key duplicates another lane's route.

## Envelope scope-honesty label

Client-visible scope posture for the four routes: `tier-C dispatch`
— the destination forwards the request to the authoritative in-tree
route and relays its answer; it does not terminate the route
dest-side, resolve scoped/session identity, mint idempotency keys,
keep a ledger, append audit, or bound finalize. Termination and removal
readiness are explicitly not claimed.

## Rollback

Additive. Revert this lane's dest commit (or re-pin the prior digest)
and the four admin-four routes fall back to the generic byte-relay —
where they answer dest 401s until the lane returns. No core change, no
migration, no flag; no dest-side backfill, dead-letter, reindex, or
skip state exists to unwind. Verify by re-running the lane
conformance suite against the reverted tree: the ahead-of-relay
assertions go red (the routes relay again) while every other suite
stays green. No Plan A rehearsal is consumed by this rollback — it
restores a proxy path, not durable state.

## Core state at the pin (`eshu-hq/eshu` `1b0fb89a5627`)

The pin records, the parity gate, and the served OpenAPI fragment all
sit at `1b0fb89a56` (`SRC_SHA_D7`). Relative to the original D7 pins at
`19de7346d11a` (`eshu-hq/eshu#10312`), `eshu-hq/eshu#11783` changed
core as follows, and this lane records it:

- `skip_admission_contract_test.go` pins `SkipAdmission v1`, which adds
  `ResolveReopenTarget`. The backfill, dead-letter, and reindex pin
  tests are byte-identical to the `19de7346d11a` copies and stay v0.
- Core's OpenAPI under `go/internal/query/openapi/paths/status/`
  documents the optional `Idempotency-Key` header, the 409s, and the
  keyed response fields. The served dest fragment
  (`openapi/paths/status/admin_d7.go`) carries all of it, byte-equal to
  the four entries of the pinned core files
  (`TestSpec_D7FragmentMatchesPinnedCore`).
- The full keyed contract is core's
  `docs/public/reference/http-api/admin-idempotency-key.md`.
