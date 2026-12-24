# Repositories read census (epic #69, P0)

P0 record for the 11 `GET /api/v0/repositories*` and
`GET /api/v0/catalog` operations in the `repositories` section of
eshu-hq/eshu-api#69 (#257–#267), taken against `origin/main`
71cc808. At that pin all 11 still forward to the core origin:
`api/d4_wave.go:125-134` mounts the 10 D4 rows (plus
trailing-slash twins, minus the two `d4SlashSkip` literals whose
slash spellings ride the parent list-subtree registration) on one
shared terminal, `api/story_wave.go:89-91` mounts the story single
under its own pin, `api/d4_terminate.go:94` and
`api/story_terminate.go:89` end in `forwardToCore`, and the gates
at `api/d4_terminate.go:105-130` relay foreign credential classes
explicitly. Forwarding behind the local gate is not compute
ownership (ADR-0002 section 1). The D4 conformance and parity
tests at the pin prove forward fidelity only
(`core.lastPath` asserts); no zero-core-call proof exists for any
of these routes, and no `RouteClaim` for repositories exists in
`api/zerocore_census_test.go` — correctly, since all still
forward.

Pins: `github.com/eshu-hq/eshu/go/coreserve` v0.8.2 (the
tag on eshu-hq/eshu d798d26acc) and
`github.com/eshu-hq/eshu/go` v0.0.0-20261204204624-96d23482bb2d
(`go.mod:8,37`; see "Re-census at coreserve v0.8.2" below). Gate 0 (L0 vehicle proof) shows the pinned full
`coreserve.NewCoreServeMux` mounts all 12 repository routes
unconditionally (core `serve_router.go:146`,
`repository/handler.go:63-75`), so no leaf is blocked on
upstream; hand-writing repository query handlers in this repo
stays prohibited. The pin surface for the 10 D4 rows is
`RepositoryReadsReadAdmission` v0
(`contracts/repositories-read-admission.md`, 17 re-declared read
methods, no transport constructor by design); the story single
rides the sibling `RepositoryStoryReadAdmission` v0 and never
this pin. All 17 methods are bounded reads: no `INSERT`/`UPDATE`/
`DELETE`/`CREATE`/`MERGE`/`Exec`, no audit append, no work
claiming on the 10 D4 paths; the pin carries no mutation
surface. Every operation is therefore a read-query GET (P2/P3/P4
per ADR-0002:121-124); none is a P6 mutation. All 11 issues were
dispatched OPEN at 71cc808; none is already satisfied.

## Classification

Store class is the pinned handler's actual store use, opened at
the pin. `Run`/`RunSingle` are the pin's `GraphQuery` methods
(exercised through the list, context, and stats legs, per the
pin's own closure note). Read semantics name the per-route
special cases the L1+ differential suites must pin (409
unindexed ref, cross-repo cursor 400, coverage `last_error`
vocabulary, stats fence 503/499, tree cap-after-filter).

| Issue | Operation | Store class | Pin methods exercised | Read semantics |
|---|---|---|---|---|
| #257 | `GET /repositories` | PG + Graph | `Run` (bounded count) + `ListRepositories` + `ReadPageSelectionsBySlug` + `ReadPageRetirements` | list page, compact/full projection; retirement-only compact, selection+retirement full |
| #258 | `GET /repositories/by-language` | PG (content) | `ReadRepositoriesByLanguage` + `CountRepositoriesByLanguage` | language aggregates over `content_files` + `ingestion_scopes` catalog CTE; ts/tsx, tf/hcl alias families |
| #259 | `GET /repositories/language-inventory` | PG (content) | `RepositoryLanguageInventory` | inventory aggregates, `MAX(indexed_at)` freshness marker per bucket |
| #260 | `GET /repositories/{repo_id}/branches` | Graph + PG (content) | graph traversal + `RepositoryCoverage` + `ListRepoFiles` (limit 1) | ingestion-captured branches+tags; commit-fallback leg when no ref metadata; 400 on cross-repo cursor |
| #261 | `GET /repositories/{repo_id}/content` | PG (content) | `GetFileContent` | indexed bytes; UTF-8 with base64+truncation envelope; 409 on unindexed ref |
| #262 | `GET /repositories/{repo_id}/context` | Graph + PG (content + manifest) | `Run`/`RunSingle` + `ListRepoFiles` (5,000-file window) + manifest `content_entity` facts via delta-overlay snapshot | mixed-store fan-out; partial/degraded reason vocabulary per read |
| #263 | `GET /repositories/{repo_id}/coverage` | PG (content) primary, Graph fallback | `RepositoryCoverage` + graph `RunSingle` fallback chain | closed `last_error` strings; fallback decision, not dual-serve |
| #264 | `GET /repositories/{repo_id}/freshness` | PG (freshness composite) | `ReadRepositoryFreshness` | single-scope composite (resolve → generation → stage counts → shared pending → webhook → selection); verdict rules: open tombstone = retiring/retired (rule 0), `not_selected` gating |
| #265 | `GET /repositories/{repo_id}/stats` | Graph + PG (content) | `RunSingle` (base row) + `ResolveRepository` + `RepositoryCoverage` | 2 s route timeout; null counts + `missing_evidence`, never whole-graph fallback |
| #267 | `GET /repositories/{repo_id}/tree` | PG (content) | `RepoFilePathContext` + `ListRepoFilesByLanguage`/`ListRepoFilesByPath`/`ListRepoFiles` | 50,000-file cap-after-filter; ref-must-equal-indexed-SHA (409 otherwise) |
| #266 | `GET /repositories/{repo_id}/story` | Graph + PG + run-correlation + read-model facets — SEPARATE PIN | sibling `RepositoryStoryReadAdmission` (15 methods), never this pin | hardest leg; L6-gated (see Lane plan); 5,000-row caps, 12,000-candidate budget |
| #198 | `GET /api/v0/catalog` | Graph + PG (workload identities + service-catalog correlations) | `ListWorkloadIdentities` + `ListServiceCatalogCorrelations` (same pin shape) | Separate flag (`ESHU_API_CATALOG_COMPUTE`, `docs/internal/decisions/catalog-census.md` Option 1A): shares the pin's read shape and repositories mux, flips independently of `ESHU_API_REPOSITORIES_COMPUTE` |

Per-route deps (gate-0 proof, coreserve v0.7.0 full mux): only
`CoreServeDeps.DB` (`*sql.DB` → `pgstatus` reader → content
reader, freshness, selections, retirements, manifest stores) and
`CoreServeDeps.Graph` (Neo4j) are consumed; the content store is
built inside coreserve (`NewContentReaderWithReadStore`), so no
separate content client is owed. No D4 leg calls the run
correlation store (the context route's only cross-family reads
are the manifest `content_entity` facts); the CICD legs the
gate-0 table listed as optional do not exist in the handler
source — no `CICDRunCorrelations` call in the repositories
package. Profile/Logger/Instruments are pass-throughs.

REQUIRED (not closed by this census): the per-leaf parity
corpora (valid+invalid bodies, both Accepts, trailing-slash
spellings, dead-DB 503 shapes, and each row's special cases
above) — settled at the leaf that first flips the route, before
any flag-ON claim.

Consistency: eventual reads over reducer-materialized PG and
graph; composite multi-statement reads per request (freshness
resolve → generation → counts → pending → webhook →
selection; list page resolve → batch annotation), no cross-store
transaction, no read-your-writes need. PG legs follow the
primary-pinned sibling precedent
(`internal/supplyread/doc.go:20-27`); read-replica eligibility
is not inherited and is claimed per leaf only with proof. Neo4j
sessions are `AccessModeRead`.

## Auth matrix and the zero-core carve-out

Scoped-token support core-side is per-route (pin
`auth/scoped_routes_repository.go`); an empty grant yields an
empty 200 with no store call, and an explicitly ungranted
`repo_id` yields 404 before any content read. No scoped support
beyond the core allowlist may be claimed for any of these
routes; the P5 auth-matrix move settles per-class judging.

Arbiter ruling (recorded on this drive's issues and PRs; ADR-0002
sequences reads P2–P4 before the P5 auth matrix, and the census
unit is per-credential-class, `api/zerocore_census_test.go:18`):

> Zero-core scope: shared-key class only (RouteClaim
> Credential=shared-key). Scoped-token, OIDC, and browser-session
> callers relay explicitly, core-judged including grant filtering,
> until the P5 auth-matrix move; credential-less 401 with zero
> core contact. Read-query P2/P3/P4; GovernanceAudit unwired —
> the local lane appends no read-authz audit rows, relayed
> classes keep core audit. Epic tick pending flag-on live
> shared-key proof.

`CoreServeDeps.GovernanceAudit` stays nil in the repositories
boot (mirroring `cmd/eshu-api/impact_boot.go:163-177`). Wiring
it would append zero events on the shared-key class yet
reclassify every leaf to a P6 audit-writing leaf (writer pool,
primary budget term, parallel-replica contention proof). The
boot still wires `Governance: GovernanceStatusConfigFromEnv` for
mode-dependent denial parity.

## Vehicle

ADR-0002 section 2: one extracted implementation, no fork. The
pinned coreserve library already serves these handlers:
`query.BuildCoreRouter` (pin `serve_router.go:47`) builds the
`RepositoryHandler` unconditionally from `deps.DB` (content
reader, run correlations, service-catalog correlations,
freshness, selections, retirements) and `deps.Graph`
(`serve_router.go:146-158`). The dest owes boot wiring and the
reader pool, not handlers.

- Flag `ESHU_API_REPOSITORIES_COMPUTE` in the `api` package
  (pattern: `api/impact_compute.go:61,90-102`), read once at
  boot. Flag OFF is byte-for-byte today's forward — the
  rollback inverse for the whole family, no data migration.
  Flag ON serves the local 503, never the relay, on the routes
  a leaf flips (L1+): a flipped route's shared-key class stops
  relaying once its leaf names it there. In L0 no leaf names any
  route, so the routed surface forwards identically OFF==ON
  (pinned by the L0 OFF==ON routing tests); the
  unconfigured/unready 503s the vehicle matrix pins are the
  local lane's answer once a route is flipped, not routed L0
  behavior.
- A repositories-specific mux builder in `cmd/eshu-api`. The
  shared `buildImpactMuxForFlag` stays untouched: it is the
  impact lane's builder, and the repositories lane builds its
  own `buildRepositoriesMuxForFlag` over the same
  `NewCoreServeMux` with the repositories reader pool as DB.
- A per-route terminal selector behind the untouched
  `d4ReadGate` (pattern:
  `api/impact_compute.go:150-186`). The D4 loop calls
  `d4FamilyTerminal`, which returns the repositories
  switch for `Family == "repositories"` wave entries, the
  package_registry switch for `Family == "package_registry"`,
  and the untouched `serveD4Terminated` for every other D4 row; the
  repositories switch (`repositoriesWaveTerminal`) flips only
  the routes its leaf names — in L0 it names none, so the seam
  is provably inert. The `/catalog` row shares the repositories
  family and mux, and flips independently behind
  `ESHU_API_CATALOG_COMPUTE` (#198,
  `docs/internal/decisions/catalog-census.md` Option 1A); while that flag
  is off, the L1+ selector tests pin its forward.
- `CoreServeDeps` the repositories boot sets: `DB` (the probed
  `internal/repositoriesread` pool when one is configured, nil
  otherwise), `Graph` (the shared `graphread.QueryRunner`,
  compile-time asserted `var _ coreserve.GraphQuery`, same as
  `cmd/eshu-api/impact_boot.go:32`), `APIKey` with
  `AuthEnforcementConfigured=true`, `Governance` from env,
  `GovernanceAudit=nil`, an exactly-N filtered `Getenv` (the
  repositories set is empty — no censused key exists at L0;
  later leaves census theirs per handler, never the whole
  env), `Profile=production`, `GraphBackend=neo4j` set
  explicitly (pin deployment values, no dest precedent sets
  them today).
- Graph adapter: no gap — the existing `internal/graphread`
  `QueryRunner` serves, shared with the delta-union and impact
  lanes over one driver and one slots semaphore via
  `graphread.Source`.
- PG reader: `internal/repositoriesread` at L0 (config,
  redacted DSN, `[]AdminMutationGrant` rendered via
  `Grant.Statement` — never hand-written `GRANT` — dest probe,
  digest-pinned grant test, lazy primary-pinned pool),
  mirroring `internal/impactread`. Redaction covers the config
  renderings and the probe/config errors; the core operator
  connect log (coreserve's bounded connector, installed the same
  way on every sibling lane) may carry user/database/host:port
  from the raw pgx text — never the password. The census grants
  the 10 D4 legs' columns plus the story single's columns
  (grants.go); the catalog fact rows (`ListWorkloadIdentities` /
  `ListServiceCatalogCorrelations`) are covered by those same
  column grants (0 new grants) and now serve behind
  `ESHU_API_CATALOG_COMPUTE` (#198,
  `docs/internal/decisions/catalog-census.md` Option 1A). Grant first,
  deploy second.
- Pool budget: the nine current primary consumers sum to
  45/replica against `PrimaryPerReplicaShare` 33
  (`internal/poolbudget/primary.go`) — already twelve over
  before repositories adds a term (47/33 at the default 2;
  spare -14). The repositories term joins as the LAST
  `SaturatingAdd` in the repositories boot as last opener, and
  the standing formula refuses an over-share boot exactly as it
  does for the nine-term set: the term fits the formula
  (refusal, not capacity), so no loosening, no borrowing, no
  re-formula. Only configured pools count, so L0 (no DSN)
  adds 0. A fresh primary connection census must still precede
  any live enablement (`primary.go:25-26`).
  Correction (append-only, 2026-12-05): the ops-qa primary re-census
  is now recorded in `internal/poolbudget/primary.go` (`max_connections`
  1000, standing fleet 692, raising `PrimaryPerReplicaShare()` from 33
  to 124; all fourteen defaults = 55 fit with 69 per replica to spare).
  The pool-budget gate is cleared for `ops-qa` (`ops-prod` remains
  uncensused).
- Boot inserts after the last reader lane (the impact reader,
  whose joint check is the final full-sum validation) and
  before localAuth; the repositories lane's ten-term check
  becomes the final full-sum validator. (Both bullets were true when written; the content reader now opens last and validates the fourteen-term sum, see `content-census.md`.)

Correction (append-only, 2026-12-04): the findings reader has since
landed as the twelfth term and the package-registry reader as the
thirteenth term and the final full-sum validator
(`cmd/eshu-api/package_registry_reader_boot.go`). The repositories lane
is the eleventh term and its check is a prefix; the next pool term goes
after the package-registry reader.

Correction (append-only, 2026-12-04): the content reader (#400-#406) is
that next term, the fourteenth and the final full-sum validator
(`cmd/eshu-api/content_reader_boot.go`); the package-registry check is
now a thirteen-term prefix.

Leaf train (serialized on `api/d4_wave.go`, `api/server.go`,
the boot chain, and this census — author-parallel only where
new files are disjoint, merges strictly serial with
rebase-on-main before each push):

- L0: this census + the 10-row admission pin (no behavior
  change, no credential, closes nothing).
- L1 PG reads (#257, #264): selector entries for list +
  freshness, `RouteClaim{Credential:"shared-key"}` per route,
  dual differential, paired bench. First PG legs over the L0
  reader.
- L2 graph (#260): graph adapter wiring already live from L0;
  branches selector entry + cursor-parity corpus.
- L3 content A (#258, #259, #267): by-language,
  language-inventory, tree entries + alias/shadowing corpus
  (`d4SlashSkip` twins, wildcard-sibling mount trap).
- L4 content B (#261, #263, #265): content, coverage, stats
  entries + timeout/fence matrix (2 s stats fence 503/499,
  coverage `last_error` vocabulary).
- L5 mixed (#262): context entry + per-read degradation
  matrix (graph+content+manifest partial vocabulary).
- L6 story (#266, dispatch-gated): separate pin, separate
  flag decision recorded here — the story terminal flips only
  when (a) L5 merged, (b) gate-0-style proof at the story pin
  for the run-correlation + read-model facet deps, (c) the
  missing `EvidenceBoundaries` spec fragment is ported or its
  omission disclosed. Never folded into another lane, never
  citing the L0 pin.

## Proof (L0)

- Gate 0: pinned full mux mounts all 12 repository routes;
  per-route DB/Graph needs tabled above (throwaway
  `/tmp/muxprobe` evidence, coreserve v0.7.0, nil DB/Graph).
- Pin: `RepositoryReadsReadAdmission` v0 vendored byte-identical
  (`contracts/upstream/repositories_read_admission*.go`,
  `scripts/check-parity.sh` `SRC_SHA_REPOSITORIESREADS`
  block); story pin untouched, never cited, never extended.
- Seam: D4 loop routes through `d4FamilyTerminal`;
  inert for non-repositories rows and byte-identical with the
  flag OFF (pinned by the L0 OFF-leg test); the empty
  repositories switch routes nothing local yet.
- Budget: 47/33 refusal pinned (`internal/poolbudget`
  `budget_test.go`), spare -14; configured-only counting
  keeps L0 at +0.

## Outcome (L1 PG reads: #257, #264)

L1 flips the first two PG legs behind
`ESHU_API_REPOSITORIES_COMPUTE`, one `case` per route in
`repositoriesWaveTerminal` (`api/repositories_compute_l1.go`):
`GET /api/v0/repositories` (#257) and
`GET /api/v0/repositories/{repo_id}/freshness` (#264), both
through `serveRepositoriesLocalAs` with `needsDB=true`, so the
readiness split requires graphReady AND dbReady — an unready
reader answers the local 503, never the relay
(`TestRepositoriesL1DBReadyGate`, every flipped spelling).
The catalog row stays off `ESHU_API_REPOSITORIES_COMPUTE` (it
flips independently behind `ESHU_API_CATALOG_COMPUTE` per #198 /
`docs/internal/decisions/catalog-census.md` Option 1A), pinned by the
updated seam-scope test. The two `d4SlashSkip` twins
(`by-language/`, `language-inventory/`) ride the flipped list
subtree to the library's 404, exactly as core answers them
today — pinned per spelling by the parity suite, consistent
with the L0 census note that those slash spellings ride the
parent list-subtree registration.

- Zero-core: `RouteClaim{shared-key}` per route
  (`Server.serveRepositoriesListLocal`,
  `Server.serveRepositoriesFreshnessLocal`) with
  `AssertNoCorePath`, plus the runtime proof (flag ON: zero
  core hits, zero `http.DefaultTransport` calls, a
  `graphread.impact_graph_query` neo4j span per flipped 200;
  unready answers the local 503 before the library is touched;
  foreign classes relay explicitly, junk/none take the
  standing 401 with zero core contact).
  `GovernanceAudit` stays nil in the repositories boot, so the
  local lane appends no read-authz audit rows.
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, trailing-slash twins, v1 alias): ON vs
  the standalone seeded mux, and OFF-forward vs ON through a
  core origin running the same mux with per-leg forward
  counting, so a stuck-ON switch cannot pass. Corpus:
  compact/full projections, the closed-projection and
  over-long-name 400s, name filter, paging, both Accepts, the
  verdict vocabulary (`current`, `not_selected` with its
  `rule_excluded` reason, `retiring`/`retired` with the rule-0
  tombstone block, `unknown`, `behind` via `expected_commit`),
  the catalog-hit (`payments` resolves through the catalog
  to repo-current and serves the `current` verdict — the
  seed row's name matches the selector exactly, which the
  pin's `CatalogMatches` re-filter requires) and graph
  selector reads, the 404 no-match and 409 ambiguous
  shapes, dead-DB 500s at the first PG touchpoint per
  route, and failure-injection attribution proving each read
  stage answers its own fixed message with no backend text in
  any body. The freshness data `as_of` and truth
  `observed_at` stamp the serving instant, so the byte compare
  normalizes only those two, and only within two minutes of
  now. The seeded data `observed_at`, the generation observed
  time read from PG, compares verbatim. A dedicated test proves
  on the local leg that `as_of` is a live request-instant
  RFC3339, that truth `observed_at` equals it and is not older
  than the run, and that a moved seed generation time moves the
  data `observed_at`.
- Hermetic graph dispatch: the graph fake answers every
  statement the list serve issues — page count, page window,
  the DEPENDS_ON cardinality probe, and the grouped edge read
  (4/4 with real rows over a two-edge canned world, pinned by
  the dispatch test through the `is_dependency` marker) — plus
  the group-size shape for the capped path; anything still
  undispatched fails closed in both Run and RunSingle, so
  gutted coverage would 500 both legs instead of passing
  empty. No seeded expectation needed updating: rows flow on
  both legs identically, so ON-vs-standalone and
  ON-vs-OFF-forward parity still holds byte-for-byte.
- Flipped-subtree garbage (accept-and-document, D4 slash-twin
  precedent, no routing change): the corpus pins four garbage
  spellings under the flipped list subtree (`/repositories/
  garbage`, `/{id}/bogusleg`, `/by-language/extra/deep`,
  `/freshness/extra`) byte-identical ON vs OFF-forward — they
  reach the library's `text/plain` 404 through the parent
  list-subtree registration, exactly as core answers them
  today. A future core-only route nested under `/repositories/`
  that dest never registers would 404 locally with the flag ON
  for the same reason. Likewise there is no `recover()` anywhere
  in the lane: a panicking library propagates out of the
  handler (connection abort, not the lane 503) — unreachable
  behind the readiness gates, recorded here, no code change.
- Read-only statelessness audit: the flipped paths perform no
  writes, claims, or audit appends — `serveRepositoriesLocalAs`
  only reads (origin check, family authorizer, request-budgeted
  library call, outcome filing), the pin's 17 re-declared read
  methods carry no `INSERT`/`UPDATE`/`DELETE`/`CREATE`/`MERGE`/
  `Exec` surface, the boot probe is read-only, and the hermetic
  PG fake fails closed on any write. No write surface was
  found; had one appeared the leaf would have stopped and
  reported instead of covering it. One adjacent load-bearing
  observation, probed hermetically and recorded here rather
  than covered: a DB-nil library mux is not fail-closed for
  these routes (freshness read and full-list selection
  annotation 500, unmatched selector 404s, non-empty compact
  page panics on the nil retirement reader). That configuration
  is unreachable in production — the boot wires `dbReady` only
  for a probed pool and the seam answers the local 503 first —
  so the leaf pins the seam behavior and never builds that mux.
- Pool/routing: primary pinned. L1 joins no new pool term —
  the repositories reader pool already joined as the tenth
  term at L0 (47/33 refusal, spare -14, unchanged) — and
  claims no read replica; every PG leg reads the probed
  primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting) and the unchanged OFF vehicle test. The
  trail after L1: list + freshness local; everything else
  still forwarding.
- Bench (`api/repositories_pg_bench_test.go`, 2000 iterations,
  dest-side only): local ~6.2–6.3 us/op per route vs relay
  ~45.8–46.1 us/op — local runs below the relay bound on both
  routes; absolute numbers ride the escrowed live proof. See
  `docs/internal/w5-latency.md`.

## Outcome (L2 graph: #260)

L2 flips `GET /api/v0/repositories/{repo_id}/branches`
(#260) behind `ESHU_API_REPOSITORIES_COMPUTE`, one `case`
in `repositoriesWaveTerminal`
(`api/repositories_compute_l2.go`), through
`serveRepositoriesLocalAs` with `needsDB=true`, so the
readiness split requires graphReady AND dbReady — an
unready graph OR an unready reader answers the local 503,
never the relay (`TestRepositoriesL2ReadinessGates`, every
flipped spelling; the trailing-slash twin rides the same
gate and reaches the library, which 404s it exactly as
core does today).

Gate-0 readiness resolution (recorded, from the pinned
handler source, not the mux probe): the branches handler
(`internal/query/repository/branches.go` at the census pin)
consumes BOTH stores. `resolveRepositoryPathSelector`
resolves through `selector.ResolveExactForAccess` over
`h.Neo4j` AND `h.Content` (content `MatchRepositories`
first, graph `Run` + `RunSingle` fallback —
`selector/selector.go:186`); `repositoryStatsRepositoryRef`
reads the graph base row first (`Neo4j.RunSingle` over
`repositoryBaseCypher`) with a content `ResolveRepository`
fallback (`stats.go:129`); the refs themselves come from
`readmodel.Refs` over `h.Content` (`ListRepositoryRefs`,
`readmodel/refs.go:28`); the commit-fallback leg reads
`ListRepoFiles` plus `RepositoryCoverage`, both
content-backed. The census table row's "Graph + PG
(content)" stands, with this per-call trace as the
readiness evidence: `needsDB=true` is required, not merely
sufficient. No boot change: the L0 graph wiring and the
reader pool already feed `buildRepositoriesMuxForFlag`
(`cmd/eshu-api/repositories_boot.go`).

- Zero-core: `RouteClaim{shared-key}` for
  (`Server.serveRepositoriesBranchesLocal`) with
  `AssertNoCorePath`, plus the runtime proof (flag ON: zero
  core hits, zero `http.DefaultTransport` calls, a
  `graphread.impact_graph_query` neo4j span per flipped 200
  with the seeded ref rows in the served bytes;
  unready/graph-unready answers the local 503 before the
  library is touched; foreign classes relay explicitly,
  junk/none take the standing 401 with zero core contact).
  `GovernanceAudit` stays nil in the repositories boot, so
  the local lane appends no read-authz audit rows.
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, v1 alias, trailing-slash twins):
  ON vs the standalone seeded mux, and OFF-forward vs ON
  through a core origin running the same mux with per-leg
  forward counting, so a stuck-ON switch cannot pass.
  Corpus (over the branches seed — L1 seed carries no
  refs/files rows, so the same corpus over it compares empty
  worlds on both legs; `runRepositoriesDualDifferentialWithSeed`
  plus a non-vacuity assertion on the default page pin the
  seed): default and envelope pages, the limit bound
  vocabulary (probe, max, zero/over/text 400s), the junk
  cursor 400, the catalog-hit (`payments` resolves through
  the catalog to repo-current and serves its ref page —
  the seed row's name matches the selector exactly, which
  the pin's `CatalogMatches` re-filter requires; previously
  the row matched nothing and the selector 404d on both
  legs), the graph/unknown/unknown-canonical/ambiguous
  selector reads (404/409 for the misses), the
  commit-fallback row (head SHA plus the coverage
  `last_indexed_at`), the empty and commit-less-empty
  200s. Ref timestamps come from the fixed seed build on
  both legs (one shared seed instance), so every byte
  compares exactly with no clock normalization. The
  dynamic cursor walk (three limit=2 pages over six seeded
  refs) runs in parity across all three legs, each leg
  driven by cursors minted on that same leg: the pin's
  cursor token is deterministic (base64 of the JSON
  {version, repo, kind, name} sort key — no randomness, no
  clock), so the test asserts token equality across legs
  and then full byte parity per page, plus a per-leg
  statement delta proving every walk page dispatches the
  refs list query on its own serve. The cross-repo cursor
  400 (repo-current token replayed at repo-billing) runs
  in parity the same way. The walk also pins the exact
  (kind, name) windows, the per-page truncation envelope,
  and the deprecated `tags_truncated` derivation from the
  exact in-memory remainder. Dead-DB 500s at the first PG touchpoint per
  selector class (refs read, catalog match), and
  failure-injection attribution proving the refs stage
  answers its own fixed message with no backend text,
  while the fallback file leg degrades to the pin's empty
  200 by design (a failed file read reports no commit
  row). The library 404s every trailing-slash twin
  (`branches/`, like `freshness/` and the list `/`), so
  the twin corpus pins 404==404 — exactly core's bytes
  today, through the same dest registration that forwards
  them today.
- Hermetic graph+PG dispatch: the fakes answer every
  statement the branches serve issues — the selector
  match (Run) and its zero-row fallback (RunSingle), the
  repository base row (RunSingle), the catalog match, the
  refs list, and the four fallback coverage legs (file
  window, file count, max indexed_at, language buckets,
  entity groups) — 8 graph statements + 14 PG queries
  with real rows over the dispatch corpus (the catalog-hit
  `payments` target included, serving repo-current's ref
  rows), zero undispatched on either store (any unknown
  shape fails closed in both fakes and would 500 both
  parity legs).
  `database/sql` cannot scan a NULL into `*time.Time`,
  so tag rows carry the zero time for the unindexed
  field (the handler omits zero times already).
- Read-only statelessness audit: the flipped path performs
  no writes, claims, or audit appends —
  `serveRepositoriesLocalAs` only reads, the pin's
  re-declared reads carry no `INSERT`/`UPDATE`/`DELETE`/
  `CREATE`/`MERGE`/`Exec` surface, the boot probe is
  read-only, and the hermetic PG fake fails closed on any
  write. Grants: L2 adds `repository_refs` (head_sha,
  indexed_at, is_default, name, observed_at, ref_kind,
  repo_id) to `internal/repositoriesread.Grants` and pins
  its SQL (`content_reader_repository_refs.go`) in the
  census digest (`grants_pin_test.go`, 47 files); the file,
  language, coverage, and catalog legs ride the already
  granted columns. A role holding only the L0 set probes
  incompatible; grant first, deploy second.
- Pool/routing: L2 joins no new pool term — the
  repositories reader pool already joined as the tenth
  term at L0 (47/33 refusal, spare -14, unchanged) — and
  claims no read replica; every PG leg reads the probed
  primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting) and the unchanged OFF vehicle test.
  The trail after L2: list + freshness + branches local;
  everything else still forwarding.
- Bench (`api/repositories_branches_bench_test.go`, 2000
  iterations, dest-side only): local ~6.6 us/op vs relay
  ~45.9 us/op — local runs below the relay bound;
  absolute numbers ride the escrowed live proof. See
  `docs/internal/w5-latency.md`.

## Outcome (L3 content A: #258, #259, #267)

L3 flips `GET /api/v0/repositories/by-language` (#258),
`GET /api/v0/repositories/language-inventory` (#259), and
`GET /api/v0/repositories/{repo_id}/tree` (#267) behind
`ESHU_API_REPOSITORIES_COMPUTE`, one `case` per route in
`repositoriesWaveTerminal`
(`api/repositories_compute_l3.go`), through
`serveRepositoriesLocalAs` with `needsDB=true`, so the
readiness split requires graphReady AND dbReady — an
unready graph OR an unready reader answers the local 503,
never the relay (`TestRepositoriesL3ReadinessGates`, every
flipped spelling; the two slash-skip twins ride the flipped
list subtree to the library's 404, the tree twin its
explicit registration to the same 404, each exactly as core
answers them today).

Gate-0 readiness resolution (recorded, from the pinned
handler source, not the mux probe): by-language and
language-inventory consume the content store ONLY —
`listRepositoriesByLanguage` calls `ReadRepositoriesByLanguage`
(`limit > 0`) or `CountRepositoriesByLanguage` (`limit == 0`)
and `getRepositoryLanguageInventory` calls
`RepositoryLanguageInventory`, none touching `h.Neo4j` and
none resolving a selector — so for these two `needsDB=true`
is sufficient AND the graph gate stays conservative (the seam
has no DB-only split; requiring both keeps the single
readiness shape of the lane). Tree consumes BOTH stores:
`resolveRepositoryPathSelector` resolves through
`selector.ResolveExactForAccess` over `h.Neo4j` AND `h.Content`
(content `MatchRepositories` first, graph `Run` + `RunSingle`
fallback — with the proven refinement that a canonical
`repo-*` selector short-circuits with zero store calls,
`selector.go:197-201`, so only the repository base row
reaches the graph on canonical serves);
`repositoryStatsRepositoryRef` reads the graph base row first
(`Neo4j.RunSingle` over `repositoryBaseCypher`) with a content
`ResolveRepository` fallback; the files come from
`RepoFilePathContext` plus the pushed-down
`ListRepoFilesByLanguage` / `ListRepoFilesByPath` or the
`ListRepoFiles` fallback, and `ref` validation re-reads
`ListRepositoryRefs` via `readmodel.Refs`. Readiness therefore
splits `needsDB=true` on all three: required, not merely
sufficient. No boot change: the L0 graph wiring and the
reader pool already feed `buildRepositoriesMuxForFlag`
(`cmd/eshu-api/repositories_boot.go`).

- Zero-core: `RouteClaim{shared-key}` per route
  (`Server.serveRepositoriesByLanguageLocal`,
  `Server.serveRepositoriesLanguageInventoryLocal`,
  `Server.serveRepositoriesTreeLocal`) with
  `AssertNoCorePath`, plus the runtime proof (flag ON: zero
  core hits, zero `http.DefaultTransport` calls, non-vacuous
  served bytes per route; tree carries the
  `graphread.impact_graph_query` neo4j span; the two
  content-only legs emit no graph span by pin design — their
  local evidence is the dispatched PG statement on the serve
  itself (`language_rows AS MATERIALIZED`, `per_repo AS`) —
  recorded here, not excepted; unready answers the local 503
  before the library is touched; foreign classes relay
  explicitly, junk/none take the standing 401 with zero core
  contact). `GovernanceAudit` stays nil in the repositories
  boot, so the local lane appends no read-authz audit rows.
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, v1 alias, trailing-slash twins): ON
  vs the standalone seeded mux, and OFF-forward vs ON
  through a core origin running the same mux with per-leg
  forward counting, so a stuck-ON switch cannot pass. Corpus
  (over the L3 content seed — language-diverse files with
  per-repo indexed times, catalog names, and refs; L1 seed
  carries no language/files rows, so the same corpus over it
  would compare empty worlds on both legs, hence the
  dedicated seed plus non-vacuity assertions on every valid
  shape): the go page with catalog decoration (2 repos, 3
  files), the ts/tsx + terraform/hcl/tfvars alias families
  (plus the TS case fold, byte-identical), the unknown
  language empty 200, the limit==0 count shape, paging with
  the truncated flag, the required-language 400s, the
  inventory buckets (go first at 2 repos/3 files, then
  file-count/language order) with paging and the limit==0
  default, the tree root (indexed ref, dirs-first order,
  child counts), recursive, subdir and unknown/file-path
  404s, the pushed-down language filter (alias, real-dir
  empty 200, language+path), the ref verdict vocabulary
  (indexed 200, stale branch/tag 409, unknown 404, ref-less
  409), the selector reads (unknown 404, ambiguous 409,
  catalog-hit through the payments row, graph selector),
  Accepts, trailing-slash twins, v1 aliases, and the
  flipped-subtree garbage (by-language/extra/deep,
  language-inventory/extra/deep, tree/extra/deep) byte-
  identical 404==404 on all three legs. Indexed times come
  from the fixed seed build on both legs (one shared seed
  instance), so every byte compares exactly with no clock
  normalization. The 50,000-file cap boundary runs over the
  dedicated cap seed (50,001 files, one past the cap) in
  three-leg parity: unfiltered truncates at exactly 50,000
  file rows (single-level collapses to the one surviving
  dir), unfiltered recursive keeps 50,000 files + 1 dir with
  truncated=true, the one-file python filter stays
  truncated=false, and the 50,000-file go filter fills but
  never exceeds the cap — the cap-after-filter proof, since
  the same world truncates unfiltered and serves whole
  filtered. Dead-DB 500s at the first PG touchpoint per
  shape (by-language read/count, inventory, tree files,
  tree path context, tree catalog match), and
  failure-injection attribution proving each read stage
  answers its own fixed message with no backend text,
  including the tree ref-validation 500.
- Hermetic graph+PG dispatch: the fakes answer every
  statement the three flipped serves issue — 14 PG + 7 graph
  statements with real rows over the 9-serve dispatch
  corpus (asserted per statement delta on each serve):
  the by-language aggregate-plus-page and its count shape,
  the inventory aggregate, the tree fallback list,
  pushed-down language/path reads, path contexts, ref
  validation, catalog matches, selector reads, and base
  rows; zero undispatched on either store (any unknown
  shape fails closed in both fakes and would 500 both
  parity legs). The fake's `CheckNamedValue` resolves
  `driver.Valuer` wrappers (array.Of language/grant sets) to
  their wire literal before the scalar checks, mirroring
  the live pgx driver; anything else still fails closed.
- `d4SlashSkip` picker discipline: the two content-A twins
  keep exactly one registration each (the exact spellings
  flipped in the repositories switch; their slash spellings
  still ride the parent list-subtree registration, which the
  L1 switch already serves locally). Picker changes were
  validated by exact + slash + v1 alias + garbage subpaths
  on all three routes, and the L0/L1/L2 suites stay green
  unchanged in shape (vehicle + routed-forward matrix only
  widen their skip/flip sets).
- Read-only statelessness audit: the flipped paths perform
  no writes, claims, or audit appends —
  `serveRepositoriesLocalAs` only reads, the pin's
  re-declared read methods carry no `INSERT`/`UPDATE`/
  `DELETE`/`CREATE`/`MERGE`/`Exec` surface, the boot probe
  is read-only, and the hermetic PG fake fails closed on
  any write. Grants: L3 joins no new table or column — the
  by-language, inventory, and tree legs read
  `content_files` (artifact_type, commit_sha, content,
  content_hash, indexed_at, language, line_count,
  relative_path, repo_id), `ingestion_scopes` (catalog
  CTEs), and `repository_refs`, all already granted at
  L0/L2 and pinned in the census digest
  (`grants_pin_test.go`). A role holding only the L0 set
  probes compatible (L2 proved the refs addition; no L3
  addition exists).
- Pool/routing: L3 joins no new pool term — the
  repositories reader pool already joined as the tenth
  term at L0 (47/33 refusal, spare -14, unchanged) — and
  claims no read replica; every PG leg reads the probed
  primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting — the OFF pin for the flipped routes,
  which the shared vehicle matrix skips) and the unchanged
  OFF vehicle test (the OFF pin for every row no leaf
  flipped). The trail after L3: list + freshness + branches +
  by-language + language-inventory + tree local; everything
  else still forwarding.
- Bench (`api/repositories_content_bench_test.go`, 2000
  iterations, dest-side only): local ~5.9–6.2 us/op per
  route vs relay ~45.4–47.6 us/op — local runs below the
  relay bound on all three routes; absolute numbers ride
  the escrowed live proof. See `docs/internal/w5-latency.md`.

## Outcome (L4 content B: #261, #263, #265)

L4 flips `GET /api/v0/repositories/{repo_id}/content`
(#261), `GET /api/v0/repositories/{repo_id}/coverage`
(#263), and `GET /api/v0/repositories/{repo_id}/stats`
(#265) behind `ESHU_API_REPOSITORIES_COMPUTE`, one `case`
per route in `repositoriesWaveTerminal`
(`api/repositories_compute_l4.go`), through
`serveRepositoriesLocalAs` with `needsDB=true`, so the
readiness split requires graphReady AND dbReady — an
unready graph OR an unready reader answers the local 503,
never the relay (`TestRepositoriesL4ReadinessGates`, every
flipped spelling; the trailing-slash twins ride their
explicit registrations to the library's 404, each exactly
as core answers them today).

Gate-0 readiness resolution (recorded, from the pinned
handler source, not the mux probe): content resolves through
`selector.ResolveExactForAccess` over `h.Neo4j` AND
`h.Content` (content `MatchRepositories` first, graph `Run`
+ `RunSingle` fallback — with the proven refinement that a
canonical `repo-*` selector short-circuits with zero store
calls), re-reads the repository ref through
`repositoryStatsRepositoryRef` (graph `RunSingle` base row
first, content `ResolveRepository` fallback only when the
graph returns no row — a graph error fails, never falls
back), then reads the single file through `GetFileContent`
and validates the requested ref through
`readmodel.ValidateSelectedRepositoryRef` (404 unknown, 409
stale or ref-less). Coverage resolves the selector the same
way, re-resolves through `resolveCoverageRepositoryID`,
then reads the content store FIRST: when
`RepositoryCoverage` is available the graph legs never run
(the response carries "graph coverage stats skipped
because content store coverage is available"). Only when
the content store is ABSENT (nil Content) does the local leg
fall back to the 2 s-bounded graph coverage stats — a
fallback, never a dual-serve — and a failed graph read
answers its error status instead of a partial. A failed
content read answers the error status (`repository
coverage query failed`), never the fallback: pinned in-tree
(`TestRepositoriesCoverageReadErrorIssuesNoGraphStatements`
serves the fixed 500 with graph statement delta 0 on the
failing serve for each of the four content-store sub-legs —
file count, max indexed_at, language buckets, entity
distribution) and in parity. Graph failures on the
coverage/stats/content graph legs are pinned in-tree too
(`TestRepositoriesL4GraphErrorShapes`: the content and stats
base-row reads fail to their fixed 500s, never the content
fallback; the coverage selector maps through the selector
contract's fixed 500 and the nil-store graph-stats read
through the coverage 500 — all with zero core contact).
Stats resolves through
`resolveRepositoryStatsPathSelector` (bounded graph-read
503/504 contract on the selector), reads the identity
through `repositoryStatsRepositoryRef` (graph base row
first, content fallback only on a no-row graph answer),
then reads the content coverage under the 2 s route
timeout; a failed coverage read degrades to the 200 partial
(null counts, `missing_evidence`, closed `last_error` set)
or answers 503/499 through the fence/cancel mapping —
never the whole-graph traversal the coverage leg keeps.
Readiness therefore splits `needsDB=true` on all three:
required, not merely sufficient — and deliberately
conservative for canonical coverage, which would serve
content-only with the graph down: the seam 503s first, so
the lane never routes there unready (the same single-shape
argument as the two DB-only L3 legs). No boot change: the
L0 graph wiring and the reader pool already feed
`buildRepositoriesMuxForFlag`
(`cmd/eshu-api/repositories_boot.go`).

- Zero-core: `RouteClaim{shared-key}` per route
  (`Server.serveRepositoriesContentLocal`,
  `Server.serveRepositoriesCoverageLocal`,
  `Server.serveRepositoriesStatsLocal`) with
  `AssertNoCorePath`, plus the runtime proof (flag ON: zero
  core hits, zero `http.DefaultTransport` calls, non-vacuous
  served bytes per route; content and stats carry the
  `graphread.impact_graph_query` neo4j span; coverage emits
  no graph span by pin design — its content-available path
  never touches the graph — so its local evidence is the
  dispatched PG coverage statement on the serve itself,
  recorded here, not excepted; unready answers the local
  503 before the library is touched; foreign classes relay
  explicitly, junk/none take the standing 401 with zero
  core contact). `GovernanceAudit` stays nil in the
  repositories boot, so the local lane appends no
  read-authz audit rows.
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, v1 alias, trailing-slash twins):
  ON vs the standalone seeded mux, and OFF-forward vs ON
  through a core origin running the same mux with per-leg
  forward counting, so a stuck-ON switch cannot pass.
  Corpus (over the L4 content-B seed — file bytes with the
  truncation boundary, coverage aggregates, entity rows,
  refs; the L3 seed carries no content bytes, so the same
  corpus over it would compare empty file worlds on both
  legs, hence the dedicated seed plus non-vacuity
  assertions on every valid shape): the text file
  round-trip (indexed bytes, original size), the
  non-UTF-8 binary (base64, original size), the three
  truncation boundary files (over-cap truncated to exactly
  the 1 MiB cap, exact-cap whole, mid-rune straddler cut
  back one byte under the cap in valid UTF-8), the over-cap
  binary pair (all-0xFF past the cap serves EMPTY utf-8
  with truncated=true — the pin's truncateUTF8 strips the
  invalid suffix run entirely, never base64-at-cap — and
  the just-under-cap mixed binary serves whole base64 with
  truncated=false), the stored-blank language rows (the
  coverage `""` bucket, which stats drops from its language
  names — the pin's coverage SQL has no NULLIF, unlike the
  inventory SQL), the content-fallback identity world
  (repo-fallback absent from the graph resolves through
  the content catalog to the same content+stats 200
  shapes), the
  missing/unknown path shapes (400/404), the ref verdict
  vocabulary (indexed 200, stale branch/tag 409, unknown
  404, ref-less 409), the selector reads (unknown 404,
  ambiguous 409, unknown-canonical 404, catalog-hit,
  graph), the coverage content-first 200s (covered,
  small, file-only, and empty worlds — the empty world
  answers zeros with the same content-first last_error,
  since the store answered), the stats complete 200s and
  the null-count partials (`"file_count":null`,
  `missing_evidence ["content_store_coverage"]`,
  `"last_error":"content store coverage unavailable"`,
  never a graph traversal), Accepts, trailing-slash
  twins, v1 aliases, and the flipped-subtree garbage
  byte-identical 404==404 on all three legs. Indexed and
  seed-fixed times compare exactly with no clock
  normalization; stats carries no request-time fields.
- Timeout and cancel shapes (genuine context failures,
  never invented verdicts): the stats 2 s route budget is
  proven end to end (the fake honors the query context on
  the armed fragment, so the pin's own budget expires and
  the route degrades to the 200 partial with
  `"timeout":true` and the
  `content_store_coverage_timeout` last_error); the stats
  selector timeout maps to the 504 lookup shape; client
  cancel answers 499 with the fixed per-route message on
  the standalone and flag-ON legs identically (the
  OFF-forward leg cannot carry a canceled context, so
  parity there is standalone==ON by design). The
  reader-fence 503 itself (a stale/unavailable fenced
  reader verdict) is NOT hermetically reachable: the
  verdict sentinels live behind the pin module's internal
  boundary, so no dest fake can produce them — the 503
  mapping stays covered by the pin's own
  `server_failure_test.go`, and the lane pins the seam 503
  (unready stores), the 504 selector timeout, the
  timeout-degrade partials, and the 499 cancels. No
  fallback is invented anywhere: the nil-store graph
  fallback is recorded directly against the library (nil
  DB, live graph — 200 with the seed-wired graph numbers
  (`"graph_file_count":14, "graph_entity_count":7` on the
  content-B seed: the fake's graph-stats arm serves the
  seed's file/entity counts on their own
  file_count/entity_count keys, never the base row, which
  carries neither key and would read as zeros) and
  `"last_error":"content store not available"`, closing
  the two-string coverage vocabulary) without a lane
  claim, since the seam 503s that configuration first.
- Hermetic graph+PG dispatch: the fakes answer every
  statement the three flipped serves issue — the
  single-file content read, the catalog match, the ref
  validation, the coverage aggregate (file count,
  max indexed_at, language buckets, entity distribution),
  and the selector, base-ref, and graph-stats graph legs —
  with real rows, pinned per statement delta on the serve
  itself: 1,2,2,2,4,4,4 PG and 1,1,2,1,0,1,1 graph across
  the 7-serve corpus, 19 PG + 7 graph in total (canonical
  coverage issues zero graph statements — the
  content-first decision, counted, not excepted). The
  base-row and graph-stats cyphers dispatch on separate
  arms (the stats cypher matches first on REPO_CONTAINS
  with seed-wired file_count/entity_count keys), and the
  graph fake carries a fail hook for error injection. Any
  unknown shape fails closed in both fakes and would 500
  both parity legs.
- `d4SlashSkip` picker discipline: the L4 routes are
  parameterized, so no skip entry changes; the picker
  grows by exactly three `case`s, and the statement
  dispatch above counts zero undispatched statements on
  either store. Validated by exact + slash + v1 alias +
  garbage subpaths on all three routes, and the
  L0/L1/L2/L3 suites stay green unchanged in shape
  (vehicle + routed-forward matrix only widen their
  flip/skip sets).
- Read-only statelessness audit: the flipped paths perform
  no writes, claims, or audit appends —
  `serveRepositoriesLocalAs` only reads, the pin's
  re-declared read methods carry no `INSERT`/`UPDATE`/
  `DELETE`/`CREATE`/`MERGE`/`Exec` surface, the boot probe
  is read-only, and the hermetic PG fake fails closed on
  any write. Grants: L4 joins no new table or column —
  the content, coverage, and stats legs read
  `content_files` (repo_id, relative_path, commit_sha,
  content, content_hash, line_count, language,
  artifact_type), `content_entities` (entity_type,
  count, indexed_at), `ingestion_scopes` (catalog CTEs),
  and `repository_refs`, all already granted at L0/L2 and
  pinned in the census digest (`grants_pin_test.go`). A
  role holding only the L0 set probes compatible (L2
  proved the refs addition; no L4 addition exists).
- Pool/routing: L4 joins no new pool term — the
  repositories reader pool already joined as the tenth
  term at L0 (47/33 refusal, spare -14, unchanged) — and
  claims no read replica; every PG leg reads the probed
  primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting) and the unchanged OFF vehicle test.
  The trail after L4: list + freshness + branches +
  by-language + language-inventory + tree + content +
  coverage + stats local; context + story still
  forwarding.
- Bench (`api/repositories_content_b_bench_test.go`, 2000
  iterations, dest-side only): local ~5.8–6.6 us/op per
  route vs relay ~43.9–46.1 us/op — local runs below the
  relay bound on all three routes; absolute numbers ride
  the escrowed live proof. See `docs/internal/w5-latency.md`.

## Outcome (L5 mixed: #262)

L5 flips `GET /api/v0/repositories/{repo_id}/context`
(#262) behind `ESHU_API_REPOSITORIES_COMPUTE`, one `case`
in `repositoriesWaveTerminal`
(`api/repositories_compute_l5.go`), through
`serveRepositoriesLocalAs` with `needsDB=true`, so the
readiness split requires graphReady AND dbReady — an
unready graph OR an unready reader answers the local 503,
never the relay
(`TestRepositoriesL5ReadinessGates`, every flipped
spelling; the trailing-slash twin rides its explicit
registration to the library's 404, each exactly as core
answers them today).

Gate-0 readiness resolution (re-derived from the CURRENT
pin source for this leaf, coreserve v0.8.0 with
`github.com/eshu-hq/eshu/go v0.0.0-20261202222436-ee2db95fe2ec`,
not the L0 mux probe): the context handler
(`internal/query/repository/context.go` at the pin)
consumes the graph, the content store, AND the manifest
store. The selector resolves through
`selector.ResolveExactForAccess` over `h.Neo4j` AND
`h.Content` (content `MatchRepositories` first, graph `Run`
+ `RunSingle` fallback — with the proven refinement that a
canonical `repo-*` selector short-circuits with zero store
calls); the identity reads the repository base row first
(`Neo4j.RunSingle` over `repositoryBaseCypher` — a graph
error fails to the fixed 500, a no-row answer to the 404,
never a content fallback); the summary counts read the
content read model first and the three bounded graph counts
on a cold read model (a graph-count error fails to the
fixed 500); entry points and infrastructure prefer the
content read model with graph fallbacks; relationships,
relationship overview, and consumers prefer the content
read model with graph traversals on a cold read model; the
API surface reads the graph endpoint count (with the paged
detail past zero); deployment evidence reads the content
read model first (a read-model error fails to the fixed
500) then the two bounded graph directions; the file window
reads `ListRepoFiles` with a 5001-row lookahead and
truncates at exactly 5000; deployment artifacts hydrate
and parse the anchor and related files; languages come
from coverage (graph fallback when coverage is
unavailable); runtime declarations run two graph reads;
manifest dependencies run the delta-overlay snapshot over
`fact_records`. NO `CICDRunCorrelations` call exists on
this path — the run-correlation store is story-only
(`handler.go` wires it; only the story handler reads it).
Verified against the v0.8.0 pin, matching the L0-executor
correction. Readiness therefore splits `needsDB=true`:
required, not merely sufficient — and deliberately
conservative for canonical serves, which would resolve
without the graph: the seam 503s first, so the lane never
routes there unready (the same single-shape argument as
the L3/L4 DB legs). No boot change: the L0 graph wiring
and the reader pool already feed
`buildRepositoriesMuxForFlag`
(`cmd/eshu-api/repositories_boot.go`).

v0.8.0 precision beyond the census row (no contradiction,
recorded here): the context coverage leg reads the
ONE-statement narrow port (`RepositoryContextCoverage`:
grouped language buckets, file count derived — the census
row never specified the statement count), not the
four-statement `RepositoryCoverage` aggregate the coverage
and stats legs use. The deployment-evidence read-model
fast path never issues in this mux (observed across every
serve: the pin's graph directions serve instead — the
same construction serves production, so parity still
proves the pin's bytes). The context selector has no 504
branch: a failed catalog match maps through
`selector.WriteLookupFailure` to the fixed 500 (the 504
contract is stats-specific). The content entry-points
read answers Available on an empty table, so its graph
fallback runs only on a content error. The
deployable-unit merge never issues on a cold read model
(it runs only on a live one); the pin's own
`context_degraded_reads_test.go` covers it.

- Zero-core: `RouteClaim{shared-key}` for
  (`Server.serveRepositoriesContextLocal`) with
  `AssertNoCorePath`, plus the runtime proof (flag ON: zero
  core hits, zero `http.DefaultTransport` calls, non-vacuous
  served bytes — identity, counts, every panel — with the
  `graphread.impact_graph_query` neo4j span on the serve;
  unready answers the local 503 before the library is
  touched; foreign classes relay explicitly, junk/none take
  the standing 401 with zero core contact).
  `GovernanceAudit` stays nil in the repositories boot, so
  the local lane appends no read-authz audit rows.
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, v1 alias, trailing-slash twins):
  ON vs the standalone seeded mux, and OFF-forward vs ON
  through a core origin running the same mux with per-leg
  forward counting, so a stuck-ON switch cannot pass.
  Corpus (over the L5 context seed — mixed-store rows the
  L4 seed carries none of, hence the dedicated seed plus
  non-vacuity assertions on every panel): the default and
  envelope shapes, the `evidence_detail` vocabulary (full,
  handles, invalid 400), the `include_dev_dependencies`
  flag (off serves the runtime fact, on adds the dev fact),
  the selector reads (unknown 404, unknown-canonical 404,
  ambiguous 409, catalog-hit through `payments`,
  graph-selector through `billing-svc`), the empty worlds
  (notselected, retired), Accepts, trailing-slash twins, v1
  aliases, and the flipped-subtree garbage
  byte-identical 404==404 on all three legs. Indexed and
  seed-fixed times compare exactly with no clock
  normalization (the manifest freshness renders the
  seed-fixed generation time identically on all legs).
  Window truncation is pinned on the far-over-cap world in
  three-leg parity over the dedicated cap seed (50001
  files): the window clips at exactly 5000 with the
  `repository_context_file_read_truncated_at_5000` reason
  while `file_count` keeps the coverage-derived 50001.
  Exact-threshold behavior (4999/5000/5001 files) is covered
  implicitly by pin parity.
  The degradation matrix runs the same three legs over
  failure-injected seeds: every serving sub-read failing
  independently answers its exact degraded vocabulary (or
  its fixed fatal shape) with partial payload bytes ON vs
  standalone vs OFF-forward — coverage, entry-points
  content+graph, infrastructure content+graph, file window
  (with the artifact load skipped and both artifact keys
  absent), hydration, manifest page/targets/freshness,
  selector catalog match, the three summary counts, base
  row, graph selector, relationships, both overview
  directions, consumers, API surface count+detail, source
  tool, languages (coupled with coverage, as the pin
  couples them), runtime declarations, deployment evidence
  direction, and related sources. The scope lookup, the
  dependency-count aggregate, and the resolved_relationships
  legs are excluded by design: they already miss (zero
  rows) on the happy path, so failing them converges on
  the same graph fallback with identical bytes — the
  serving graph-count failure rows carry those legs
  instead. Dead-DB 500s at the first fatal PG touchpoint
  (the deployment-evidence read model; the catalog match
  for a non-canonical selector), the 499 client-cancel
  mapping, and failure-injection attribution proving each
  fatal stage answers its own fixed message with no backend
  text in any body, including the reason-bearing 200s.
- Hermetic graph+PG dispatch: the fakes answer every
  statement the flipped serve issues — 15 PG + 16 graph on
  the canonical serve (coverage buckets, scope lookup,
  dependency count, the two read-model WITH queries,
  entry-points, type-filtered entities, the anchor+related
  file lists, the plural hydration read, the blank check,
  the manifest page/targets/freshness snapshot, the
  identity, the three counts, the three relationship
  traversals, the endpoint count+detail, the two evidence
  directions, the related sources, and the two runtime
  reads) with real rows, pinned per statement delta on the
  serve itself: 58 PG + 65 graph in total across the 4-serve
  corpus (canonical, catalog-hit, graph-selector with its
  graph infrastructure fallback, empty world with its
  graph infrastructure fallback and count-0-skipped API
  detail). Any unknown shape fails closed in both fakes and
  would 500 (fatal legs) or add an unexpected partial
  reason (degrading legs) on both parity legs. The fake
  gained two pin-faithful emulations: the pgx exec-mode
  lead argument is consumed, never bound (named-int32-kind
  args widen like their underlying kind), and the manifest
  page skips it so $1 is the scope exactly like the pin's
  SQL numbers it.
- `d4SlashSkip` picker discipline: the L5 route is
  parameterized, so no skip entry changes; the picker
  grows by exactly one `case`, and the statement
  dispatch above counts zero undispatched statements on
  either store. Validated by exact + slash + v1 alias +
  garbage subpaths, and the L0/L1/L2/L3/L4 suites stay green
  unchanged in shape (vehicle + routed-forward matrix only
  widen their skip/flip sets).
- Read-only statelessness audit: the flipped path performs
  no writes, claims, or audit appends --
  `serveRepositoriesLocalAs` only reads, the pin's
  re-declared reads carry no `INSERT`/`UPDATE`/`DELETE`/
  `CREATE`/`MERGE`/`Exec` surface, the boot probe is
  read-only, and the hermetic PG fake fails closed on any
  write. Grants: L5 joins no new table or column — the
  context legs read `content_files`, `content_entities`,
  `ingestion_scopes`, `repository_refs`, and
  `fact_records` / `scope_generations`, all already granted
  at L0/L2 and pinned in the census digest
  (`grants_pin_test.go`). A role holding only the L0 set
  probes compatible (L2 proved the refs addition; no L5
  addition exists). CORRECTION (L6): the L5 record wrongly
  listed `resolved_relationships` and
  `relationship_generations` as already granted — the
  manifest at L5 held neither table (verified against
  `grants.go` at the L5 merge). Per the L6 arbiter ruling,
  the L5 legs error-swallowed those reads to graph fallbacks
  so nothing visibly broke, while the story's
  deployment-evidence leg propagates the error to its fixed
  500 (`deployment_evidence_store.go`) — which is why the
  grant extension is mandatory in L6, and why granting now
  also lights up the L5 read-model fast paths live.
- Pool/routing: L5 joins no new pool term — the
  repositories reader pool already joined as the tenth
  term at L0 (47/33 refusal, spare -14, unchanged) — and
  claims no read replica; every PG leg reads the probed
  primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting) and the unchanged OFF vehicle test.
  The trail after L5: list + freshness + branches +
  by-language + language-inventory + tree + content +
  coverage + stats + context local; story still
  forwarding.
- Bench (`api/repositories_context_bench_test.go`, 2000
  iterations, dest-side only): local ~6.6 us/op vs relay
  ~45.6 us/op — local runs below the relay bound;
  absolute numbers ride the escrowed live proof. See
  `docs/internal/w5-latency.md`.

## Outcome (L6 story: #266)

L6 flips `GET /api/v0/repositories/{repo_id}/story`
(#266) behind `ESHU_API_REPOSITORIES_COMPUTE`, hung off the
untouched `storyReadGate` (`api/repositories_compute_l6.go`:
`serveRepositoriesStoryRouted` — flag OFF keeps the
byte-for-byte terminated forward, flag ON serves the
shared-key class locally). The route never enters the D4
picker: the story keeps its own wave and gate, and no second
flag, mux, or pool is minted.

Separate-flag decision (owed since the census first
recorded the gate conditions): the boot already builds the
one repositories mux (story handler included) under
`ESHU_API_REPOSITORIES_COMPUTE`; a separate flag would
duplicate boot/pool wiring for no rollback gain. Rollback
stays one boolean for the family.

Gate-0 readiness resolution (re-derived from the CURRENT
pin source for this leaf, coreserve v0.8.0 with
`github.com/eshu-hq/eshu/go v0.0.0-20261202222436-ee2db95fe2ec`,
not the L0 mux probe): the story handler
(`internal/query/repository/handler.go getRepositoryStory`)
consumes the graph, the content store, AND the run
correlation store. The Capability gate runs first
(`RequireContextOverview`), then the evidence_detail
vocabulary (full default, handles, unknown 400) validates
before any read. The selector resolves through
`resolveRepositoryPathSelector` over `h.Neo4j` AND
`h.Content` (content `MatchRepositories` first, graph `Run`
+ `RunSingle` fallback — with the proven refinement that a
canonical `repo-*` selector short-circuits with zero store
calls); identity reads the repository base row first
(`Neo4j.RunSingle` over `repositoryBaseCypher` — a graph
error fails to the fixed 500, a no-row answer to the 404,
never a content fallback); coverage reads the wide
`RepositoryCoverage` aggregate and splits on
`writeCoverageVerdict`; the summary reads the content read
model first (scope id, workload names, platform count,
dependency count over `resolved_relationships` JOIN
`relationship_generations` on the active generation) and
the graph summary runs the narrow repo-anchored reads (file
count, story string rows at the 500+1 limit, dependency
count); the semantic overview reads `ListRepoEntities` and
`ListRepoFiles` with the 5000+1 sentinel each and shares
that one bounded file list with every downstream consumer;
infrastructure, deployment artifacts (candidate budget
12000, 50/repo floor, related-file window 5000),
narrative hydration, and relationships each degrade with
their named reason; deployment evidence reads the content
read model first (a read-model error fails to the fixed
500) then the two bounded graph directions; CI/CD evidence
joins file-derived static workflows with the live run
correlations (fact_kind
`reducer_ci_cd_run_correlation`, 20+1 page); target
documentation (`DocumentationFindings` with the
target-facts/source-only/page-state sub-reads) and target
support (`ServiceStoryTargetSupportEvidence`) each fail to
their fixed 500. NO `RepositoryContextCoverage` narrow port
and no manifest legs exist on this path. Readiness
therefore splits `needsDB=true`: the mux's DB is the probed
repositories reader pool, so an unready graph OR an unready
reader answers the local 503, never the relay
(`TestRepositoriesL6ReadinessGates`, every flipped spelling
including v1; the trailing-slash twin rides its explicit
registration to the library's 404, exactly as core answers
it today). No boot change: the L0 graph wiring and the
reader pool already feed `buildRepositoriesMuxForFlag`
(`cmd/eshu-api/repositories_boot.go`). The catalog row flips
independently behind `ESHU_API_CATALOG_COMPUTE` (#198,
`docs/internal/decisions/catalog-census.md` Option 1A). A forced nil-Graph
mux panics inside
the pin (no `recover()` in the lane) — unreachable in
production, where `graphReady` is set only over an opened
graph source and the seam 503s first; recorded here, no
code change.

- Zero-core: `RouteClaim{shared-key}` for
  (`Server.serveRepositoriesStoryLocal`) with
  `AssertNoCorePath` (the static walk, in
  `api/repositories_story_zero_test.go` per the L1–L5
  convention), plus the runtime proof (flag ON: zero core
  hits, zero `http.DefaultTransport` calls, non-vacuous
  served bytes — identity, read-model summary, every panel
  — with the `graphread.impact_graph_query` neo4j span on
  the serve; unready answers the local 503 before the
  library is touched; foreign classes relay explicitly,
  junk/none take the standing 401 with zero core contact).
  `GovernanceAudit` stays nil in the repositories boot, so
  the local lane appends no read-authz audit rows. The deny
  branch answers with the story's own authorizer and deny
  text (`authorizeStorySharedKey`,
  `storyFamilyDenyMessage`), byte-compared against the D4
  pair in `TestRepositoriesStoryDenyParity` (equal today;
  any divergence fails the lane).
- Differential parity vs flag-OFF forward (status, headers,
  error shape, denial, v1 alias, trailing-slash twins):
  ON vs the standalone seeded mux, and OFF-forward vs ON
  through a core origin running the same mux with per-leg
  forward counting, so a stuck-ON switch cannot pass.
  Corpus (over the L6 story seed — warm read-model world
  plus file, entity, documentation, support, and
  run-correlation rows): the default and envelope shapes,
  the `evidence_detail` vocabulary (full, handles, invalid
  400), the selector reads (unknown 404, unknown-canonical
  404, ambiguous 409, catalog-hit through `payments`,
  graph-selector through `billing-svc`), the empty worlds
  (notselected, retired), Accepts, trailing-slash twins, v1
  aliases, and the flipped-subtree garbage
  byte-identical 404==404 on all three legs. Indexed and
  seed-fixed times compare exactly with no clock
  normalization. The degradation matrix runs the same three
  legs over failure-injected seeds in
  `TestRepositoriesStoryDegradationParity`: every serving
  sub-read failing independently answers its exact
  degraded vocabulary (or its fixed fatal shape) with
  partial payload bytes ON vs standalone vs OFF-forward —
  coverage content-error 200 with the fixed last_error,
  coverage verdict 504/503 shapes, graph-summary 500/504,
  semantic/narrative/deployment-evidence/CI-CD/docs/support
  fixed 500s, infrastructure/relationships/artifacts
  degraded 200s, cold-read-model graph fallbacks, and the
  deployment-evidence read-model-empty world serving its
  graph directions (repo-billing). Dead-DB 500s at the
  first fatal PG touchpoint per selector class (semantic
  overview for canonical, selector lookup for
  non-canonical, 404 for unknown-canonical), the 499
  client-cancel mapping, and failure-injection attribution
  proving each fatal stage answers its own fixed message
  with no backend text in any body, including the
  reason-bearing 200s.
- Truncation boundaries, pinned in parity on all three
  legs: the 500-row story string window (501 workload
  names cap with `story_rows_truncated`),
  5,001-entity/file sentinels vs exactly-5,000 complete,
  the 5,000 infrastructure-entity window
  (`infrastructure_truncated`), the 12,000 candidate
  budget bite (15,001 content-less candidates hydrate
  12,150 and leave 2,850 unhydrated with
  `deployment_artifacts_candidates_budget_reached`), and
  the related-list 5,000 window
  (`deployment_artifacts_related_file_list_truncated_at_5000`).
  Exact-threshold behavior is covered implicitly by pin
  parity.
- Hermetic graph+PG dispatch: the fakes answer every
  statement the flipped serve issues — 24 PG + 3 graph on
  the canonical serve (coverage, scope lookup, workload
  names, platform count, dependency count, entities,
  files, type-filtered entities, window, non-blank check,
  hydration, deployment-evidence read model, run
  correlations, findings, target facts, source-only
  counts, support links, incident routing, jira links, plus
  the base row, dependencies, and related sources) with
  real rows, pinned per statement delta on the serve
  itself: 308 PG + 69 graph in total across the corpus.
  Any unknown shape fails closed in both fakes and would
  500 (fatal legs) or add an unexpected partial reason
  (degrading legs) on both parity legs. The story string
  rows, truncation cap, budget, and infra worlds extend
  the corpus with their own totals.
- `d4SlashSkip` picker discipline: the story route is not
  in the D4 picker and gains no `repositoriesWaveTerminal`
  case — it flips behind its own story gate — so no skip
  entry changes. Validated by exact + slash + v1 alias +
  garbage subpaths, and the L0/L1/L2/L3/L4/L5 suites stay
  green unchanged in shape.
- Read-only statelessness audit: the flipped path performs
  no writes, claims, or audit appends —
  `serveRepositoriesStoryLocalAs` only reads, the pin's 15
  re-declared read methods (`Run`, `RunSingle`,
  `MatchRepositories`, `RepositoryCoverage`,
  `ListRepoEntities`, `ListRepoFiles`,
  `ListRepoEntitiesByTypes`, `GetFileContent`,
  `GetFileContents`, `NonBlankRepoFilePaths`,
  `ListCICDRunCorrelations`,
  `RepositoryReadModelSummary`,
  `ServiceStoryTargetSupportEvidence`,
  `DocumentationFindings`,
  `RepositoryDeploymentEvidence`) carry no `INSERT`/
  `UPDATE`/`DELETE`/`CREATE`/`MERGE`/`Exec` surface
  (audited across the 15 pin files, including the
  documentation target-facts/source-only/page-state and
  support routing/jira-link sub-reads — the only match is
  a comment), the boot probe is read-only, and the hermetic
  PG fake fails closed on any write. Grants: L6 adds
  `resolved_relationships` (all 12 migration-010 columns
  — the deployment-evidence CTE selects `r.*`) and
  `relationship_generations` (`generation_id`, `scope`,
  `status`); every other story leg rides already-granted
  columns (`fact_records` / `ingestion_scopes` /
  `scope_generations` for the run correlations, summary,
  documentation, and support reads; `content_files` /
  `content_entities` for the semantic, file, hydration,
  and artifact reads), digest-pinned with the 28 story
  census sources and dispatch files in
  `grants_pin_test.go` (28 new pins, 75 total). The full
  per-statement census settled the ruling's Unverified (1):
  the documentation target-facts/source-only/page-state
  and artifact-loader sub-reads add columns only within
  granted tables — no third table, so no STOP. A role
  holding only the extended set probes compatible.
- Pool/routing: L6 joins no new pool term — the
  repositories reader pool already joined at L0 (now the
  eleventh term per the append-only correction above,
  unchanged by L6) — and claims no read replica; every PG
  leg reads the probed primary-pinned pool.
- Rollback: flag OFF is byte-for-byte today's forward,
  pinned by the OFF leg of the dual differential (per-leg
  forward counting) and the unchanged OFF vehicle test.
  The trail after L6: list + freshness + branches +
  by-language + language-inventory + tree + content +
  coverage + stats + context + story local; the family is
  complete.
- Bench (`api/repositories_story_bench_test.go`, 2000
  iterations, dest-side only): local ~6.6 us/op vs relay
  ~46.0 us/op — local runs below the relay bound;
  absolute numbers ride the escrowed live proof. See
  `docs/internal/w5-latency.md`.
- The ruling's Unverified (2) settles in-lane: the story vs
  D4 deny texts are byte-equal today
  (`TestRepositoriesStoryDenyParity` fails on divergence),
  and `WriteGraphReadError`'s mapping answers the retryable
  503 with Retry-After (reader fence), the 503
  backend-unavailable (unavailable verdict), and the 504
  (deadline verdict), else false — proven through the real
  pin code by the verdict rows (coverage 503/504, summary
  504 via the QueryRunner classification).

## Re-census at coreserve v0.8.1 (parent 6c4ebd579a0a)

Taken against parent `v0.0.0-20261203190035-6c4ebd579a0a`
(`go/coreserve` v0.8.1, tag on eshu-hq/eshu 8de5177c20). Of the 75 pinned
sources exactly one moved:
`internal/storage/postgres/repository_freshness_sql.go`. The
freshness resolve no longer runs `backfill.LatestGenerationCTE`
over every scope. It builds `candidate_scopes` from two arms (the
exact canonical `git-repository-scope:<repo_id>` row, and scopes
without that prefix whose `scope_kind` is not
`vulnerability_intelligence`) and takes each candidate's newest
generation through a `LATERAL` lookup. It reads
`ingestion_scopes` (`scope_id`, `active_generation_id`,
`scope_kind`), `scope_generations` (`scope_id`, `generation_id`,
`ingested_at`), and the same `fact_records` columns as before. All
of them were already granted, so `grants.go` gains no row; only
the digest and the two version constants move.

Behaviour change with the flag on: freshness ignores branch-pinned
`@<ref>` scopes and `vulnerability_intelligence` scopes when it
resolves a repository. A repository with only branch-pinned scopes
and no canonical scope row now resolves to no row. Core at the same
parent answers the same way, so local and relay stay equal when
both run this parent.

The sources the L6 story flip pins on top of these are byte-identical
at the new parent.

### Freshness resolve measurement (2026-12-04)

Stop threshold: new p95 at most old p95 x 1.2, and no new sequential
scan on `scope_generations` or `fact_records`. Old is the v0.8.0
statement, new is the v0.8.1 statement, both as prepared statements.

Live, read-only, on the consumer's QA store (PostgreSQL 18.6, `jit`
on at its default threshold, about 38.3M facts, 14,979 generations;
818 git-repository scopes, 17,902 `vulnerability_intelligence`, 77
others). Ten timed runs after two warm-up runs, median / max in ms,
taken while an index build was running:

| Case | Old | New | Shared buffers old / new |
|---|---|---|---|
| one canonical repository | 389.6 / 410.9 | 10.5 / 11.1 | 110,238 / 5,697 |
| unknown repository | 385.7 / 442.6 | 9.5 / 10.1 | 110,238 / 5,675 |

New passes: it did not JIT, and both versions sequentially scan only
`ingestion_scopes`.

Ten runs give no stable p95, so the live verdict uses the maximum as
the bound: new/old is 0.03 for the canonical repository and 0.02 for
the unknown one.

Seeded stores (PostgreSQL 18.7, server defaults, 18,796 scopes, 40 runs
each, on a shared host) do not all pass. Cells are old / new p95 in ms
(ratio); bold is over 1.2. A ratio shown as 1.20 is under the limit.
The scan clause passes in every cell: no plan of either statement scans
`scope_generations` or `fact_records` sequentially. The new statement
scans `ingestion_scopes` sequentially everywhere, the old one only at 8M.

| Case | QA mix, 2M facts | QA mix, 8M facts | No vuln scopes, 2M | No vuln scopes, 8M |
|---|---|---|---|---|
| canonical | 7.00 / 8.38 (1.20) | 16.25 / 16.76 (1.03) | 4.44 / 10.47 (**2.36**) | 17.35 / 54.67 (**3.15**) |
| non-prefixed only | 6.86 / 8.47 (**1.23**) | 16.28 / 16.94 (1.04) | 4.68 / 10.47 (**2.24**) | 17.43 / 51.78 (**2.97**) |
| unknown id | 5.69 / 5.64 (0.99) | 16.27 / 16.50 (1.01) | 3.31 / 3.43 (1.03) | 16.73 / 50.92 (**3.04**) |
| many generations | 5.96 / 7.89 (**1.32**) | 16.60 / 16.67 (1.00) | 4.26 / 10.64 (**2.50**) | 17.63 / 52.35 (**2.97**) |
| newer branch scope | 5.87 / 7.89 (**1.34**) | 16.31 / 16.65 (1.02) | 4.24 / 10.65 (**2.51**) | 17.40 / 51.06 (**2.94**) |
| branch scope only | 5.96 / 7.25 (**1.22**) | 16.31 / 16.57 (1.02) | 4.41 / 10.34 (**2.34**) | 16.33 / 48.66 (**2.98**) |

The misses come from the second candidate arm. It reads all of
`ingestion_scopes` (the QA-mix 2M misses), and it has no bound (the
stores with no vulnerability scopes).
Its `CASE` predicate is also badly estimated, which can trigger JIT.
The follow-up is upstream (eshu-hq/eshu#12137). A consumer whose store
has many non-prefixed, non-vulnerability scopes should measure before
enabling the repositories flag.

## Re-census at coreserve v0.8.2 (parent 96d23482bb2d)

Taken against parent `v0.0.0-20261204204624-96d23482bb2d`
(`go/coreserve` v0.8.2, tag on eshu-hq/eshu d798d26acc). All 75 digest-pinned
sources in `internal/repositoriesread/grants_pin_test.go` are
byte-identical, so `grants.go` is unchanged and only the two version
constants move. The freshness resolve SQL in
`repository_freshness_sql.go` is the same as at v0.8.1.

## Re-census at coreserve v0.9.14 (parent 5bbb7e7a89bd)

`go/coreserve v0.9.14` (tag `9cca049a9c6d`, parent `5bbb7e7a89bd`)
changes two repositories reads. `eshu-hq/eshu-api#841` pinned the module
and granted the coverage rollup; `eshu-hq/eshu#12426` adds the live
enrichment row.

**Coverage rollup** (`#12420`, migration 473). `RepositoryCoverage` first
does an O(1) primary-key read of `repository_content_coverage_summaries`.
On a miss it falls back to one collapsed `content_files` pass
(`... AS file_count, max(indexed_at) AS indexed_at ... GROUP BY language`)
plus the existing `content_entities` pass, which takes the story from four
statements to three. The lane gains:

```sql
GRANT SELECT (entity_count, entity_indexed_at, entity_types, file_count,
  file_indexed_at, languages, repo_id)
  ON TABLE public.repository_content_coverage_summaries TO eshu_api_repositories_read;
```

The rollup's best-effort write-through
(`INSERT ... ON CONFLICT (repo_id) DO NOTHING`) runs only when a
`WithCoverageSummaryWriter` executor is attached. Upstream attaches one
only in `cmd/eshu-local-api`, and the coreserve mux never does, so the
lane stays SELECT-only and `updated_at` is never read.

**Live enrichment** (`#12427`). `GET /api/v0/repositories/{repo_id}/deployed-infrastructure`
(`trace_repo_to_infrastructure`) attaches `live_kubernetes`. The lane gains
the 20-column `kubernetes_live_objects_current` row (see
`docs/internal/decisions/kubernetes-census.md`).

**Retirement writer.** Core's `repository_retirements` manifest grows from
106 to 108 rows: `SELECT (repo_id)` and `DELETE` on
`repository_content_coverage_summaries`, so the purge clears the rollup.
That makes 42 DELETE tables
(`cmd/eshu-api/admin_mut_repository_retirements_guard_test.go`).

**Proofs.**

- `TestRepositoriesReaderLive` is green at the pin.
- `TestImpactCombinedLive/v0914_live_kubernetes_enrichment` shows `attached` on
  deployed-infrastructure.
- `api/repositories_*` fakes and tests are re-pinned to the three-statement
  shape: one story dispatch issues 23 PostgreSQL statements (was 24), and
  the story corpus issues 295 (was 308), with graph counts unchanged.
