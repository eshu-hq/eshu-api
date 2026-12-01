# Supply-chain read census (epic #69, P0)

P0 record for the 17 supply-chain read GETs and the one POST in the
`supply-chain` section of eshu-hq/eshu-api#69, taken against
`origin/main` 2172137. At that pin every operation still forwarded
to the core origin (`api/d6_wave.go` -> `api/d6_terminate.go` ->
`forwardToCore`, `api/dispatch.go:252`); forwarding behind the local
gate is not compute ownership (ADR-0002 section 1). The D6 parity
tests at the pin proved forward fidelity only, with no
zero-core-call proof for any of these routes; the L-SCAN pilot
below leaves the other 16 rows on that forward and adds the first
zero-core-call proof for the scanner-contract route.

## Classification

| Issue | Operation | Store class | Semantics |
|---|---|---|---|
| #295 | GET advisories | PostgreSQL (`advisory.CatalogStore`) | read |
| #296 | GET advisories/evidence | PostgreSQL (`advisory.EvidenceStore`, impact-finding anchors) | read |
| #297 | GET container-images/identities | PostgreSQL (`ContainerImageIdentityStore`) | read |
| #298 | GET container-images/identities/count | PostgreSQL (`ContainerImageIdentityAggregateStore`) | read |
| #299 | GET container-images/identities/inventory | PostgreSQL (`ContainerImageIdentityAggregateStore`) | read |
| #300 | GET impact/explain | PostgreSQL (`impact.ExplanationStore`, `impact.ReadinessStore`) | read |
| #301 | GET impact/findings | PostgreSQL (`impact.FindingStore`) | read |
| #302 | GET impact/findings/count | PostgreSQL (`impact.AggregateStore`) | read |
| #303 | GET impact/inventory | PostgreSQL (`impact.GroupedInventoryStore`) | read |
| #304 | GET sbom-attestations/attachments | PostgreSQL (`SBOMAttestationAttachmentStore`) | read |
| #305 | GET sbom-attestations/attachments/count | PostgreSQL (`SBOMAttestationAttachmentAggregateStore`) | read |
| #306 | GET sbom-attestations/attachments/inventory | PostgreSQL (`SBOMAttestationAttachmentAggregateStore`) | read |
| #307 | GET security-alerts/reconciliations | PostgreSQL (alerts list store) | read |
| #308 | GET security-alerts/reconciliations/count | PostgreSQL (alerts aggregate store) | read |
| #309 | GET security-alerts/reconciliations/inventory | PostgreSQL (alerts aggregate store) | read |
| #310 | GET vulnerabilities/{advisory_id} | PostgreSQL (`advisory.EvidenceStore`) | read |
| #311 | GET vulnerability-scanner/contract | none — static payload, no store port | read |
| #443 | POST impact/suppressions | PostgreSQL primary (`VulnerabilitySuppressionMutationStore`) | **mutation (P6)** |

Auth classes (all 17 reads, current D6 record): shared-key
(AllScopes) terminates on the native lane; scoped token, OIDC
bearer, and browser-session cookie callers relay explicitly and are
core-judged; credential-less and junk-cookie callers get the dest
401 with zero core contact. Local compute must preserve the full
matrix, including denial behavior, per ADR-0002 P5.

Consistency: all 17 reads are read-replica eligible under
ADR-0002 section 3 (eventual reads over reducer-materialized facts,
no read-your-writes need). #443 is a primary-writer mutation and is
never replica-eligible; its arbiter P6 ruling is recorded on the
issue.

## Vehicle

ADR-0002 section 2: one extracted implementation, no fork. The
pinned `github.com/eshu-hq/eshu/go/coreserve` library
(`NewCoreServeMux` over `CoreServeDeps`) already serves these
handlers from stores; `apilib` v0.5.0 carries no supply-chain
surface. The dest shape follows the auth-G6 and delta-union
precedents: a seam in `api/`, a flag-gated boot in `cmd/eshu-api`,
and a least-privilege reader pool. Flag OFF keeps today's forward
byte-for-byte (the rollback inverse); flag ON without its pool
leaves the lane unmounted, never the relay — with an empty key
callers get the gate's standing 401 before any terminal runs, so
the unconfigured local 503 is a defense-in-depth terminal state
pinned by unit test, not a production path.

Leaf train (shared-handler evidence): L-SCAN #311 pilot, then
L-ADV (#295/#296/#310), L-CIMG (#297-#299), L-IMPACT (#300-#303),
L-SBOM (#304-#306), L-SECALERT (#307-#309) serialized on the shared
files, L-SUPPRESS #443 last under P6 proof.

Reader-role grant rows are added per leaf below as each leaf's
store SQL is opened; no grant is widened ahead of its leaf.

## Pilot outcome: L-SCAN #311

Settled empirically against coreserve v0.4.1 before wiring: the
scanner-contract handler is static, and
`CoreServeDeps{APIKey, AuthEnforcementConfigured}` with DB nil and
no resolvers answers the route correctly in-process (200 shared
key, 401 credential-less/wrong, 400 on an invalid `?route=`), so
this leaf opens no reader pool and adds no grant row. Empty deps
answer anonymously (library dev mode), so the boot attaches a mux
only with an enforcement source (shared key or scoped-token file);
ON without one stays unmounted — with an empty key callers get
the gate's standing 401 before any terminal runs, so the
unconfigured local 503 is a defense-in-depth terminal state
pinned by unit test, not a production path.

Landed behind `ESHU_API_SUPPLY_CHAIN_COMPUTE`: seam
`api/supplychain_compute.go` (terminal swap behind the untouched
D6 gate via `d6WaveTerminal`), boot
`cmd/eshu-api/supplychain_boot.go` (`BuildScopedTokenAuth` +
`GovernanceStatusConfigFromEnv` + `NewCoreServeMux`, DB/Graph
nil; the mux getenv is the two-gate filter the L-ADV block below
records). Flag OFF is byte-for-byte the D6 forward; flag ON
serves the shared-key class locally with zero core-origin calls
for the request. The static RouteClaim
(`api/supplychain_compute_test.go`) certifies the flag-ON local
sub-closure only; the runtime proofs through `Handler()`
(`api/supplychain_compute_test.go` and
`api/supplychain_parity_test.go`, including the v1 alias
spellings and the trailing-slash 404, identical on both paths)
bind pattern → registration → flag, and the rest of the claim
rests on the handler being static. The lane still requires a
configured core origin to serve (`s.core==nil` answers the local
503, like the sibling lanes): zero core-origin calls for the
request, not core-independence. Foreign classes keep the D6
relay. The seam is family-shaped
(`WithSupplyChainLibrary`, one mux) so L-ADV through L-SECALERT
extend it with their reader pools; only #311 is wired here.

## Leaf outcome: L-ADV (#295/#296/#310)

Behind the same flag, the three advisory reads now serve the
shared-key class locally: the one library mux builds over the
supply-chain reader pool (`internal/supplyread`, boot
`cmd/eshu-api/supplychain_reader_boot.go`) — `NewCoreServeMux`
builds `advisory.CatalogStore` and `advisory.EvidenceStore` from
`CoreServeDeps.DB`, verified in the pinned module source. #310's
handler reads through `EvidenceStore` alone (the opened handler
settles it; the classification table above records that). The
`impact` anchors the evidence read derives for repository,
service, and workload scopes are `fact_records` rows of
fact_kind `reducer_supply_chain_impact_finding` inside the
evidence SQL itself — or, with the winners gate on, the
per-support rows of the same findings — so no further table
joins. A non-canonical `repository_id` selector additionally
resolves through the library's content catalog read over
`ingestion_scopes`; a selector only the graph could resolve
404s on this lane (the mux carries no graph), the one disclosed
selector divergence. Concretely: a `remote_url` selector is
graph-only — the catalog read (`MatchRepositories`) never
matches on `payload->>'remote_url'`, so on core it falls through
to the graph lookup on `r.remote_url`, and on this lane it 404s.
The same scoping bounds the ambiguity divergence: ambiguity the
catalog read itself finds still answers the structured 409 on
this lane, and only ambiguity the graph fallback alone would
find degrades from that 409 to the 404.

Settled empirically against coreserve v0.4.1 before wiring (the
pinned execution files are byte-identical at the current
coreserve v0.5.0 pin — see the digest pin below — so the
settlement carries): a DB-nil mux answers all three advisory
routes with the library's own store-down 500 (`advisory catalog
read failed` and siblings),
not the sibling lanes' not-configured 503, because the serve
wiring always installs a value store over the (nil) reader. So
the seam splits the four wired routes by store need over ONE mux:
the boot builds it with `DB` = the probed reader pool when one is
ready, nil otherwise, and reports it via
`WithSupplyChainStoreReady`. Flag ON with no DSN (or a failed
probe): scanner-contract 200 local, the three advisory routes
answer the dest local 503 before the library is touched. Flag ON
with the reader: all four local. Flag OFF: byte-for-byte forwards,
unchanged. That no-store boot-time split is the whole of the
never-the-500 claim: a census grant revoked after a ready boot
answers the library's own store-down 500 at request time, exactly
as core answers it (pinned by the live grant-revoked leg). The
mux `Getenv` is a filtered getenv forwarding exactly the
operator's two read-model gates from dest's own environment —
`ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` and
`ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`, blank for every other
key (arbiter A1) — so dest mirrors core-as-configured on both
read models, and core and dest are set alike during cutover.
With the winners gate on, anchored evidence reads
`supply_chain_impact_finding_supports` under its readiness
predicate, granted and probed below; the canonical-winners
table that gate also drives on the impact routes is never
granted here, as no route this seam wires reads it.

Reader role (suggested `eshu_api_supply_chain_read`): one
lazily connecting, primary-pinned pool shared by the later
leaves (`ESHU_API_SUPPLY_CHAIN_READ_DSN`,
`ESHU_API_SUPPLY_CHAIN_READ_MAX_CONNS` default 2 per replica,
jointly budgeted on the primary line with the auth, admin-write,
delta-union reader, and collector-failure reader pools — share 33 per
replica, and at full sibling defaults those five consumers demand
26 + 4 + 3 + 2 + 2 = 37, so enablement at full sibling defaults
requires reducing a sibling primary-line pool first or the boot
refuses). The reads are
read-replica eligible (classification above), but every sibling
reader lane pins the primary at this pin and the pinned opener
refuses a standby at connect, so this lane pins too; replica
routing is a later routing change, not a grant change. Grant
census from the opened SQL at parent
`v0.0.0-20261201104524-9673ef548772` (digest-pinned in
`internal/supplyread/grants_pin_test.go`); render every row
through `coreserve.AdminMutationGrant.Statement` to the role:

| Object | Privilege | Columns |
|---|---|---|
| schema `public` | USAGE | — |
| `fact_records` | SELECT | fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence |
| `ingestion_scopes` | SELECT | active_generation_id, payload, scope_id, scope_kind |
| `scope_generations` | SELECT | generation_id, scope_id, status |
| `advisory_catalog_rollup` | SELECT | advisory_key, cve_id, cvss_score, ecosystems, ghsa_id, kev, package_ids, published_at, severity_label, sources |
| `advisory_catalog_rollup_packages` | SELECT | advisory_key, token_lower |
| `advisory_catalog_rollup_state` | SELECT | backfill_complete, contract_version, singleton |
| `supply_chain_impact_finding_supports` | SELECT | fact_id, generation_id, payload, repository_id, scope_id |
| `supply_chain_impact_finding_supports_backfill` | SELECT | completed_at, contract_version, marker_name |
| `supply_chain_impact_finding_supports_dirty` | SELECT | scope_id |
| `eshu_schema_migrations` | SELECT | checksum_sha256, path, variant (the schema probe's own rows, `coreserve.AdminMutationSchemaProbeGrants`; future-proofing only — nothing on this lane reads it) |

coreserve v0.5.0 exports no advisory grants/probe surface: the
manifest is dest-authored in core's grant vocabulary
(`internal/supplyread.Grants`), and the boot probe is dest-owned
(`internal/supplyread.Probe`, compatible/incompatible/absent)
because the pinned `ProbeAdminMutationSchema` refuses every one
of these columns as unshaped input before any SQL — its
expected-shape catalog covers only the admin-mutation and
collector-failure manifests. Pool telemetry (the
`eshu_api_db_pool_*` gauges and connect-failure rows under
`supply_chain_read`) and the library `Instruments` ride the boot
telemetry the way the collector-failure reader lane wires them,
so the library's store-query spans emit (ADR-0002 section 1).
Proofs: the seam matrix and RouteClaims
(`api/supplychain_advisory_compute_test.go`), hermetic
differential parity vs the standalone library and vs the core
forward (`api/supplychain_advisory_parity_test.go`), the live
least-privilege differential over both catalog read routes, all
three plan-cache modes, and all four rollup/winners gate
combinations with cross-gate inequality assertions over a
support-only anchor and a rollup-only catalog row (so a gate
stuck on or off fails the proof), plus the winners-not-ready,
least-privilege, negative-grant, shadow-jsonb-domain probe,
grant-revoked-after-boot, store-down, and OFF-rollback legs
(`cmd/eshu-api/supplychain_advisory_live_test.go`, live-postgres
lane), and the dest-side overhead benches
(`api/supplychain_advisory_bench_test.go`; store latency excluded
by construction).

## Leaf in flight: L-CIMG (#297/#298/#299)

L-ADV landed in PR #637 (merged, dark). L-CIMG extends the same
seam and reader pool with the container-image identity reads over
`ContainerImageIdentityStore` and
`ContainerImageIdentityAggregateStore` (core module
`internal/query/supply/chain/` container-image handlers and
stores). Grant rows are derived from the opened store SQL in this
leaf, extending the existing `eshu_api_supply_chain_read` role; no
grant is widened ahead of the SQL that needs it.
