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
pinned execution files are byte-identical from v0.4.1 through
the v0.6.0 pin, and at the v0.6.2 pin only `impact/findings.go`
moves — the sharded watermark read, re-censused in
`internal/supplyread/grants.go` — so the settlement carries):
a DB-nil mux answers all three advisory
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
`v0.0.0-20261202023614-8b87ff529ab3` (digest-pinned in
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

coreserve v0.6.2 exports no advisory grants/probe surface: the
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
process restarted. The probe is at-least only on sufficiency: it proves
the role holds every census grant, but it is not at-least on
destructive or uncensused privilege (#709) — table INSERT,
UPDATE, DELETE, TRUNCATE, or MAINTAIN on a census table
(INSERT and UPDATE also by column), census-table owner
membership, schema CREATE, an
elevated role attribute, or membership in pg_write_all_data,
pg_read_all_data, pg_write_server_files, or
pg_execute_server_program, held directly or through any member
role, probes incompatible naming the excess, so an
already-provisioned role holding any of those now leaves the
lane on the local 503 until it is re-censused and the process
restarted; least-privilege exactness on those axes is a probe
verdict, not only a provisioning instruction.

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
| `supply_chain_impact_winners_materialization` | on | materialized_at, shard_count, shard_id, singleton (v0.6.2 shards the watermark per eshu#11940, migration 383) |
| `supply_chain_impact_finding_supports` (widens L-ADV) | on | every column (25): the grant-arm and image CTEs select `*` |
| `ingestion_scopes` (widens) | both | adds collector_kind (v0.9.7 / eshu#12288 readiness scope filter), source_key, status |
| `collector_instances` (widens) | both | adds claims_enabled, configuration, instance_id |
| `graph_node_owner` | both | uid, winning_row |
| `package_manifest_consumption_keys` + `package_registry_identity_keys` | both | all 6 columns each |
| `package_manifest_consumption_key_backfill_markers` / `..._dirty_scopes` | both | marker_name / scope_id (the readiness predicate pair, the supports-marker shape) |
| `vulnerability_source_states` + `vulnerability_source_state_packages` | both | all 15 / all 4 columns |
| `workflow_runs` | both | requested_collector, requested_scope_set, updated_at |
| `tenants`, `workspaces`, `tenant_scope_grants` | both | predicate columns of the caller-visibility and scanner-authorization joins |
| scanner authority surface (16 tables: `scanner_authority_epochs`, `scanner_image_result_*`, `scanner_image_scan_*`, `scanner_image_target*`, `scanner_running_image_*`, `scanner_static_impact_*`) | both | the columns the surviving protected-source, static-winner, source-vector, and readiness-scanner-authorization fragments name (manifest lists each table's exact set) |

Correction: the earlier re-census premise that the watermark
statement runs only on an unrouted leg is retracted — the
aggregate guard executes it on routed winners-ON legs. The
`supply_chain_impact_winners_materialization` row above is
therefore a routed-leg grant, and its excess (`SELECT *`) is
denied in the live least-privilege matrix.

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

Grant verdict: **zero new columns for this leaf**, re-derived and
proven live; the only `internal/supplyread/grants.go` change at the
v0.6.2 re-pin is the impact watermark-row widening above. Per route,
at the coreserve v0.6.2 pin (all SBOM execution files byte-identical
— see the digest pin):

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

## Leaf outcome: L-SUPPRESS (#443, P6)

The family's one mutation now serves the shared-key class
locally behind its own flag, per the binding arbiter vehicle
ruling on #443: a second, suppression-only `NewCoreServeMux`
over its own primary-pinned writer pool and login role, behind
the dedicated flag `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE`,
with the census in the new `internal/supplywrite` package. The
supply reader pool, role, probe, and read flag are
byte-unchanged; the two muxes share one `buildSupplyChainChain`
result (the boot memoizes it once and hands the identical
scoped-token chain to both — a read-only resolver value plus the
enforcement verdict, already judged concurrently on one mux).
**Eighteen wired supply-chain operations total: the seventeen
reads above plus this one write.** Flag OFF:
`suppressionWriteThrough` byte-for-byte, writer env unread, no
pool, no mux. Flag ON with no enforcement source: unmounted with
the standing dest 401, as the read lane. Flag ON unconfigured or
probe-failed: write-ready false, the local 503 before the
library, never the nil-store answer — the writer mux is built
only over a probed writer pool (settled while writing the parity
suite: a DB-nil mux panics in the store's `Begin` on a valid
upsert, so an unprobed build is never handed a request). Invalid
config, a broken registry, a mux-build failure, or a budget
overflow refuses the boot. A store failure after a write-ready
boot is the library's fixed-body 500 verbatim. The seam hands
the writer mux ONLY `POST /api/v0/supply-chain/impact/suppressions`
and its trailing-slash twin (`api/native_singles.go`; guard test
in `api/supplychain_suppression_compute_test.go` — the twin's
subtree pattern space is the pre-existing registration and the
library 404s subtree spellings as core does). The auth judgment
moves whole: the local branch pre-forges no `allScopes` verdict,
files no authorizer observation, and hands the request to the
library with its credential intact; core's handler itself 403s
non-AllScopes and browser-session callers. Dest files only the
dispatch outcome from the written status, with the read lane's
retryable/expiry conventions. No audit pool, role, or row: core
emits no audit on this path (OTEL outcome attribute only). No
dest-side mutation logic: no SQL, transaction, dedup, or lock in
dest.

Gate verdict: **n/a per gate — the mutation is
gate-independent.** The writer mux receives the same filtered
two-gate getenv as the read mux (one build path,
`buildSupplyChainMuxForFlag`), but neither read-model gate
reaches the upsert: at the pin, the handler, the mutation-store
adapter, and the Postgres store read no `Getenv` at all, and the
serve wiring resolves the two gates only into read-model
switches on the read stores. The writer rows below therefore
hold identically under all four rollup×winners combinations;
there is no per-gate writer census to record.

Writer role (suggested `eshu_api_supply_chain_suppression_write`):
one lazily connecting, primary-pinned pool
(`ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN`,
`ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_MAX_CONNS` default and
floor 2 per replica, pool name `supply_chain_suppression_write`).
It is the **seventh** primary-line term: at full sibling defaults
the seven consumers demand 26 + 4 + 3 + 2 + 2 + 2 + 2 = 41 per
replica against the 33 share, so the boot refuses at defaults
and enablement needs conscious ceiling reductions of at least 8
across sibling primary-line pools (`internal/poolbudget`
primary.go and doc.go carry the census prose). The writer boot
validates its six-term prefix (auth + adminwrite + delta-union
reader + collector-failure reader + supply-chain reader +
suppression writer) and publishes its demand for the code-flow
reader's full seven-term sum, the sibling pattern extended
exactly. Writer runtime telemetry acquisition works with the
read flag OFF (lane-owned providers as the last leg of the usual
consult order).

The role is column-scoped, not suppression-scoped: column
grants cannot express fact_kind or scope bounds, and there is
no RLS — the credential can read every fact payload and write
any fact kind. Suppression-only holds one level up: dest hands
the pool only to core's store (the writer mux builds the
suppression mutation store from CoreServeDeps.DB and no other),
so the only statements the role ever serves are the Upsert
transaction's. The boot probe is at-least only on sufficiency: it
proves the role holds every census grant, but it is not
at-least on destructive or uncensused privilege (#709) —
DELETE or TRUNCATE on a census table, INSERT or UPDATE on a
non-census column, census-table owner membership, schema
CREATE, an elevated role attribute, or a predefined
escalation-role membership probes incompatible naming the
excess (the census INSERT/UPDATE/SELECT columns are never
excess), so an already-provisioned role holding any of those
now leaves the upsert on the local 503 until it is re-censused
and the process restarted; least-privilege exactness on those
axes is a probe verdict, not only a provisioning instruction.

Grant census, derived live from the Upsert transaction only
(`postgres.VulnerabilitySuppressionStore.Upsert` and helpers at
the pinned parent; digest-pinned in
`internal/supplywrite/grants_pin_test.go`, 13 execution files)
and settled column by column on a disposable PG18 running the
real migrated schema. Render every row through
`coreserve.AdminMutationGrant.Statement` to the role:

| Object | Privilege | Columns |
|---|---|---|
| schema `public` | USAGE | — |
| `ingestion_scopes` | INSERT | active_generation_id, collector_kind, ingested_at, observed_at, parent_scope_id, partition_key, payload, scope_id, scope_kind, source_key, source_system, status |
| `ingestion_scopes` | SELECT | active_generation_id, scope_id, status |
| `ingestion_scopes` | UPDATE | ingested_at, observed_at, status |
| `scope_generations` | INSERT | activated_at, freshness_hint, generation_id, ingested_at, is_delta, observed_at, payload, scope_id, source_commit_sha, status, superseded_at, trigger_kind |
| `scope_generations` | SELECT | generation_id, ingested_at, scope_id, status |
| `fact_records` | INSERT | collector_kind, domain_family, fact_id, fact_kind, fencing_token, generation_id, ingested_at, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence, source_fact_key, source_record_id, source_system, source_uri, stable_fact_key |
| `fact_records` | SELECT | collector_kind, domain_family, fact_id, fact_kind, fencing_token, generation_id, ingested_at, is_tombstone, observed_at, payload, schema_version, scope_id, source_confidence, source_fact_key, source_record_id, source_system, source_uri, stable_fact_key |
| `fact_records` | UPDATE | collector_kind, fact_kind, fencing_token, ingested_at, is_tombstone, observed_at, payload, schema_version, source_confidence, source_fact_key, source_record_id, source_system, source_uri, stable_fact_key |
| `fact_work_items` | INSERT | attempt_count, claim_until, created_at, domain, failure_class, failure_details, failure_message, generation_id, last_attempt_at, lease_owner, next_attempt_at, payload, scope_id, stage, status, updated_at, visible_at, work_item_id |
| `fact_work_items` | SELECT | work_item_id |
| `projector_scope_claim_fences` | INSERT | fence, scope_id |
| `projector_scope_claim_fences` | SELECT | scope_id |

Settled live, not assumed: the `SELECT ... FOR UPDATE` lock read
has no grantable lock privilege form — SELECT on `scope_id`
alone is denied and column-level UPDATE on any one table column
serves, so the touch UPDATE's three columns carry the lock
capability and the dest probe judges the conjunction per row;
each `ON CONFLICT` arbiter demands SELECT on its arbiter column
(the `work_item_id` and fences `scope_id` rows — INSERT alone is
denied inside the statement and inside the trigger); the fact
`ON CONFLICT DO UPDATE` demands SELECT on every SET column (the
two timestamp SET columns the payload reload never reads are
the proof) and on the twelve `IS DISTINCT FROM` guard columns
plus the owner legs, and `RETURNING fact_id` demands SELECT on
`fact_id` (and the composite `ON CONFLICT (domain_family, fact_id)` arbiter since `eshu#12927` demands SELECT on `domain_family` as well) — the union is SELECT on all 18 `fact_records`
columns (106 total census triples in `internal/supplywrite/grants.go`); the scope touch's `CASE` demands SELECT on
`active_generation_id` and `status`. The RETURNING-absent
classifier never executes on this path (fact ids are
generation-scoped hashes) and its compare set is a subset of the
SELECT row anyway. Trigger-internal accesses were proven on the
real migrated schema (every non-internal trigger on the four
written tables opened): only
`projector_scope_claim_fences_on_scope_insert` (migration 130,
invoker rights) reaches a fifth table, hence the fences rows;
the scanner-authority, winners-capture, and advisory-catalog
capture functions are SECURITY DEFINER, the container-image
scope-state reset returns before any access on the only insert
shape this transaction makes, and every other trigger is
WHEN-gated away from this transaction. FK RI checks demand no
grant; no sequence is touched (no `nextval` default on any of
the five tables).

Probe verdict: dest-owned (`supplywrite.Probe`, compatible /
incompatible / absent, per-row `has_column_privilege` with each
row's own privilege, relkind `r`/`p` plus the Upsert
transaction's `ON CONFLICT` arbiter index on every written
table but `scope_generations` (which carries no `ON CONFLICT`
on this path), every census `payload` column
`pg_catalog.jsonb`). The ruling's condition for using
`coreserve.ProbeAdminMutationSchema` was run live against the
full census and failed it: the pinned probe returns
`ErrAdminMutationSchemaProbeInput` ("no expected shape for
public.fact_records(collector_kind)") before any SQL, pinned by
the live proof. Deployment order as the reader: grant first,
deploy second, or the upsert answers the local 503 until
re-grant and restart.

Proofs: hermetic seam matrix, flag independence, only-this-route
guard, no-preforge credential-intact leg, budget expiry, and
zero-core claim (`api/supplychain_suppression_compute_test.go`;
census scope stated there as on siblings: the claim covers the
flag-ON configuration only); differential parity vs standalone
and vs OFF forward over the validation set with a dead-but-non-nil
writer DB (`api/supplychain_suppression_parity_test.go`); boot
legs — OFF reads only the flag, ON unmounted/degenerate/refusal
shapes, shared-chain single build, writer six-term boundary,
code-flow seven-term full sum, telemetry reuse incl. the
read-flag-OFF owned leg, and the four read×suppression flag
combinations through the real `build()`
(`cmd/eshu-api/supplychain_suppression_boot_test.go`,
`cmd/eshu-api/supplychain_suppression_writer_boot_test.go`);
live `TestSupplyChainSuppressionsLive`
(`cmd/eshu-api/supplychain_suppressions_live_test.go` and
siblings, in the live-postgres-supplychain job): idempotency
(201 then 200 unchanged, single generation and work item;
mutated payload chains a new generation; full-set rewrite),
differential parity vs the owner-backed reference from reset
state (201/200, the 400 validation set, trailing-slash 404,
envelope), auth legs at the library boundary (limited scoped
token 403 through dest's own mux builder, byte-identical to the
reference; cookie-only and credential-less identical; the dest
gate's 401 full-stack — a true browser-session 403 needs a
session resolver neither build carries, and the handler's
browser rejection rests on core's own tests plus the digest
pin), single-transaction atomicity under an injected enqueue
failure (no partial generation, facts, or queue visible),
contention (concurrent identical: exactly one 201, the rest 200
on the same generation; concurrent distinct: serialized chained
generations, full set in the newest, zero deadlocks),
least-privilege in both directions (writer denied the reader's
advisory rollup; reader denied every write), necessity sweeps
over all 104 census triples against both the probe and execution
(revoke-one degrades), the coreserve-probe input-error pin,
store-down after a write-ready boot (fixed-body 500 verbatim),
both-flags-on, and OFF rollback (no pool opened, writer env
unread). Local wall for the live proof at landing: 4.1s
including its 2.5s corebootstrap, the amount it adds to the
live-postgres-supplychain binary clock.

## Re-census at coreserve v0.8.1 (parent 6c4ebd579a0a)

Taken against parent `v0.0.0-20261203190035-6c4ebd579a0a`
(`go/coreserve` v0.8.1, tag on eshu-hq/eshu 8de5177c20).

**Read role (`internal/supplyread`).** Six L-IMPACT sources moved:
`findings_queries.go`, `aggregates_winners_queries.go`,
`grouped_inventory_sql.go`, `grouped_inventory_supports.go`,
`findings_supports_queries.go`, and `explain_supports.go`.
Migrations 408 and 409 add `owner_scope_id TEXT NOT NULL DEFAULT ''`
to `supply_chain_impact_finding_supports` and
`supply_chain_impact_canonical_winners`. Every scoped arm now matches
`owner_scope_id` first and uses the old scope column (`winner_scope_id`
on winners, `scope_id` on supports) only where the owner is empty.
`grants.go` adds `owner_scope_id` to both rows: the winners
predicates name it, and the supports grant arms `SELECT *`, so the
supports row must cover every column. Both migrations join the digest
pins (139 files; the header said 136 before, while the map held 137:
L-IMPACT had 72 entries, not 71).

Behaviour change with a scoped caller: results can change in either
direction. A row whose owner scope is granted now matches even when
its old scope column is not, and a row whose owner is set and not
granted no longer matches through its old scope column. Unscoped and
shared-key reads are unchanged. Core at the same parent answers the
same way.

**Write role (`internal/supplywrite`, L-SUPPRESS).** One source moved:
`projector_queue.go`. When `Enqueue` inserts a row, it now runs
`SELECT pg_notify('eshu_work_wake_projector', '')` through
`wake.NotifyProjector` in the same transaction, and the upsert fails
if that call fails. `pg_notify` needs only PostgreSQL's default PUBLIC
EXECUTE on `pg_catalog.pg_notify`, so `grants.go` is unchanged.
`wake/notify.go` and `wake/channels.go` join the digest pins (15
files). A cluster that revokes EXECUTE on `pg_notify` from PUBLIC
breaks this lane.

## Re-census at coreserve v0.8.2 (parent 96d23482bb2d)

Taken against parent `v0.0.0-20261204204624-96d23482bb2d`
(`go/coreserve` v0.8.2, tag on eshu-hq/eshu d798d26acc).

**Read role (`internal/supplyread`).** Two of the 139 pinned sources
moved, both in comments only: `internal/query/selector/selector.go`
and `internal/query/supply/chain/handler.go`. `grants.go` is
unchanged.

**Write role (`internal/supplywrite`, L-SUPPRESS).** Two sources moved:
`projector_queue.go` and `projector_queue_sql.go`. The projector claim
fence now names `work_item_id` (eshu-hq/eshu#11185): Heartbeat, the
retry updates, Fail and Ack add `AND work_item_id = $n` to their
predicates. `Enqueue` and `enqueueProjectorWorkQuery`, the only
projector-queue SQL the upsert runs, are unchanged, so `grants.go` is
unchanged; the role never runs the fenced statements.

## Re-census at parent 0b4b268b930b (migration 497 read models)

Taken against parent `v0.0.0-20261213134043-0b4b268b930b` (`go/coreserve`
v0.9.20, eshu-hq/eshu#12257, #12258, #12259). `query.NewCoreServeMux` now
mounts `supplyreadmodel.Handler` with three routes:
`GET /api/v0/supply-chain/sbom-components`,
`GET /api/v0/supply-chain/code-scanning/alerts`, and
`GET /api/v0/supply-chain/secret-scanning/alerts`. eshu-api mounts them in
`api/coreserve_v0920_readmodel_routes.go` behind `d6ReadGate` and
`ESHU_API_SUPPLY_CHAIN_COMPUTE` on `s.supplyChainLibrary`, store-backed
(local 503 until the supplyread pool is probed ready), with zero new flags or
pools.

**Read role (`internal/supplyread`).** `grants_readmodels.go` adds:

- `public.sbom_components_current`, 19 columns: exactly
  `sbomComponentColumns` (`supply/readmodel/sql.go`).
- `public.security_scanning_alerts_current`, 38 columns: the union of
  `codeScanningAlertColumns` and `secretScanningAlertColumns` plus
  `alert_kind`.

`generation_id`, `fencing_token`, and `updated_at` are not granted. The
alerts table is metadata only by schema (migration 497): it has no raw
secret, matched snippet, SARIF message, or free-text comment column, and
the secret-scanning response carries `metadata_only: true`. Seven sources
are newly pinned (the readmodel handler, cursor, capability, store, SQL,
types, and migration 497). `serve_router.go` moved for this wiring plus a
formatting-only regrouping of the observability asset handler; no other
statement this role runs changed.

## Re-census at parent 1717f0338109 (Kubernetes namespace read model, eshu#12920/#12947)

Taken against parent `v0.0.0-20261217172538-1717f0338109` (`go/coreserve`
v0.9.22, eshu-hq/eshu#12920 / #12947). All three supply-chain impact
Kubernetes namespace environment legs —
`supplyChainKubernetesNamespaceLatestActiveSQL`
(`impact/runtime_repository_sql.go`, used by the runtime filter and
`impact/grouped_inventory_sql.go` `group_by=environment`) and
`SelectKubernetesNamespaceEnvironmentsByDigestQuery`
(`impact/runtime_environment_store.go`, digest hydration) — now read core
`v1` cluster-scoped `Namespace` rows from `public.kubernetes_live_objects_current`
(migration 466) joined to `ingestion_scopes` and `scope_generations`,
instead of scanning `fact_records` for `kubernetes_live.namespace`.

**Read role (`internal/supplyread`).** `grants_readmodels.go` adds:

- `public.kubernetes_live_objects_current`, 9 columns:
  `api_version`, `cluster_id`, `kind`, `labels`, `name`, `namespace`,
  `object_id`, `observed_at`, `scope_id`.

Write-side bookkeeping (`generation_id`, `fencing_token`, `updated_at`) and
non-Namespace columns (`uid`, `environment`, `metadata_summary`, etc.) are
not granted and are pinned denied in `requireImpactLeastPrivilege`.
`supplyread.Probe` verifies `kubernetes_live_objects_current.labels` is
`pg_catalog.jsonb` alongside `payload` and `winning_row`. Migration
`466_kubernetes_live_objects_current.sql` joins `grants_pin_test.go`
(174 pinned sources; 79 in L-IMPACT). `readiness_scanner_authorization.go`
also moved (`to_regclass` qualified with `current_schema()`, eshu#12935)
with zero grant delta. All 9 granted columns are serve-proven necessary by
`TestSupplyChainImpactColumnNecessityLive` (`group_by=environment`).
