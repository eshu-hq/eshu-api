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
| #310 | GET vulnerabilities/{advisory_id} | PostgreSQL (`advisory.CatalogStore` + `advisory.EvidenceStore`) | read |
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
`GovernanceStatusConfigFromEnv` + `NewCoreServeMux`, DB/Graph/
Getenv nil). Flag OFF is byte-for-byte the D6 forward; flag ON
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

## Leaf in flight: L-ADV (#295/#296/#310)

The pilot landed in PR #630 (merged, dark). L-ADV is the first
store-backed leaf: the advisory catalog, evidence, and
vulnerability-detail reads over `advisory.CatalogStore` and
`advisory.EvidenceStore` (core module
`internal/query/supply/chain/advisory/`), plus the `impact`
finding anchors the evidence read derives for repository, service,
and workload scopes. Grant rows for the dest reader role are
recorded in this leaf from the opened store SQL — tables in play
include `fact_records`, `ingestion_scopes`, and
`scope_generations` — before any code consumes them; the exact
column set lands with the leaf.
