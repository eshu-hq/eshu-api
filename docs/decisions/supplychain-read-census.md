# Supply-chain read census (epic #69, P0)

P0 record for the 17 supply-chain read GETs and the one POST in the
`supply-chain` section of eshu-hq/eshu-api#69, taken against
`origin/main` 2172137. Every operation still forwards to the core
origin today (`api/d6_wave.go` -> `api/d6_terminate.go` ->
`forwardToCore`, `api/dispatch.go:252`); forwarding behind the local
gate is not compute ownership (ADR-0002 section 1). Existing D6
parity tests prove forward fidelity only; no zero-core-call proof
exists for any of these routes.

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
answers the local 503, never the relay.

Leaf train (shared-handler evidence): L-SCAN #311 pilot, then
L-ADV (#295/#296/#310), L-CIMG (#297-#299), L-IMPACT (#300-#303),
L-SBOM (#304-#306), L-SECALERT (#307-#309) serialized on the shared
files, L-SUPPRESS #443 last under P6 proof.

Reader-role grant rows are added per leaf below as each leaf's
store SQL is opened; no grant is widened ahead of its leaf.
