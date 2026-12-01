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
the seam splits the seven wired routes by store need over ONE mux
(one static scanner-contract route plus six store-backed routes:
the three advisory reads and, since L-CIMG below, the three
container-image identity reads):
the boot builds it with `DB` = the probed reader pool when one is
ready, nil otherwise, and reports it via
`WithSupplyChainStoreReady`. Flag ON with no DSN (or a failed
probe): scanner-contract 200 local, the six store-backed routes
answer the dest local 503 before the library is touched. Flag ON
with the reader: all seven local. Flag OFF: byte-for-byte forwards,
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

## Leaf outcome: L-CIMG (#297/#298/#299)

Behind the same flag and store-ready gate, the three
container-image identity reads now serve the shared-key class
locally through the same library mux: `NewCoreServeMux` builds
`ContainerImageIdentityStore` and
`ContainerImageIdentityAggregateStore` from the same reader pool
(verified in the pinned module: `newCoreSupplyChainHandler` in
`serve_adapters_data.go`). No new pool, flag, or budget term.

Store class: PostgreSQL. All three stores read only the view
`container_image_identity_current_supports`
(`container_image_identity_v3_sql.go`), defined by migration 092a
`WITH (security_invoker = true)` over two arms — the active-set
arm over `container_image_identity_supports` and the legacy-fact
arm over `fact_records` — joined through
`container_image_identity_scope_state`, `ingestion_scopes`, and
`scope_generations`. Settled empirically on PG18: a
security-invoker view needs SELECT on the view's own columns AND
on every underlying column its definition touches (either alone
denies). The boot probe therefore admits exactly one non-table
census object — that named view, relkind `v`, only with
`security_invoker=true` in its reloptions, so a security-definer
redefinition probes non-compatible instead of silently widening
the role past the census (`internal/supplyread/probe.go`). The
probe's shape branches are name-exclusive: the named object can
only pass as that invoker view (never as a same-named plain or
partitioned table), and every other census name can only pass
as a table. The
#297 handler additionally runs the collector-readiness probe on
an empty page (`collector_instances`) and resolves
`source_repository_id` through the same content catalog read
L-ADV grants; the graph-only selector divergence recorded for
L-ADV applies identically to that selector here (the mux carries
no graph).

Read-model gates: traced, none reach these handlers. The serve
wiring reads exactly the two already-mirrored gates for this
family (`serve_router.go`: the winners flag into
`newCoreSupplyChainHandler`, the rollup flag onto the catalog
store); the container stores are constructed unconditionally
from the reader, and no `Getenv`/`os.Getenv` reaches the three
handlers, their stores, the V3 SQL, the readiness probe, or the
selector at the pin (digest-pinned in
`internal/supplyread/grants_pin_test.go`). The two-gate filter is
unchanged.

New grant rows on the same `eshu_api_supply_chain_read` role
(render through `coreserve.AdminMutationGrant.Statement`):

| Object | Privilege | Columns |
|---|---|---|
| `collector_instances` | SELECT | collector_kind, deactivated_at, enabled |
| `container_image_identity_current_supports` (view) | SELECT | activation_epoch, base_image_for_repository_ids, build_provenance_repository_ids, canonical_id, canonical_writes, cause, collector_kind, digest, evidence_fact_ids, fencing_token, generation_id, identity_id, identity_strength, image_ref, ingested_at, missing_evidence, observed_at, outcome, published_claim_epoch, reason, repository_id, scope_id, service_ids, set_id, source_confidence, source_fact_key, source_layers, source_repository_ids, source_revision, source_revision_provenance, source_system, support_id, workload_ids |
| `container_image_identity_scope_state` | SELECT | activation_epoch, active_generation_id, active_set_id, cause, collector_kind, fencing_token, ingested_at, observed_at, published_claim_epoch, scope_id, source_confidence, source_fact_key, source_system |
| `container_image_identity_supports` | SELECT | base_image_for_repository_ids, build_provenance_repository_ids, canonical_writes, digest, evidence_fact_ids, identity_strength, image_ref, missing_evidence, outcome, reason, repository_id, service_ids, set_id, source_layers, source_repository_ids, source_revision, source_revision_provenance, support_id, workload_ids |
| `fact_records` (extends L-ADV) | SELECT | adds collector_kind, fencing_token, ingested_at, source_fact_key, source_system |

`container_image_identity_support_sets` is never granted: the
view joins supports to scope state on `active_set_id` without
reading the sets table.

Deployment order (union-probe consequence): the boot probe
judges the union census of every landed leaf against the one
shared role, so **grant first, deploy second**. Upgrading the
binary before re-granting the role with this leaf's new rows
probes non-compatible and leaves *all* store-backed supply
routes — the L-ADV advisory reads included, not only the three
container-image routes — on the local 503 (the static scanner
route still serves) until the role is re-granted and the
process restarted. The probe is at-least: it proves the role
holds every census grant, so excess grants boot `compatible`;
least-privilege exactness is the provisioning instruction, not
a probe verdict.

Proofs: the seam matrix and RouteClaims
(`api/supplychain_container_compute_test.go`), hermetic
differential parity vs the standalone library and vs the core
forward (`api/supplychain_container_parity_test.go`), the live
least-privilege differential in all three plan-cache modes with
a differentiating seed — a supports-arm digest folded across two
OCI repositories (list/count canonical vs per-repository
inventory), a legacy-fact-arm-only digest, a keyset page-two leg,
and an enabled `oci_registry` collector instance proving the
readiness-probe grant on the empty page — plus least-privilege
over the accumulated union, a revoke-one-column necessity
sweep over this leaf's 73 new census columns (each must
degrade the real serve path when revoked, so a consistently
widened census fails), negative-grant,
grant-revoked-after-boot (the advisory routes on the same role
keep serving), store-down, and OFF-rollback legs
(`cmd/eshu-api/supplychain_container_images_live_test.go`,
live-postgres lane), the seeded-violation legs executing the
probe's view exception against a real catalog (a
security-definer flip and a same-named table masquerade, in
their own scratch database), and the dest-side overhead benches
(`api/supplychain_container_bench_test.go`; store latency
excluded by construction). The L-ADV shadow-jsonb-domain leg now
files `absent` alongside the mis-shaped payload column, because
its fixture drops this leaf's census view to retype the column;
the boot still degrades to the local 503.

## Leaf in flight: L-IMPACT (#300/#301/#302/#303)

L-CIMG landed in PR #641 (merged, dark). L-IMPACT extends the
same seam and reader pool with the four impact reads over
`impact.FindingStore`, `impact.AggregateStore`,
`impact.GroupedInventoryStore`, `impact.ExplanationStore`, and
`impact.ReadinessStore`. These are the routes the winners
read-model gate was built for: grant rows (including any
canonical-winners surface these handlers actually reach, unlike
the evidence leg) are derived from the opened store SQL in this
leaf and recorded below.
