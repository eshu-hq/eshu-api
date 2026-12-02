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
coreserve v0.6.0 pin — see the digest pin below — so the
settlement carries): a DB-nil mux answers all three advisory
routes with the library's own store-down 500 (`advisory catalog
read failed` and siblings),
not the sibling lanes' not-configured 503, because the serve
wiring always installs a value store over the (nil) reader. So
the seam splits the seventeen wired routes by store need over ONE mux
(one static scanner-contract route plus sixteen store-backed routes:
the three advisory reads, since L-CIMG below the three
container-image identity reads, since L-IMPACT below the four
impact reads, since L-SBOM below the three SBOM-attestation
attachment reads, and since L-SECALERT below the three
security-alert reconciliation reads):
the boot builds it with `DB` = the probed reader pool when one is
ready, nil otherwise, and reports it via
`WithSupplyChainStoreReady`. Flag ON with no DSN (or a failed
probe): scanner-contract 200 local, the sixteen store-backed routes
answer the dest local 503 before the library is touched. Flag ON
with the reader: all seventeen local. Flag OFF: byte-for-byte forwards,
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
table that gate also drives on the impact routes was not
granted by this leaf, as no route it wired read it (L-IMPACT
below grants it, as its routes do).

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

coreserve v0.6.0 exports no advisory grants/probe surface: the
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

## Leaf outcome: L-IMPACT (#300/#301/#302/#303)

Behind the same flag and store-ready gate, the four impact reads
now serve the shared-key class locally through the same library
mux: `NewCoreServeMux` builds `impact.FindingStore` (findings
and, as a second value, explanations), `impact.AggregateStore`,
`impact.GroupedInventoryStore`, and `impact.ReadinessStore` from
the same reader pool (verified in the pinned module:
`newCoreSupplyChainHandler` in `serve_adapters_data.go`, gate
resolved in `serve_router.go`). Eleven wired routes total: one
static scanner-contract route plus ten store-backed routes (three
advisory, three container-image, four impact). No new pool, flag,
or budget term.

Gate verdict (the question this leaf had to settle):
`supply_chain_impact_canonical_winners` IS reachable through
these handlers with the winners gate on — the findings list
(`findings_queries.go`), the aggregates
(`aggregates_winners_queries.go`), and the grouped inventory
(`grouped_inventory_sql.go`) all read it, and the freshness and
aggregate guards probe
`supply_chain_impact_winners_materialization` — so both are
granted below, unlike the evidence leg where the arbiter forbade
the winners table because no wired route read it. Per
`read_route.go` `routeFor`, the census is the union over both
gate states: gate off reads the legacy fact CTEs; gate on reads
winners (unscoped comprehensive), winners plus the per-support
supplement (unscoped precise, the default profile), or the
per-support table outright (granted calls, image-reference
calls, and every accepted explain). The grouped store refuses
gate-off calls outright (`ErrGroupedInventoryReadModelUnavailable`),
so grouped dimensions answer the library's 503 with the gate
off on both sides. The rollup gate reaches no impact handler
(traced at the pin; the cross-gate proof asserts impact answers
do not move across it). Supports and winners not-ready shapes
are the library's own 503 envelopes (dirty supports fence,
absent watermark), byte-identical on dest.

Two graph divergences ride this leaf, disclosed as the L-ADV
selector one was. The mux carries no graph, so a findings or
explain page carrying a subject digest reaches the
kubernetes runtime probe, which answers its graph-unavailable
retryable 503 here where core-with-graph promotes the tier and
answers 200; digest-free pages never plan that probe. The
runtime-environment evidence read behind it is unreachable for
the same reason (its candidates need the digests that abort at
the graph probe first), and the kubernetes workload store
behind the graph candidates never executes, so neither widens
the census. The cloud owner-ledger probe runs before the graph
probe and is Postgres-backed, so `graph_node_owner` is granted.
The `repository_id` selector keeps the L-ADV graph-only 404
divergence identically.

New and widened grant rows on the same
`eshu_api_supply_chain_read` role (render through
`coreserve.AdminMutationGrant.Statement`; exact column lists are
the manifest in `internal/supplyread/grants.go`, digest-pinned
and render-pinned by its tests). Gate reachability is per the
route function above; "both" rows ride statements that run at
either gate (the legacy canonical-facts CTEs, the explain
canonical reads, the readiness snapshot and its scanner
authorization, the runtime-filter/runtime-context legs, and the
cloud probe):

| Object | Gate | New columns |
|---|---|---|
| schema `eshu_security` | both | USAGE |
| `eshu_security.role_policy_state` | both | active, database_identity, database_oid, policy_revision, singleton |
| `supply_chain_impact_canonical_winners` | on | advisory_id, canonical_key, cve_id, detection_profile, ecosystem, finding_id, image_ref, impact_status, match_reason, observed_version, package_id, payload, priority_bucket, priority_score, repository_id, severity_bucket, source_confidence, subject_digest, suppression_expires_at, suppression_state, winner_fact_id, winner_scope_id |
| `supply_chain_impact_winners_materialization` | on | materialized_at |
| `supply_chain_impact_finding_supports` (widens L-ADV) | on | every column (25): the grant-arm and image CTEs select `*` |
| `ingestion_scopes` (widens) | both | adds source_key, status |
| `collector_instances` (widens) | both | adds claims_enabled, configuration, instance_id |
| `graph_node_owner` | both | uid, winning_row |
| `package_manifest_consumption_keys` + `package_registry_identity_keys` | both | all 6 columns each |
| `package_manifest_consumption_key_backfill_markers` / `..._dirty_scopes` | both | marker_name / scope_id (the readiness predicate pair, the supports-marker shape) |
| `vulnerability_source_states` + `vulnerability_source_state_packages` | both | all 15 / all 4 columns |
| `workflow_runs` | both | requested_collector, requested_scope_set, updated_at |
| `tenants`, `workspaces`, `tenant_scope_grants` | both | predicate columns of the caller-visibility and scanner-authorization joins |
| scanner authority surface (16 tables: `scanner_authority_epochs`, `scanner_image_result_*`, `scanner_image_scan_*`, `scanner_image_target*`, `scanner_running_image_*`, `scanner_static_impact_*`) | both | the columns the surviving protected-source, static-winner, source-vector, and readiness-scanner-authorization fragments name (manifest lists each table's exact set) |

Two exclusions are load-bearing. The advisory-vector chain
(`scanner_advisory_*` registrations, generations, receipts,
bindings and grants, `scanner_image_result_publications`,
`scanner_image_result_reuse_receipts`, and the
`scanner_image_result_advisory_dependencies` /
`scanner_image_result_evidence_associations` columns only that
vector names) is NOT granted: those relations sit only in the
derived branch the read-mode substitution closes with a literal
false and in the static branch its literal true short-circuits,
so the planner eliminates them before the privilege check —
every one of their columns served byte-identically revoked in
the necessity sweep (settled live on PG18). The two
`scanner_static_impact_*` tables the static branch's outer
EXISTS names sit behind the same literal-true short-circuit
at this pin; they stay granted for the protected statement
text the library ships alongside the executed one, and the
sweep exempts their 16 columns by exact name rather than
claiming a serve degrade no executed statement produces. The
sweep also pins the winners watermark ahead of the run: its
2-minute freshness flip otherwise degrades winners targets
mid-sweep for reasons unrelated to any revoke. The
`scanner_image_target_sources` manifest-evidence columns are
excluded on the same evidence (only the eliminated `binding.*`
lateral named them). If a later pin opens the protected-reads
branch, the digest pin fails first and this exclusion must be
re-censused. `fact_records` keeps its L-ADV+L-CIMG 14 columns:
the one `fact.*` statement (runtime-environment evidence) is
the unreachable-behind-graph read above.

The boot probe judges the second census schema in the same
statement: schema-qualified display names outside `public`
(public rows keep their established spellings byte for byte),
the named-view exception stays exclusive to its one public
object, and the pg_catalog.jsonb shape check also covers
`graph_node_owner.winning_row`, which carries the same jsonb
operators. Deployment order is unchanged and now bites harder:
grant first (both schemas), deploy second, or every
store-backed route answers the local 503 until re-grant and
restart.

Proofs: the seam matrix and RouteClaims
(`api/supplychain_impact_compute_test.go`), hermetic
differential parity vs the standalone library and vs the core
forward over the full validation surface — findings
filters/profiles/sorts/cursors/bounds, the suppression-state
vocabulary, the count mirror, all eight inventory dimensions on
both stores, and the explain bounded-scope legs
(`api/supplychain_impact_parity_test.go`) — and the live
least-privilege differential in all three plan-cache modes and
all four gate combinations with cross-gate inequality over
legacy-only, winners-only, and supports-only seed rows,
suppression-state outcome legs, found/no-evidence/ambiguous
explain shapes, both not-ready 503 shapes, a keyset second
page, least-privilege over the accumulated union, a
revoke-one-column necessity sweep over this leaf's 235 new
census columns (219 serve-proven; the 16
`scanner_static_impact_*` columns exempted by exact name per
the exclusion above), negative-grant, grant-revoked-after-boot,
store-down, and OFF-rollback legs
(`cmd/eshu-api/supplychain_impact_live_test.go` and siblings;
the sweep runs as its own top-level live test over its own
scratch database), and the dest-side overhead benches
(`api/supplychain_impact_bench_test.go`).

## Leaf outcome: L-SBOM (#304/#305/#306)

Behind the same flag and store-ready gate, the three
SBOM-attestation attachment reads now serve the shared-key class
locally through the same library mux. Fourteen wired routes
total: one static scanner-contract route plus thirteen
store-backed routes (three advisory, three container-image, four
impact, three SBOM). No new pool, flag, or budget term.

Grant verdict: **zero new columns**, re-derived and proven live
with `internal/supplyread/grants.go` unchanged. Per route, at the
coreserve v0.6.0 pin:

| Route | SQL reads (all already granted) |
|---|---|
| #304 list | `fact_records(fact_id, source_confidence, payload, scope_id, generation_id, fact_kind, is_tombstone)` ⋈ `ingestion_scopes(scope_id, active_generation_id)` ⋈ `scope_generations(scope_id, generation_id, status)` (`listSBOMAttestationAttachmentsQuery`); missing-evidence leg (anchor only): `container_image_identity_current_supports(digest, canonical_writes, outcome, source_repository_ids, workload_ids, service_ids)` + the same fact/scope join; empty page (list only): `collector_instances` readiness via `attachCollectorListReadiness`; selector: `ingestion_scopes(payload, scope_kind, scope_id)` |
| #305 count | same fact/scope join under `GROUP BY GROUPING SETS` over `payload->>attachment_status/artifact_kind` (scopeless permitted); no `collector_readiness` envelope on any count answer — only the #304 list attaches it; anchored counts run the same view-backed missing-evidence probe the list runs (`CountSBOMAttestationAttachments` delegates to it), so `count?repository_id=` carries `image_to_sbom_evidence_missing` for a supported digest with no attachment |
| #306 inventory | same join grouped by `attachment_status` (default) / `artifact_kind` / `subject_digest`, limit ≤500, offset ≤10000 |

View attribution: the missing-evidence leg reads through the
`security_invoker` view `container_image_identity_current_supports`,
so it leans on the FULL invoker underlay L-CIMG grants, even
though this leaf projects only six view columns and adds zero of
its own. Settled empirically on PG18 per the L-CIMG block: a
security-invoker view needs SELECT on the view's own columns AND
on every underlying column its definition touches (either alone
denies) — revoking any underlying column, even one this leaf never
projects, 500s the anchored list at request time.

Proofs: hermetic seam matrix + zero-core claims
(`api/supplychain_sbom_compute_test.go`), differential parity vs
standalone and vs OFF forward
(`api/supplychain_sbom_parity_test.go`), live
`TestSupplyChainSBOMLive`
(`cmd/eshu-api/supplychain_sbom_live_test.go`, in the
live-postgres-supplychain job): matrix in `auto` and
`force_generic_plan`, least-privilege, necessity (dropping
`fact_records.payload`, `fact_records.source_confidence`, or the
view's `digest` from the as-is manifest refuses store-ready and
the SBOM legs answer the local 503), grant-revoked-after-boot,
store-down, and OFF rollback. Differentiating seeds: a digest
with a container support but no attachment (visible only via
`image_to_sbom_evidence_missing`) and inventory buckets distinct
per dimension. Census pins extended by eight SBOM execution
files (112 total) in `internal/supplyread/grants_pin_test.go`;
benches in `api/supplychain_sbom_bench_test.go`.

## Leaf outcome: L-SECALERT (#307/#308/#309)

Behind the same flag and store-ready gate, the three
security-alert reconciliation reads now serve the shared-key
class locally through the same library mux:
`newCoreSupplyChainHandler` builds
`alerts.NewPostgresStoreWithReadStore`,
`alerts.NewPostgresAggregateStoreWithReadStore`, and
`NewPostgresSecurityAlertCollectionStateStoreWithReadStore`
over the same reader (verified in the pinned module,
`serve_adapters_data.go`). Seventeen wired routes total: one
static scanner-contract route plus sixteen store-backed routes
(three advisory, three container-image, four impact, three
SBOM, three security-alert). No new pool, flag, or budget term.

Gate verdict: no `Getenv`/`os.Getenv` reaches the three
handlers, the alerts stores, the classifier, or the selector
at the pin (traced over the pinned files below); the two-gate
filter is unchanged. The shared-key class carries unscoped
access, so `AllowedSourceRepositoryIDs` is empty and the SQL
grant predicate (including the shard disjuncts in
`alerts/grant_scope.go`) is unrestricted, exactly as core
serves the shared key; the classifier's grant-slug catalog
read behind a scoped unanchored verdict never executes for
this class. The `repository_id` selector keeps the L-ADV
graph-only 404 divergence identically: on a catalog match of
exactly one entry, then — only when the matched entry yields
no slug-derived scope — the providerRepositoryScopes lookup
over already-granted fact columns; on a catalog 0-match the
graph fallback this mux lacks runs with no provider lookup
(`repository_selector.go`).

Grant verdict: the primary paths add **zero new columns**,
re-derived from the pinned SQL and proven live. The
conditional addition is the empty-answer classifier
(`SecurityAlertCollectionState`, invoked only on an empty
first page, a zero count, or an empty first inventory page
via `securityAlertEmptyAnswerVerdict`). Its exact new set,
from `internal/query/security_alert_collection_state_postgres.go`:

| Object | New columns |
|---|---|
| `scope_generations` (widens) | freshness_hint, ingested_at, payload |
| `workflow_work_items` | collector_kind, last_failure_class, last_failure_terminal, scope_id, status, updated_at, work_item_id |
| `security_alert_target_read_states` | generation_id, unread_reasons, unread_total |
| `security_alert_unread_repositories` | generation_id, reason, repository |
| `fact_work_items` | domain, scope_id, status |

The classifier's configuration read (`collector_instances`)
and the `ingestion_scopes` join ride already-granted columns.
Deployment order is unchanged: grant first, deploy second, or
every store-backed route answers the local 503 until re-grant
and restart.

Proofs: hermetic seam matrix + zero-core claims
(`api/supplychain_securityalerts_compute_test.go`),
differential parity vs standalone and vs OFF forward over the
full validation surface — anchors, provider-state and
reconciliation-status filters, cursor, limit bounds, all five
inventory dimensions, limit/offset bounds
(`api/supplychain_securityalerts_parity_test.go`) — live
`TestSupplyChainSecurityAlertsLive`
(`cmd/eshu-api/supplychain_securityalerts_live_test.go`, in
the live-postgres-supplychain job): matrix in all three
plan-cache modes, empty-page classifier legs in all five
states (no enabled `security_alert` instance →
`collector_not_configured`; covering instance with no
committed generation → `no_committed_generation`; committed
generation with a drained queue → healthy with the
`ready_zero_results` envelope; one outstanding
`security_alert_reconciliation` work item →
`reducer_backlog`; a dead-lettered one →
`dead_lettered_domain`), least-privilege, necessity
(dropping any of six representative new classifier columns
refuses store-ready and the legs answer the local 503),
grant-revoked-after-boot, store-down, and OFF rollback.
Differentiating seed: a reconciliation fact under a
superseded generation that only the current-generation join
excludes (count stays 3). Census pins extended by twenty-four
security-alert execution files (136 total) in
`internal/supplyread/grants_pin_test.go`; benches in
`api/supplychain_securityalerts_bench_test.go`.

## Leaf in flight: L-SUPPRESS (#443, P6)

Arbiter vehicle ruling (recorded on #443): a second
suppression-only `NewCoreServeMux` over its own writer pool and
role, behind the dedicated flag
`ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE`; census in a new
`internal/supplywrite` package. The supply reader pool, role,
probe, and read flag stay byte-unchanged. Writer census rows are
derived live from the core Upsert transaction in this leaf and
recorded below; no audit pool (core emits no audit on this path).
