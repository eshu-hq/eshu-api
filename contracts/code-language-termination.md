# Code-language relay-leg termination

W6c code-language 1, terminated (Refs `eshu-hq/eshu#9669`, satellite
`eshu-hq/eshu-api#98`). `POST /api/v0/code/language-query`
terminates dest-side inside the W6c language wave gate, ahead of the
generic proxy.

## Pin

`CodeLanguageQueryReadAdmission v0`, recorded in
`contracts/code-language-read-admission.md` at the W6 remainder mint
(`81b756fd84`, the verified core merge of `eshu-hq/eshu#10688`).
The lane consumes only this narrow pin: the bounded graph traversal
(`Run`) plus the three content reads
(`SearchEntitiesByLanguageAndType`,
`SearchEntitiesByLanguageAndTypeForAccess`,
`ListEntityMetadataByIDsForAccess`) — the exact 4 re-declared
methods, with `RunSingle` and every other graph and content leg
sealed OUT. The lane cites no other pin, and no other family may
cite this pin as coverage.

## Census (per route per method)

| Method | `POST /api/v0/code/language-query` |
|---|---|
| `Run` | graph-backed, graph-first-content, and directory branches |
| `SearchEntitiesByLanguageAndType` | content-only branch and the two enrichments |
| `SearchEntitiesByLanguageAndTypeForAccess` | scoped content-only branch (fallback differs) |
| `ListEntityMetadataByIDsForAccess` | anchored metadata enrichment of graph rows (page-clamped) |

Reachability notes, recorded not silently assumed: the entity-type
gate answers before the grant short-circuit (an unsupported type is
a 400 for every caller, granted or not); the empty grant is the
`noBackendReadSourceBackend` empty page with no backend read; the
caller page clamp (200) is coupled to
`taxonomy.MaxLanguageEntityIDLookup` (also 200) — the route clamps
the page before the id set reaches the anchored lookup, and the
reader refuses a larger set rather than truncating it; the graphless
or zero-row graph read falls through to the content-store fallback;
the `guard` entity type routes through the semantic-kind filter,
not the plain function read.

## Serving

- Shared-key (`AllScopes`) callers terminate on the native lane:
  the family authorizer (`authorizeCodeLanguageSharedKey`) runs
  first, then post-P8 the unconfigured terminated lane answers local
  503 with zero core contact. Agreement with the `/api/` dispatch
  catch-all is pinned by
  `TestCodeLanguageTerminatedMatchesUnconfigured503` across both
  negotiated shapes and every driven body shape.
- Credential classes dest cannot resolve fail closed locally at the
  wave gate with 401, zero core contact, and nil relay dispatches
  (post-P8 there is no relay lane; under `ESHU_API_UNIFIED_AUTH=1`
  they resolve locally):
  - scoped API tokens (`Bearer [REDACTED]`, any non-key bearer),
  - OIDC bearers (`Bearer eyJ...` carrying an OIDC `iss`),
  - browser sessions (`eshu_session` / `__Host-eshu_session`
    cookies)
  (`TestCodeLanguageWaveUnresolvableIdentitiesFailClosed401`).
- Credential-less callers — and junk-cookie carriers, per the D2
  follow-up lesson — get the standing dest 401 with zero core
  contact. No public carve-out exists in this lane: the route stays
  inside RequireAuth, keyless callers keep the 401, and no
  public-registration change rides this lane.
- Decision 2: NOT OWED in this lane. There is no tier-C mutation on
  the W6c surface — the wave entry is a read-only POST, and the
  parity corpus carries no mutation outcome
  (`TestCodeLanguageDecision2NotOwed` pins the read-only wave and
  the read-outcome status set).

## D0 / wiring evidence

- `TestCodeLanguageWaveFrozen`: the wave is exactly the one pinned
  W6c POST; nothing else may enter it silently. The table is a NEW
  wave, never an extension of `codeGraphWave`, `deadCodeWave`,
  `codeDivergenceWave`, `relationshipWave`, `codeScanWave`,
  `codeInvestigationWave`, `codeSecretsWave`, or `codeCypherWave`:
  those pins cover their own rows only. Consuming this pin for any
  other route is a NO-GO (arbiter supplemental ruling, §2E).
- `TestCodeLanguageWaveRegisteredNative` (+ slash spellings):
  shared-key calls file their dispatch on the native lane
  (`viaNative`, `local_503` when unconfigured) ahead of the `/api/`
  dispatch catch-all, with zero core contact.
- `TestCodeLanguageAuthorizerCountersPinned`: one allow judgment
  on the `code_language` family per terminated call; the deny
  branch stays observable
  (`TestCodeLanguageDenyBranchShapePinned` pins its 403 shape with
  zero core contact).
- Resilience: dead-core single-attempt 503, pre-cancel and
  mid-flight cancellation inherit the shared dispatch floor (the lane
  adds no retry), and each leg forwards exactly once per caller.
- Spec scope: the route mounts natively, but its Decision 5(c)
  fragment stays core-side for this lane; mounted 230 -> 231,
  disclosed absences 56 -> 57.

## Spec posture

The W6c POST mounts natively, but its Decision 5(c) fragment stays
core-side for this lane. The entry lives in one core file —
`go/internal/query/openapi/paths/code/routes.go` (the
`/code/language-query` entry at `routes.go:54`). Porting the entry
without its referenced schemas would break the verbatim-port rule
`scripts/check-parity.sh` gates — so, like the gap-04 Compare, W6a
Code-flow, W4 search, G-a Code-graph, Wave-4 Drift, dead-code,
divergence, G-b, W6b, W6c investigation, W6c secrets, and W6d
relay-leg lanes, the route is a disclosed spec absence, not a port.
A follow-up spec-port lane claims the key when it ports the entry
entry-shaped with its referenced schemas at a pinned base; until
then the served document is unchanged by this lane.

## Rollback

Revert-to-relay: remove the `s.registerCodeLanguageWave(mux)`
call in `routes()` (or the wave/gate/terminate/test files with this
contract), and the W6c POST returns to the generic relay behind
RequireAuth. The spec absence stays disclosed either way (the route
leaves the mounted set with the lane); no data migrates, and no other
family moves.
