# Reference: configuring eshu-api

There's not much required to boot standalone: `--addr` (optional) and
your `ESHU_API_KEY` plus compute-lane configuration. `--core-base-url` was
removed in ADR-0002 Phase P8 zero-relay cleanup (unknown flags fail closed).
For a walkthrough, see [Auth setup](../guides/auth-setup.md) and
[Getting started](../getting-started/README.md).

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `--addr` | No | `:8080` | Address and port to listen on |
| `ESHU_API_KEY` (env) | Yes, in practice | empty | Shared Bearer token checked on gated `/api/*` routes |
| `ESHU_API_UNIFIED_AUTH` (env) | No | off | P5 unified local authentication (`eshu-hq/eshu-api#482`, `#704`, epic `#69`). `1` or `true` (any case, trimmed) builds one shared process-wide `authLibraryChain` over the existing `auth_session` and `auth_audit` pools (zero extra DB pools), lifts the `ESHU_AUTH_RESOURCE_URI` refusal so OIDC bearers resolve locally, and routes every credential class (shared key, file scoped token, PG identity token, OIDC bearer, browser session cookie, and public/OAuth challenge routes) locally through `coreserve.WrapCoreAuth` with `/readyz` checking the auth pools. Requires `ESHU_API_AUTH_COMPUTE=1`, both auth session and audit pools, and at least one enforcement source (`ESHU_API_KEY`, `ESHU_SCOPED_TOKENS_FILE`, or `ESHU_AUTH_RESOURCE_URI`), failing boot closed otherwise. Zero outbound HTTP core relay exists whether set or unset; unconfigured routes fail closed locally with `503 backend_unavailable` |
| `ESHU_API_ADMIN_READ_DSN` (env) | No | empty | Reader-role PG DSN for the work-items, dead-letters, decisions, input-invalid-facts, poisoned-links, replay-events, and reindex-progress query lanes (one pool serves all seven); unset keeps the unconfigured lane (local 503), set-but-bad refuses the boot. Never read by the delta-union lane |
| `ESHU_API_ADMIN_READ_MAX_CONNS` (env) | No | `5` | Per-replica reader-pool ceiling; must stay inside the census reader budget |
| `ESHU_API_DELTA_UNION_COMPUTE` (env) | No | off | Delta-union completeness local compute (`eshu-hq/eshu-api#169`, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/admin/delta-union/completeness` for shared-key callers locally through core's four ACTIVE statements on the `ESHU_API_DELTA_UNION_READ_DSN` pool; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. While off, none of the variables below is read |
| `ESHU_API_DELTA_UNION_READ_DSN` (env, secret) | Only with the flag on | empty | Delta-union reader DSN (`eshu-hq/eshu-api#169`), read only when the flag above is on; one dedicated primary-pinned pool serves the lane. Connect as a non-superuser primary role (suggested `eshu_api_delta_union_read`) holding exactly `deltaunionread.ReadGrants`; a superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane on the local 503. An unparseable value refuses the boot without echoing it |
| `ESHU_API_DELTA_UNION_READ_MAX_CONNS` (env) | No | `3` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check with the auth and admin writer pools. Set without the DSN, or out of range, refuses the boot |
| `ESHU_API_COLLECTOR_FAILURES_QUERY_COMPUTE` (env) | No | off | Collector-failures query local compute (`eshu-hq/eshu-api#322`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/admin/collector-failures/query` for shared-key callers locally through core's collector-failure reader on the `ESHU_API_COLLECTOR_FAILURE_READ_DSN` pool; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers the not-configured 503. Enabling needs the reader role provisioned with `coreserve.CollectorFailureReadGrants` plus the schema probe rows (census #322 block) |
| `ESHU_API_COLLECTOR_ACKS_QUERY_COMPUTE` (env) | No | off | Acknowledgements query local compute (`eshu-hq/eshu-api#321`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/admin/collector-failures/acknowledgements/query` for shared-key callers locally through core's collector-failure reader on the same `ESHU_API_COLLECTOR_FAILURE_READ_DSN` pool as #322; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers the not-configured 503. Enabling needs the #322 reader role and a zero-row enablement probe (census #321 block) |
| `ESHU_API_COLLECTOR_FAILURE_READ_DSN` (env, secret) | Only with a collector-failure read flag on | empty | Collector-failure reader DSN (`eshu-hq/eshu-api#322`, #321), read only when either flag above is on; one primary-pinned pool serves both lanes. Connect as a non-superuser primary role (suggested `eshu_api_collector_failure_read`) holding exactly `coreserve.CollectorFailureReadGrants` plus the schema probe rows; a superuser, a standby, or a read-only primary is refused at connect. Unset leaves both ON lanes on the local 503. An unparseable value refuses the boot without echoing it |
| `ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check with the auth and admin writer pools. Set without the DSN, or out of range, refuses the boot |
| `ESHU_API_CODE_FLOW_CFG_SUMMARY_COMPUTE` (env) | No | off | Code-flow cfg-summary local compute (`eshu-hq/eshu-api#383`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/flow/cfg-summary` for shared-key callers locally through core's cfg-summary mount on the `ESHU_API_CODE_FLOW_READ_DSN` pool; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers core's own store-unavailable 503. Only canonical repository ids resolve in the pilot (`docs/internal/decisions/code-flow-census.md`); a name/slug selector answers core's 400 where prod answers 200, so live enablement is blocked until selector parity lands. Enabling needs the reader role provisioned with `coreserve.CodeFlowReadGrants` plus the schema probe rows (census grant manifest) |
| `ESHU_API_CODE_FLOW_PDG_SUMMARY_COMPUTE` (env) | No | off | Code-flow pdg-summary local compute (`eshu-hq/eshu-api#384`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/flow/pdg-summary` for shared-key callers locally through core's pdg-summary mount on the same `ESHU_API_CODE_FLOW_READ_DSN` pool and grant manifest as cfg-summary; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers core's own store-unavailable 503. Only canonical repository ids resolve in the dark lane (`docs/internal/decisions/code-flow-census.md`); a name/slug selector answers core's 400 where prod answers 200, so live enablement is blocked until selector parity lands |
| `ESHU_API_CODE_FLOW_REACHING_DEF_COMPUTE` (env) | No | off | Code-flow reaching-def local compute (`eshu-hq/eshu-api#385`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/flow/reaching-def` for shared-key callers locally through core's reaching-def mount on the same `ESHU_API_CODE_FLOW_READ_DSN` pool and grant manifest as cfg-summary; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers core's own store-unavailable 503. Only canonical repository ids resolve in the dark lane (`docs/internal/decisions/code-flow-census.md`); a name/slug selector answers core's 400 where prod answers 200, so live enablement is blocked until selector parity lands |
| `ESHU_API_CODE_FLOW_TAINT_PATH_COMPUTE` (env) | No | off | Code-flow taint-path local compute (`eshu-hq/eshu-api#386`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/flow/taint-path` for shared-key callers locally through core's taint-path mount on the same `ESHU_API_CODE_FLOW_READ_DSN` pool and grant manifest as cfg-summary; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without that DSN, or with a reader role whose boot schema probe is not `compatible`, logs one error and answers core's own store-unavailable 503. The taint decode shapes the `code_taint_evidence`/`code_interproc_evidence` fact kinds, not the dataflow rows. Only canonical repository ids resolve in the dark lane (`docs/internal/decisions/code-flow-census.md`); a name/slug selector answers core's 400 where prod answers 200, so live enablement is blocked until selector parity lands |
| `ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE` (env) | No | off | Code-divergence findings local compute (`eshu-hq/eshu-api#380`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/divergence/findings` for shared-key callers locally through core's findings mount over the boot's graph and content pools; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. The lane serves under the `local_lightweight` profile (production has no divergence ceiling), with the graph reader optional (absent degrades the wrapper/outlier tracks to counted suppressions) and a nil content store answering core's own store-unavailable 503. Canonical repository ids resolve directly; a name/slug selector resolves through the content catalog on the boot's real pool |
| `ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE` (env) | No | off | Code-divergence investigate local compute (`eshu-hq/eshu-api#381`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/divergence/investigate` for shared-key callers locally through its own wave-terminal handler (core's investigate mount over the boot's graph and content pools, not the shared code-stores mux); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. The lane serves under the `local_lightweight` profile (production has no divergence ceiling), with the graph reader optional (absent degrades the wrapper/outlier tracks to counted suppressions) and a nil content store answering core's own store-unavailable 503. Canonical repository ids resolve directly; a name/slug selector resolves through the content catalog on the boot's real pool |
| `ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE` (env) | No | off | Code-divergence report local compute (`eshu-hq/eshu-api#382`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/divergence/report` for shared-key callers locally through core's report mount over the boot's graph and content pools; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. The lane serves under the `local_lightweight` profile (production has no divergence ceiling), with the graph reader optional (absent degrades the wrapper/outlier tracks to counted suppressions) and a nil content store answering core's own store-unavailable 503. Canonical repository ids resolve directly; a name/slug selector resolves through the content catalog on the boot's real pool |
| `ESHU_API_CODE_FLOW_READ_DSN` (env, secret) | Only with a code-flow compute flag on | empty | Code-flow reader DSN (`eshu-hq/eshu-api#383`, #384, #385, #386), read only when any code-flow flag above is on; one primary-pinned pool serves the lane(s). Connect as a non-superuser primary role (suggested `eshu_api_code_flow_read`) holding exactly `coreserve.CodeFlowReadGrants` plus the schema probe rows; a superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane on core's local 503. An unparseable value refuses the boot without echoing it |
| `ESHU_API_CODE_FLOW_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check with the auth, admin writer, delta-union reader, collector-failure reader, and supply-chain reader pools. Set without the DSN, or out of range, refuses the boot |
| `ESHU_API_CODE_SCAN_BUNDLES_COMPUTE` (env) | No | off | Code bundles local compute (`eshu-hq/eshu-api#371`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/bundles` for shared-key callers locally through core's bundles mount over the boot's guarded graph and content readers; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On without wired readers (including a nil graph reader, which is never mounted — upstream has no nil guard) the lane stays unconfigured and answers the not-configured 503. Content is inert on this route: bundles never runs the repository selector the sibling scan legs need |
| `ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/call-chain` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_GRAPH_CALL_CHAIN_COMPARE_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/call-chain/compare` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_GRAPH_CALL_GRAPH_METRICS_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/call-graph/metrics` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_SCAN_COMPLEXITY_COMPUTE` (env) | No | off | Code complexity local compute (`eshu-hq/eshu-api#375`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/complexity` calls through the lane's own per-entry wave-terminal handler over the shared stores, not the shared code-stores mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_CYPHER_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/cypher` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DEAD_CODE_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/dead-code` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DEAD_CODE_CROSS_REPO_COMPUTE` (env) | No | off | Code dead-code cross-repo local compute (`eshu-hq/eshu-api#378`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/dead-code/cross-repo` calls locally through its own wave-terminal handler over the shared stores; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DEAD_CODE_INVESTIGATE_COMPUTE` (env) | No | off | Code dead-code investigate local compute (`eshu-hq/eshu-api#379`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/dead-code/investigate` calls locally through its own wave-terminal handler over the shared stores; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE` (env) | No | off | See the dedicated `ESHU_API_CODE_DIVERGENCE_FINDINGS_COMPUTE` row above (`eshu-hq/eshu-api#380`): the landed lane serves `POST /api/v0/code/divergence/findings` through its own wave-terminal handler over the shared stores, not the shared code-stores mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE` (env) | No | off | See the dedicated `ESHU_API_CODE_DIVERGENCE_INVESTIGATE_COMPUTE` row above (`eshu-hq/eshu-api#381`): the landed lane serves `POST /api/v0/code/divergence/investigate` through its own wave-terminal handler over the boot's graph and content pools, not the shared code-stores mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE` (env) | No | off | See the dedicated `ESHU_API_CODE_DIVERGENCE_REPORT_COMPUTE` row above (`eshu-hq/eshu-api#382`): the landed lane serves `POST /api/v0/code/divergence/report` through its own wave-terminal handler over the shared stores, not the shared code-stores mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_SCAN_IMPORTS_INVESTIGATE_COMPUTE` (env) | No | off | Code dark-lane local compute (epic #69, dark by default). `1` or `true` (any case, trimmed) routes shared-key `POST /api/v0/code/imports/investigate` calls into the shared code-stores mux once its lane leaf mounts the route; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_LANGUAGE_QUERY_COMPUTE` (env) | No | off | Code-language-query local compute (`eshu-hq/eshu-api#388`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/language-query` for shared-key callers locally through the dedicated wave terminal (`serveCodeLanguageQueryRouted` behind the `registerCodeLanguageWave` gate) over core's language-query mount on the shared `ESHU_API_CODE_CONTENT_READ_DSN` content pool with zero core-origin HTTP calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the content pool the lane stays local and never forwards: a missing lane handler answers the dest local 503, a nil-pool mount answers the dest-synthesized local 503. Only canonical repository ids resolve (Neo4j stays nil and Profile stays empty); a name/slug selector answers core's 400 where prod answers 200 |
| `ESHU_API_CODE_SCAN_QUALITY_INSPECT_COMPUTE` (env) | No | off | Code quality-inspect local compute (`eshu-hq/eshu-api#389`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/quality/inspect` for shared-key callers locally through its own per-entry wave-terminal handler over the shared stores (graph reader plus content pool), not the shared code-stores mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_RELATIONSHIPS_COMPUTE` (env) | No | off | Code relationships local compute (`eshu-hq/eshu-api#390`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/relationships` calls locally through its own per-entry wave-terminal handler over the shared stores; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_RELATIONSHIPS_STORY_COMPUTE` (env) | No | off | Code relationship-story local compute (`eshu-hq/eshu-api#391`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/relationships/story` calls locally through its own wave-terminal handler over the shared stores; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_GRAPH_ROUTES_CALLERS_COMPUTE` (env) | No | off | Code-graph routes-callers local compute (`eshu-hq/eshu-api#392`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/routes/callers` for shared-key callers locally via its own wave terminal over the shared stores (the already-opened graph handle plus the guarded content pool); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. On with a missing piece answers the dest local 503 |
| `ESHU_API_CODE_SEARCH_COMPUTE` (env) | No | off | Code-search local compute (satellite `eshu-hq/eshu-api#393`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/search` for shared-key callers locally through its own per-entry wave-terminal handler over the shared stores (core's search mount over the guarded content reader, threading the boot-evaluated hybrid ranker); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. The lane leaf documents its own unconfigured posture |
| `ESHU_API_CODE_SECRETS_COMPUTE` (env) | No | off | Code-secrets local compute (`eshu-hq/eshu-api#394`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/security/secrets/investigate` for shared-key callers locally through the dedicated wave terminal (`serveCodeSecretsRouted` behind the `registerCodeSecretsWave` gate) over core's hardcoded-secrets mount on the shared `ESHU_API_CODE_CONTENT_READ_DSN` content pool and union grant manifest, with zero core-origin HTTP calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the content pool the lane stays local and never forwards: a missing lane handler answers the dest local 503, a nil-pool mount answers core's own store-unavailable 503. Only canonical repository ids resolve (Neo4j stays nil); the response carries redacted excerpts only, never `line_text` |
| `ESHU_API_CODE_STRUCTURE_INVENTORY_COMPUTE` (env) | No | off | Code-structure inventory local compute (`eshu-hq/eshu-api#395`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/structure/inventory` calls locally through its own per-entry wave-terminal handler (`serveCodeStructureInventoryRouted` behind the W6c `codeInvestigationWave` gate) over core's structure-inventory mount on the shared content pool with zero core-origin HTTP calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the content pool the lane stays local and never forwards: a missing lane handler answers the dest local 503, a nil-pool mount answers core's own store-unavailable 503. Only canonical repository ids resolve (Neo4j stays nil); a name/slug selector answers core's 400 where prod answers 200 |
| `ESHU_API_CODE_SYMBOL_SEARCH_COMPUTE` (env) | No | off | Code-symbol-search local compute (`eshu-hq/eshu-api#396`, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/code/symbols/search` for shared-key callers locally through core's symbol-search mount over the shared code-stores content reader (same `ESHU_API_CODE_CONTENT_READ_DSN` pool and grant manifest as the other code lanes), threading the optional hybrid ranker from the environment (the symbol route never consults it); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the content pool the lane stays unconfigured and answers the dest-synthesized local 503; invalid stores configuration refuses the boot. Only canonical repository ids resolve (Neo4j is nil in the lane deps); a name/slug selector answers core's own 400 not-found where prod answers 200 |
| `ESHU_API_CODE_TOPICS_INVESTIGATE_COMPUTE` (env) | No | off | Code-topics investigate local compute (`eshu-hq/eshu-api#397`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/topics/investigate` calls locally through its own per-entry wave-terminal handler (`serveCodeTopicsInvestigateRouted` behind the W6c `codeInvestigationWave` gate) over core's topic-investigation mount on the shared content pool with zero core-origin HTTP calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the content pool the lane stays local and never forwards: a missing lane handler answers the dest local 503, a nil-pool mount answers core's own store-unavailable 503. Only canonical repository ids resolve (Neo4j stays nil); a name/slug selector answers core's 400 where prod answers 200 |
| `ESHU_API_CODE_VISUALIZE_COMPUTE` (env) | No | off | Code-visualize local compute (`eshu-hq/eshu-api#398`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves shared-key `POST /api/v0/code/visualize` calls locally through its own per-entry wave-terminal handler (`serveCodeVisualizeRouted` behind the `codeCypherWaveTerminal` selector over the W6d `codeCypherWave` gate) over core's visualize mount on the already-opened shared graph with zero core-origin HTTP calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all 24 flags are off nothing else is read. On without the graph the lane stays local and never forwards: a missing lane handler answers the dest local 503, a nil graph refuses the build. Named divergences are the cypher lane's (request-budget retryable 503, pinned by TestCodeVisualizeBudgetExpiryAnswersRetryable503) |
| `ESHU_API_CODE_CONTENT_READ_DSN` (env, secret) | Only with a code dark-lane compute flag on | empty | Code-content reader DSN (epic #69), read only when any `ESHU_API_CODE_*_COMPUTE` flag above is on; one dedicated primary-pinned pool serves the content lanes. Connect as a non-superuser primary role (suggested `eshu_api_code_content_read`) holding exactly `coreserve.CodeContentReadGrants` plus the schema probe rows; a superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lanes on the local 503. An unparseable value refuses the boot without echoing it |
| `ESHU_API_CODE_CONTENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica content-reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the eighth term with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, supply-chain suppression writer, and code-flow reader pools, ahead of the status (ninth), impact (tenth), repositories (eleventh), findings (twelfth), package-registry (thirteenth), content (fourteenth), semantic search (fifteenth), work-item evidence (sixteenth), service-catalog (seventeenth), Wave 2 manifest (eighteenth), Wave 2 correlations (nineteenth), Wave 2 incident (twentieth), codeowners (twenty-first), and compare (twenty-second and final) reader terms (share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults the twenty-two demand 71, leaving 53 per replica to spare). Set without the DSN, or out of range, refuses the boot |
| `ESHU_API_SUPPLY_CHAIN_COMPUTE` (env) | No | off | Supply-chain local compute (`eshu-hq/eshu-api#311`, `#295`, `#296`, `#310`, `#297`, `#298`, `#299`, `#300`, `#301`, `#302`, `#303`, `#304`, `#305`, `#306`, `#307`, `#308`, `#309`, plus `go/coreserve v0.9.14` DevSecOps security routes `#840`, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/supply-chain/vulnerability-scanner/contract`, `GET /api/v0/supply-chain/advisories`, `GET /api/v0/supply-chain/advisories/evidence`, `GET /api/v0/supply-chain/vulnerabilities/{advisory_id}`, `GET /api/v0/supply-chain/container-images/identities`, `GET /api/v0/supply-chain/container-images/identities/count`, `GET /api/v0/supply-chain/container-images/identities/inventory`, `GET /api/v0/supply-chain/impact/explain`, `GET /api/v0/supply-chain/impact/findings`, `GET /api/v0/supply-chain/impact/findings/count`, `GET /api/v0/supply-chain/impact/inventory`, `GET /api/v0/supply-chain/sbom-attestations/attachments`, `GET /api/v0/supply-chain/sbom-attestations/attachments/count`, `GET /api/v0/supply-chain/sbom-attestations/attachments/inventory`, `GET /api/v0/supply-chain/security-alerts/reconciliations`, `GET /api/v0/supply-chain/security-alerts/reconciliations/count`, `GET /api/v0/supply-chain/security-alerts/reconciliations/inventory`, `GET /api/v0/security/cve/{cve_id}/correlation`, `GET /api/v0/security/posture`, `GET /api/v0/security/remediation/top-actions`, and the Wave 3 (`#12458`/`#12514`) routes `GET /api/v0/security/compute-posture/summary`, `GET /api/v0/security/compute-posture`, `GET /api/v0/security/remediation/progress`, `GET /api/v0/security/trusted-advisor/checks/summary`, `GET /api/v0/security/trusted-advisor/checks`, `GET /api/v0/security/trusted-advisor/resources`, and the read-model (`eshu-hq/eshu#12257`/`#12258`/`#12259`) routes `GET /api/v0/supply-chain/sbom-components`, `GET /api/v0/supply-chain/code-scanning/alerts`, and `GET /api/v0/supply-chain/secret-scanning/alerts` (metadata only, no secret values) for shared-key callers locally through the pinned coreserve library mux (wiring the shared `ESHU_API_GRAPH_READ_*` graph runner when configured alongside `ESHU_API_SUPPLY_CHAIN_READ_DSN`); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read. The scanner-contract handler is static and needs no store; the twenty-eight store-backed advisory, container-image, impact, SBOM, security-alert, DevSecOps security, and read-model routes need the `ESHU_API_SUPPLY_CHAIN_READ_DSN` reader pool below — on without it, or with a reader role whose boot schema probe is not `compatible`, they answer the not-configured 503, while the scanner route still serves locally. On with no enforcement source (empty `ESHU_API_KEY` and no scoped-token file) logs one error and leaves the lane unmounted; with an empty key every caller gets the D6 gate's standing 401 before any terminal runs, so the unconfigured lane's local 503 is a defense-in-depth terminal state pinned by unit test, not a production path; a configured-but-broken scoped-token registry refuses the boot. The lane mirrors the operator's two read-model gates from this process's own environment — `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` (catalog rollup read; unset reads as on) and `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` (impact findings, counts, inventories, explains, and anchored evidence from the canonical-winners and per-support read models; unset reads as on under `go/coreserve v0.9.4`, and explicit `false` opts back into legacy mode — the grouped inventory dimensions answer the library 503 while it is off, by design) — forwarding exactly those two settings through the mux's filtered getenv, so set core and dest alike during cutover. The filtered getenv is not the whole boot-environment story: the boot also derives the mux's governance posture from this process's `ESHU_GOVERNANCE_*` environment and builds the scoped-token chain (the shared key plus any `ESHU_SCOPED_TOKENS_FILE` registry) from it, the way core's boot does (`cmd/eshu-api/supplychain_boot.go`). When `ESHU_API_GRAPH_READ_URI` is unset, graph-legged sections report explicit omissions and impact pages carrying subject digests hit the kubernetes runtime probe's retryable 503; when `ESHU_API_GRAPH_READ_URI` is set, the mux shares the boot's single `graphread.Source` driver pool |
| `ESHU_API_SUPPLY_CHAIN_READ_DSN` (env, secret) | Only with `ESHU_API_SUPPLY_CHAIN_COMPUTE`, `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE`, or `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` on | empty | Supply-chain reader DSN (`eshu-hq/eshu-api#295`, `#296`, `#310`, `#297`, `#298`, `#299`, `#300`, `#301`, `#302`, `#303`, `#304`, `#305`, `#306`, `#307`, `#308`, `#309`, reused by Wave 2D investigations supply-chain impact packet `#243` and `#280`), read only when `ESHU_API_SUPPLY_CHAIN_COMPUTE`, `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE`, or `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` is on; one primary-pinned pool serves the advisory, container-image, impact, SBOM, security-alert, investigations supply-chain impact packet (`#243`), and `#280` (`GET /api/v0/services/{service_name}/intelligence-report`) supply-chain reads. Connect as a non-superuser primary role (suggested `eshu_api_supply_chain_read`) holding the census grants plus the schema probe rows (`docs/internal/decisions/supplychain-read-census.md` L-ADV, L-CIMG, L-IMPACT, L-SBOM, and L-SECALERT blocks, `internal/supplyread.Grants`; the census spans `public` and `eshu_security`, so grant USAGE on both). Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency — it proves the role holds every census grant — and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** the probe judges the union census of every landed leaf, so rolling out a binary whose census grew (including Wave 3 `#12458` migration-482 tables `cloud_account_metadata_current`, `cloud_trusted_advisor_checks_current`, `cloud_trusted_advisor_resources_current`, `cloud_vulnerability_findings`, `cloud_vulnerability_posture_current`, and `cloud_vulnerability_snapshots` — +6 tables / +154 columns in `internal/supplyread.Grants`; and the `eshu#12257` migration-497 read models `sbom_components_current` (19 columns) and `security_scanning_alerts_current` (38 columns) — +2 tables / +57 columns; and `eshu#12927` migration-524 adds `fact_records.domain_family` (`SELECT ("domain_family") ON TABLE "public"."fact_records" TO "eshu_api_supply_chain_read"`, required by `SELECT fact.*` on the Graph-wired runtime-environment evidence path) — +1 column; and `eshu#12920`/`#12947` adds `kubernetes_live_objects_current` (`SELECT ("api_version", "cluster_id", "kind", "labels", "name", "namespace", "object_id", "observed_at", "scope_id") ON TABLE "public"."kubernetes_live_objects_current" TO "eshu_api_supply_chain_read"`, migration 466, required by the three supply-chain impact Kubernetes namespace environment legs) — +1 table / +9 columns; and `eshu#13052`/`#13063` (migrations 534/537, `go/coreserve v0.9.24`) add `security_scanning_alert_coverage_current` (8 columns, the bounded-coverage omission read) and `known_exploited` on `supply_chain_impact_finding_supports` (`SELECT *` arms 42501 without it) — +1 table / +9 columns) onto a not-yet-regranted role leaves *all* store-backed supply routes, the advisory reads included, on the local 503 until the role is re-granted and the process restarted — grant first, deploy second. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane's store-backed routes (including `#243` and `#280`) on the local 503 (the static scanner route still serves). On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_SUPPLY_CHAIN_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it is one of the twenty-two terms of the joint primary-line check with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain suppression writer, code-flow reader, code-content reader, status reader, impact reader, repositories reader, findings reader, package-registry reader, content reader, semantic search reader, work-item evidence reader, service-catalog reader, Wave 2 manifest reader, Wave 2 correlations reader, Wave 2 incident reader, codeowners reader, and compare reader pools (share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults — auth 26 + one admin lane 4 + delta-union reader 3 + collector-failure reader 2 + this pool 2 + suppression writer 2 + code-flow reader 2 + code-content reader 2 + status reader 2 + impact reader 2 + repositories reader 2 + findings reader 2 + package-registry reader 2 + content reader 2 + semantic search reader 2 + work-item evidence reader 2 + service-catalog reader 2 + Wave 2 manifest reader 2 + Wave 2 correlations reader 2 + Wave 2 incident reader 2 + codeowners reader 2 + compare reader 2 = 71 — all twenty-two fit with 53 per replica to spare). On an enforcement-configured boot when `ESHU_API_SUPPLY_CHAIN_COMPUTE`, `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE`, or `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` opens the supply-chain reader, set without the DSN or out of range refuses the boot; with no enforcement source (or with all consuming flags off) the reader source is never read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE` (env) | No | off | Supply-chain suppression local compute (`eshu-hq/eshu-api#443`, dark by default; deliberately not the read flag above, so arming the family's one mutation is a separate switch). `1` or `true` (any case, trimmed) serves `POST /api/v0/supply-chain/impact/suppressions` for shared-key callers locally through a second, suppression-only pinned coreserve library mux over the writer pool below — core's own handler and single-transaction upsert, with the AllScopes/browser-session judgment made by the library at its boundary — full-stack only the shared-key bearer reaches the mux while cookie or scoped-token callers get the dest 401 (the credential crosses intact; dest pre-forges no verdict) — and anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off the two writer variables below are not read, no pool opens, and no mux builds. On without the writer DSN, or with a writer role whose boot schema probe is not `compatible`, the route answers the not-configured 503, not the library's nil-store answer (the mux is built only over a probed pool). On with no enforcement source (empty `ESHU_API_KEY` and no scoped-token file) logs one error and leaves the lane unmounted; with an empty key every caller gets the gate's standing 401 before any terminal runs. A configured-but-broken scoped-token registry refuses the boot. The two supply-chain muxes share one scoped-token chain build; the mux's filtered getenv forwards exactly the two read-model gates as on the read lane, neither of which reaches the upsert (the writer census is gate-independent) |
| `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN` (env, secret) | Only with the suppression compute flag on | empty | Suppression writer DSN (`eshu-hq/eshu-api#443`), read only when `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_COMPUTE` is on; one primary-pinned pool serves the single suppression upsert (a primary-writer mutation, never read-replica eligible). Connect as a non-superuser primary role (suggested `eshu_api_supply_chain_suppression_write`) holding the census grants plus the schema probe rows (`docs/internal/decisions/supplychain-read-census.md` L-SUPPRESS block, `internal/supplywrite.Grants`, all in `public`). Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): `DELETE` or `TRUNCATE` on a census table, `INSERT` or `UPDATE` on a non-census column, census-table owner membership, schema `CREATE`, an elevated role attribute, or a predefined escalation-role membership probes `incompatible` naming the excess (the census `INSERT`/`UPDATE`/`SELECT` columns are never excess) — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned writer role holding any of those now probes `incompatible` and leaves the upsert on the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** the probe judges the full census, so rolling out onto a not-yet-granted role leaves the upsert on the local 503 until the role is granted and the process restarted. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane on the local 503. On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source the lane returns before the writer source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` to the primary's `max_connections`; it is one of the twenty-two terms of the joint primary-line check with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, code-flow reader, code-content reader, status reader, impact reader, repositories reader, findings reader, package-registry reader, content reader, semantic search reader, work-item evidence reader, service-catalog reader, Wave 2 manifest reader, Wave 2 correlations reader, Wave 2 incident reader, codeowners reader, and compare reader pools (share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults — auth 26 + one admin lane 4 + delta-union reader 3 + collector-failure reader 2 + supply-chain reader 2 + this pool 2 + code-flow reader 2 + code-content reader 2 + status reader 2 + impact reader 2 + repositories reader 2 + findings reader 2 + package-registry reader 2 + content reader 2 + semantic search reader 2 + work-item evidence reader 2 + service-catalog reader 2 + Wave 2 manifest reader 2 + Wave 2 correlations reader 2 + Wave 2 incident reader 2 + codeowners reader 2 + compare reader 2 = 71 — all twenty-two fit with 53 per replica to spare). On an enforcement-configured boot, set without the DSN or out of range refuses the boot; with no enforcement source the lane returns before the writer source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_STATUS_COMPUTE` (env) | No | off | Status local compute (`eshu-hq/eshu-api#289`, `#284`, `#290`, `#293`, `#283`, `#285`, `#294`, `#291`, `#292`, `#286`, `#287`, `#288`, `#282`, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/status/ingesters`, `GET /api/v0/ingesters`, `GET /api/v0/status/collectors`, `GET /api/v0/collectors`, `GET /api/v0/status/ingesters/{ingester}`, `GET /api/v0/ingesters/{ingester}`, `GET /api/v0/status/pipeline`, `GET /api/v0/status/collector-readiness`, `GET /api/v0/collector-readiness`, `GET /api/v0/status/freshness-causality`, `GET /api/v0/status/semantic-extraction`, `GET /api/v0/status/operations`, `GET /api/v0/status/operator-control-plane`, `GET /api/v0/status/governance`, `GET /api/v0/status/hosted-readiness`, and `GET /api/v0/status/answer-narration` (the last three on the W8a wave), and `GET /api/v0/status/index` plus its `GET /api/v0/index-status` alias, for shared-key callers locally through the pinned coreserve library mux; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read (unless `ESHU_API_ASK_COMPUTE` is on). The ingesters list is static plus optional enrichment and `GET /api/v0/status/answer-narration` resolves its governed posture in-process from `coreserve.BuildAsk(...).NarrationPosture()` (built once before `status_boot` via `askGateGetenv` whenever either `ESHU_API_STATUS_COMPUTE` or `ESHU_API_ASK_COMPUTE` is on, mounting `POST /api/v0/ask` only when `ESHU_API_ASK_COMPUTE` is on): on without the `ESHU_API_STATUS_READ_DSN` reader pool below, or with a reader role whose boot schema probe is not `compatible`, both the ingesters list (static shape) and `GET /api/v0/status/answer-narration` still serve locally with zero DB/Graph handles, while the store-backed collectors, ingester-detail, pipeline, collector-readiness, freshness-causality, semantic-extraction, operations, operator-control-plane, governance, hosted-readiness, and index routes answer the not-configured 503 in that state, not the library's read-failed 500. The hosted-readiness and index routes additionally need the graph: on without a probed graph pool (the `ESHU_API_GRAPH_READ_*` set below, honored only with `ESHU_GRAPH_BACKEND=neo4j`, probed once at boot with the allowlisted repository count; shared with the delta-union lane when that lane opened it, otherwise opened by this lane and closed at drain as `status_graph_read`), they answer the same not-configured 503 — never the library's graph-less degraded 200s (index `repository_count` 0, hosted-readiness `not_ready`) — while the graph-free status routes keep serving; a half-written graph credential set while on refuses the boot. The graph adapter serves exactly seven reviewed statements (repository counts and the hosted-readiness legacy-workload detection reads) through read-mode sessions; on Enterprise or Aura the graph user's read-only role is the boundary, as on the delta-union lane (`docs/internal/decisions/status-read-census.md`, PR5 section). On with no enforcement source (empty `ESHU_API_KEY` and no scoped-token file) logs one error and leaves the lane unmounted; with an empty key every caller gets the wave gate's standing 401 before any terminal runs, so the unconfigured lane's local 503 is a defense-in-depth terminal state pinned by unit test, not a production path; a configured-but-broken scoped-token registry refuses the boot. The lane mirrors the operator's two stored-summary gates from this process's own environment — `ESHU_STATUS_SUMMARY_READ_ENABLED` and `ESHU_STATUS_SUMMARY_STALE_AFTER` — forwarding exactly those two settings through the mux's filtered getenv, so set core and dest alike during cutover; an invalid `ESHU_STATUS_SUMMARY_STALE_AFTER` while the summary reader is enabled refuses the boot. The boot also derives the mux's governance posture from this process's `ESHU_GOVERNANCE_*` environment and builds the scoped-token chain (the shared key plus any `ESHU_SCOPED_TOKENS_FILE` registry) from it, the way core's boot does (`cmd/eshu-api/status_boot.go`). One disclosed divergence rides the filtered getenv: the library's source-backpressure thresholds load from keys outside the allowlist and read empty here, so the coordinator snapshot's source-pacing `stuck` verdict stays unevaluated on this lane (`docs/internal/decisions/status-read-census.md`) |
| `ESHU_API_STATUS_READ_DSN` (env, secret) | Only with the status compute flag on | empty | Status reader DSN (`eshu-hq/eshu-api#289`), read only when `ESHU_API_STATUS_COMPUTE` is on; one primary-pinned pool builds the library's status snapshot reader. Connect as a non-superuser primary role (suggested `eshu_api_status_read`) holding the census grants plus the schema probe rows (`docs/internal/decisions/status-read-census.md`, `internal/statusread.Grants`, `public` only). The census includes `collector_instances.configuration` — the coordinator statement projects it — and, since PR1 (`#284`/`#293`) and `go/coreserve v0.9.20` (`#12477`), the whole-jsonb `ingestion_scopes.payload`, `fact_records.payload`, and `scope_generations.payload` (`activeCollectorScopesCTE` `stream_dropped` check) columns, so provision the role knowing it can read collector configuration and scope/generation/fact payloads. Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency — it proves the role holds every census grant — and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** the probe judges the union census of every landed leaf, so rolling out a binary whose census grew onto a not-yet-regranted role leaves the store-backed status reads on the local 503 (the ingesters list degrades to its static shape) until the role is re-granted and the process restarted — grant first, deploy second (`go/coreserve v0.9.20` requires `GRANT SELECT ("payload") ON TABLE "public"."scope_generations" TO "eshu_api_status_read"` and, on parent `764a2ee1976d` / `#12488` migration 488, `GRANT SELECT ("not_before") ON TABLE "public"."aws_freshness_triggers" TO "eshu_api_status_read"` before deploy). A superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane serving the static list shape. On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_STATUS_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the ninth term with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, supply-chain suppression writer, code-flow reader, and code-content reader pools, ahead of the impact (tenth), repositories (eleventh), findings (twelfth), package-registry (thirteenth), content (fourteenth), semantic search (fifteenth), work-item evidence (sixteenth), service-catalog (seventeenth), Wave 2 manifest (eighteenth), Wave 2 correlations (nineteenth), Wave 2 incident (twentieth), codeowners (twenty-first), and compare (twenty-second and final) reader terms (share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults the twenty-two demand 71, leaving 53 per replica to spare). On an enforcement-configured boot, set without the DSN or out of range refuses the boot; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_GRAPH_BACKEND` (env) | Only with the flag on | empty | The deployment graph backend, passed to the graph-read loader; the graph opt-in is honored only when it is `neo4j`, otherwise the boot refuses. Never counts as consent on its own |
| `ESHU_API_GRAPH_READ_URI` (env) | Only with the flag on | empty | Bolt URI for the read-only graph adapter in `internal/graphread`. Read when the delta-union flag, the status compute flag (hosted-readiness and index graph legs ride the same set and pool when both lanes are on), `ESHU_API_SUPPLY_CHAIN_COMPUTE`, `ESHU_API_IMPACT_COMPUTE`, `ESHU_API_REPOSITORIES_COMPUTE`, `ESHU_API_PACKAGE_REGISTRY_COMPUTE`, `ESHU_API_SECRETS_IAM_COMPUTE`, `ESHU_API_IAC_COMPUTE`, `ESHU_API_DEPENDENCIES_COMPUTE`, `ESHU_API_GRAPH_ENTITIES_COMPUTE`, `ESHU_API_CODEOWNERS_COMPUTE`, `ESHU_API_COMPARE_COMPUTE`, `ESHU_API_SERVICES_COMPUTE`, `ESHU_API_ECOSYSTEM_COMPUTE`, `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE`, or `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` is on (shared driver pool and shared per-replica statement cap). With a flag on, unset leaves its lane unconfigured (core-shaped or local 503). Credentials must not be embedded in the URI |
| `ESHU_API_GRAPH_READ_USERNAME` (env) | Only with the flag on | empty | Graph user for the adapter. On Neo4j Enterprise or Aura, provision it with a read-only role: that role is the security boundary. Community Edition has no roles, so any user can write |
| `ESHU_API_GRAPH_READ_PASSWORD` (env) | Only with the flag on | empty | Password for that user; env only, never printed in an error, span, or `fmt` rendering |
| `ESHU_API_GRAPH_READ_DATABASE` (env) | Only with the flag on | empty | The database every session is pinned to. Required once the URI is set; `system` is refused |
| `ESHU_API_GRAPH_READ_MAX_CONNS` (env) | No | `4` | Pool size and the in-flight statement cap together; may only lower the default (budget `4 x (1 replica + 1 surge) = 8`). Below `2` the flag-on boot refuses: the lane admits `min(2, cap)` checks per replica |
| `ESHU_API_GRAPH_ENTITIES_COMPUTE` (env) | No | off | Graph-entities local compute (`eshu-hq/eshu-api#229`, epic #69, dark by default; census `docs/internal/decisions/graph-entities-census.md`). `1` or `true` (any case, trimmed) serves `GET /api/v0/graph/entities` for shared-key callers locally through the pinned coreserve library mux over the shared graph adapter above (`ESHU_API_GRAPH_READ_*`, Neo4j-only, zero PostgreSQL connections, zero `poolbudget` delta, 30 s end-to-end request budget); the 14 sibling W8b-narrow routes are untouched by this flag. Anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and opens nothing. Read once at boot. On without an enforcement source (`ESHU_API_KEY` or `ESHU_SCOPED_TOKENS_FILE`) leaves the lane unmounted and opens no graph; on without the graph opt-in boots degraded (`graph_ready=false`) and answers the local 503 without touching the library (preventing a nil-graph panic); an invalid graph config or broken scoped-token registry refuses the boot. Foreign credential classes (scoped tokens, OIDC bearers, browser session cookies) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep the standing dest 401. Rollback is unsetting this flag; no data migrates |
| `ESHU_API_ECOSYSTEM_COMPUTE` (env) | No | off | Ecosystem local compute (`eshu-hq/eshu-api#219` `GET /api/v0/ecosystem/overview`, `#407` `POST /api/v0/ecosystem/graph-summary`, plus Wave 2-D `eshu-hq/eshu#12675`/`#12685` `GET /api/v0/ecosystem/dependency-graph`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves those three routes (and their `/api/v1` aliases) for shared-key callers (and unified-auth scoped tokens when `ESHU_API_UNIFIED_AUTH=1`) locally through the pinned `coreserve.NewCoreServeMux` (`DB`: reuses the already-opened, probed `repositoriesReader` pool when active so `GET /api/v0/ecosystem/dependency-graph?include_summaries=true` populates batch summaries via `InfraHandler.EcosystemSummaries`, else `nil` with zero PostgreSQL pools and zero `poolbudget` delta; `Graph: opened.QueryRunner().ForEcosystemLane()`, `GraphBackend: GraphBackendNeo4j`, `GraphDriven: false`, empty `Getenv` allowlist, `ScopedTokenResolver: nil` unless unified auth, `GovernanceAudit: nil`, `Profile: production`) over the shared graph adapter above (`ESHU_API_GRAPH_READ_*`, 30 s `EcosystemRequestBudget` end-to-end request budget); all 7 sibling `"infra"` `d4Wave` routes (`cloud/resources`, `infra/resources/count`, `infra/resources/inventory`, `infra/relationships`, `infra/resources/search`, `relationships/catalog`, `relationships/edges`) keep their existing `waveComputeTerminal` behavior (`serveD4Terminated` when their own flags are off). Anything else keeps all three routes on `serveD4Terminated` byte for byte and opens nothing. Read once at boot. On with an unsupported `ESHU_QUERY_PROFILE` (trimmed value neither blank nor `production`) or an invalid graph config refuses boot. On without `ESHU_API_KEY` logs an error, opens no graph, and stays unconfigured; on without `ESHU_API_GRAPH_READ_URI` boots degraded (`graph_ready=false`) and answers permanent local `503` (no `Retry-After`) before touching the library (preventing a nil-Neo4j panic in pinned `getEcosystemOverview`). If the 30 s request budget expires before the library writes headers, answers retryable `503` with `Retry-After: 1`. Foreign credential classes (non-key Bearer, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401` with zero core contact. Rollback is unsetting this flag; no data migrates |
| `ESHU_API_IMPACT_COMPUTE` (env) | No | off | Impact local compute (`eshu-hq/eshu-api#415` pilot, `#421`, `#418`, `#422`, `#427`, `#424`, `#416`, `#417`, `#423`, `#420`, plus `go/coreserve v0.9.12` Wave 2B `#12306`/`#12317`/`#12396`, `go/coreserve v0.9.13` Wave 2B `#12405`/`#12406`, `go/coreserve v0.9.14` `#12417` findings summary, and the `eshu/go 527a1f832f68` Wave 2 security-group posture and per-resource remediation reads, dark by default). `1` or `true` (any case, trimmed) serves `POST /api/v0/impact/blast-radius`, `POST /api/v0/impact/entity-map`, `POST /api/v0/impact/contracts`, `POST /api/v0/impact/explain-dependency-path`, `POST /api/v0/impact/trace-resource-to-code`, `POST /api/v0/impact/resource-investigation`, `POST /api/v0/impact/change-surface`, `POST /api/v0/impact/change-surface/investigate`, `POST /api/v0/impact/pre-change`, `POST /api/v0/impact/developer-change-plan`, `GET /api/v0/security/toxic-combinations`, `GET /api/v0/security/findings`, `GET /api/v0/security/findings/summary`, `GET /api/v0/security/network/security-groups`, `GET /api/v0/security/remediation/resources`, and `POST /api/v0/impact/host-blast-radius` for shared-key callers locally through the pinned coreserve library mux over the graph adapter above (`ESHU_API_GRAPH_READ_*`, shared with the delta-union lane: one driver, one statement cap); anything else leaves all impact and security read routes failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On without the graph opt-in, every flipped route answers the local 503; an invalid graph config refuses the boot under the first on lane's flag. The mux's Postgres handle is the impact reader pool below (`ESHU_API_IMPACT_READ_DSN`); the graph-only flipped routes (including `GET /api/v0/security/toxic-combinations`, `GET /api/v0/security/findings`, `GET /api/v0/security/findings/summary`, `GET /api/v0/security/network/security-groups`, `GET /api/v0/security/remediation/resources`, and `POST /api/v0/impact/host-blast-radius`) serve without it (`needsDB=false`), while the Postgres-legged flipped routes need it probed ready and answer the not-configured 503 until then. At `go/coreserve v0.9.14` (`eshu-hq/eshu#12426`), `resource-investigation` and `trace-resource-to-code` attach core's `live_kubernetes` section (status `attached` when the graph binds live objects and the reader holds the `kubernetes_live_objects_current` row). Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). See [Impact lane](#impact-lane-415-pilot) |
| `ESHU_API_IMPACT_READ_DSN` (env, secret) | Only with the impact or investigations services compute flag on | empty | Impact reader DSN (`eshu-hq/eshu-api#69` L5 head, reused by Wave 2D investigations services `#242`), read only when `ESHU_API_IMPACT_COMPUTE` or `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` is on; one primary-pinned pool gives the impact and investigations services (`#242`) library muxes their Postgres handle (the content reader and K8s/ECS stores the library builds from it). Connect as a non-superuser primary role (suggested `eshu_api_impact_read`) holding the census grants plus the schema probe rows (`docs/internal/decisions/impact-census.md`, `internal/impactread.Grants`, `public` only: 13 tables / 143 columns; `go/coreserve v0.9.14` adds the 20-column `kubernetes_live_objects_current` row for live Kubernetes enrichment, `go/coreserve v0.9.18` (`eshu#12237`) adds `incidents_current` (22 cols), `observability_assets_current` (23 cols), and `pagerduty_entities_current` (19 cols), and `go/coreserve v0.9.23` (`eshu#12998`/`#13001`/`#13002`) adds `fact_records.domain_family` and `kubernetes_live_objects_current.(generation_id, group_version_resource)` — 22 cols total on `kubernetes_live_objects_current` — so an existing role upgrading needs those columns granted before deploy). The census includes `content_entities.source_cache` and `content_files.content` — source text — so provision the role knowing it can read indexed source. Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency — it proves the role holds every census grant — and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** the probe judges the union census of every landed leaf, so rolling out a binary whose census grew onto a not-yet-regranted role leaves the Postgres-legged impact routes (and `#242`) on the local 503 until the role is re-granted and the process restarted — grant first, deploy second. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON impact lane's graph-only routes serving and its Postgres-legged routes (plus `#242`) on the local 503. On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_IMPACT_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the tenth term with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, supply-chain suppression writer, code-flow reader, code-content reader, and status reader pools (the repositories reader pool below is the eleventh term, the findings reader pool the twelfth, the package-registry reader pool the thirteenth, the content reader pool the fourteenth, the semantic search reader pool the fifteenth, the work-item evidence reader pool the sixteenth, the service-catalog reader pool the seventeenth, Wave 2's manifest reader pool the eighteenth, Wave 2's correlations reader pool the nineteenth, Wave 2's incident reader pool the twentieth, the codeowners reader pool the twenty-first, and the compare reader pool the twenty-second and final; share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults the twenty-two demand 71, leaving 53 per replica to spare). On an enforcement-configured boot, set without the DSN or out of range refuses the boot; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_REPOSITORIES_COMPUTE` (env) | No | off | Repositories local compute (`eshu-hq/eshu-api#69` repositories wave L0–L6, `go/coreserve v0.9.11` deployed-infrastructure `#12222`/`#12368` and deployment-config query `#12308`, plus Wave 2-B working-context `#12645`/`#12672`, dark by default). `1` or `true` (any case, trimmed) serves the flipped repositories GETs (L1–L5's ten D4 repositories GETs plus L6's `GET /api/v0/repositories/{repo_id}/story`, `#266`, `GET /api/v0/repositories/{repo_id}/deployed-infrastructure`, `#12222`/`#12368`, and `GET /api/v0/repositories/{repo_id}/working-context`, `#12645`/`#12672`) and `POST /api/v0/deployment-config/query` (`#12308`; `GET /api/v0/catalog` flips independently behind `ESHU_API_CATALOG_COMPUTE` below) for shared-key callers locally through the pinned coreserve library mux over the graph adapter (`ESHU_API_GRAPH_READ_*`, shared with the delta-union and impact lanes: one driver, one statement cap). Anything else leaves every repositories and deployment-config route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On without the graph opt-in, every flipped route answers the local 503; an invalid graph config refuses the boot under the first on lane's flag. The mux's Postgres handle is the repositories reader pool below (`ESHU_API_REPOSITORIES_READ_DSN`); graph-only flipped routes (including `working-context`, `needsDB=false`) serve without it, while Postgres-legged flipped routes (including story, deployed-infrastructure, and deployment-config query) need it probed ready and answer the not-configured 503 until then. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). See [Repositories lane](#repositories-lane-l0-foundation) |
| `ESHU_API_CATALOG_COMPUTE` (env) | No | off | Catalog local compute (`eshu-hq/eshu-api#198`, epic `#69`, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/catalog` for shared-key callers locally through the shared repositories coreserve library mux over the shared graph adapter (`ESHU_API_GRAPH_READ_*`) and the probed repositories reader pool (`ESHU_API_REPOSITORIES_READ_DSN`, zero new Postgres grants, zero new `poolbudget` terms); anything else leaves `GET /api/v0/catalog` failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot alongside `ESHU_API_REPOSITORIES_COMPUTE`; while both are off nothing else is read and no graph or pool opens. Both flags are independent: enabling `ESHU_API_CATALOG_COMPUTE` alone leaves all ten `/api/v0/repositories/*` routes and `story` failing closed locally (`503`), and enabling `ESHU_API_REPOSITORIES_COMPUTE` alone leaves `GET /api/v0/catalog` failing closed locally (`503`). Both the graph source and the probed repositories reader pool are required (`needsDB=true`): if either is missing or unready, `GET /api/v0/catalog` answers the local not-configured 503 before the library is touched and never a nil-DB 200 with omitted workload identities or dropped correlation enrichment. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); unauthenticated or junk-cookie callers answer local 401. Rollback is unsetting this flag; no data migrates. See [Repositories lane](#repositories-lane-l0-foundation) |
| `ESHU_API_REPOSITORIES_READ_DSN` (env, secret) | Only with the repositories or catalog compute flag on | empty | Repositories reader DSN (`eshu-hq/eshu-api#69` repositories wave L0, reused by `#198` catalog), read only when `ESHU_API_REPOSITORIES_COMPUTE` or `ESHU_API_CATALOG_COMPUTE` is on; one primary-pinned pool gives the repositories library mux its Postgres handle (the content reader, freshness reader, selection and retirement readers, manifest dependency store, and service-catalog correlation store the library builds from it). Connect as a non-superuser primary role (suggested `eshu_api_repositories_read`) holding the census grants plus the schema probe rows (`docs/internal/decisions/repositories-census.md`, `internal/repositoriesread.Grants`, `public` only: 19 tables / 200 columns including `fact_records.domain_family` at `go/coreserve v0.9.23`; `go/coreserve v0.9.14` adds the 20-column `kubernetes_live_objects_current` row for live Kubernetes enrichment and the 7-column `repository_content_coverage_summaries` row for the coverage rollup, and `go/coreserve v0.9.18` (`eshu#12237`) adds `incidents_current` (22 cols), `observability_assets_current` (23 cols), and `pagerduty_entities_current` (19 cols) for deployed-infrastructure observability & incident enrichment, so an existing role upgrading needs those columns granted before deploy). The census includes `content_entities.source_cache`, `content_files.content`, `fact_records.payload`, and `ingestion_scopes.payload` — source text and fact payloads — so provision the role knowing it can read indexed source and repository facts. Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency — it proves the role holds every census grant — and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** the probe judges the union census of every landed leaf, so rolling out a binary whose census grew onto a not-yet-regranted role leaves the Postgres-legged repositories routes on the local 503 until the role is re-granted and the process restarted — grant first, deploy second. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves the ON lane's graph-only flipped routes serving and its Postgres-legged routes (including catalog) on the local 503. On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_REPOSITORIES_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the eleventh term with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, supply-chain suppression writer, code-flow reader, code-content reader, status reader, and impact reader pools, ahead of the findings reader pool (twelfth term), the package-registry reader pool (thirteenth term), the content reader pool (fourteenth term), the semantic search reader pool (fifteenth term), the work-item evidence reader pool (sixteenth term), the service-catalog reader pool (seventeenth term), Wave 2's manifest reader pool (eighteenth term via `reservePrimaryLinePool`), Wave 2's correlations reader pool (nineteenth term via `reservePrimaryLinePool`), Wave 2's incident reader pool (twentieth term via `reservePrimaryLinePool`), the codeowners reader pool (twenty-first term), and the compare reader pool (twenty-second and final term; share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults the twenty-two demand 71, leaving 53 per replica to spare). On an enforcement-configured boot, set without the DSN or out of range refuses the boot; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined and cannot refuse that boot |
| `ESHU_API_SECRETS_IAM_COMPUTE` (env) | No | off | Secrets/IAM local compute (`eshu-hq/eshu-api#269`–`#273`, plus Goal 5 `#12264` Vault inventory; findings drive, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/secrets-iam/identity-trust-chains`, `GET /api/v0/secrets-iam/posture-gaps`, `GET /api/v0/secrets-iam/privilege-posture-observations`, `GET /api/v0/secrets-iam/secret-access-paths`, `GET /api/v0/secrets-iam/posture-summary`, and `GET /api/v0/vault/inventory` for shared-key callers locally through the pinned coreserve library mux over the findings reader pool below; `posture-summary` also reads the graph through the shared `ESHU_API_GRAPH_READ_*` adapter (its S3 grant-posture section). Anything else leaves every secrets/IAM and Vault route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On without a probed reader, every flipped route answers the local not-configured 503; on without a configured graph, `posture-summary` alone answers that 503. An invalid graph configuration refuses the boot under this flag. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_DOCUMENTATION_COMPUTE` (env) | No | off | Documentation local compute (`eshu-hq/eshu-api#213`–`#218`, plus Goal 5 `#12264` documentation search, dark by default; census `docs/internal/decisions/documentation-census.md`). `1` or `true` (any case, trimmed) serves `GET /api/v0/documentation/evidence-packets/{packet_id}/freshness`, `GET /api/v0/documentation/facts`, `GET /api/v0/documentation/findings`, `GET /api/v0/documentation/findings/count`, `GET /api/v0/documentation/findings/inventory`, `GET /api/v0/documentation/findings/{finding_id}/evidence-packet`, and `GET /api/v0/documentation/search` (and the slash spellings their D4/Goal 5 registrations own) for shared-key callers locally through the pinned coreserve library mux over the findings reader pool below; anything else leaves every documentation route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On without a probed reader, every flipped route answers the local not-configured 503. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). `findings/count` and `findings/inventory` copy core's answers byte for byte, including their lack of a generation predicate (they count superseded generations the list route hides); that is an upstream fix, not this lane's. See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_IAC_COMPUTE` (env) | No | off | IaC local compute (`eshu-hq/eshu-api#230`, `#411`–`#414`, plus `go/coreserve v0.9.11` Terraform catalog `#12225`/`#12342`, plus `eshu/go 527a1f832f68` replatforming posture `#12834`; findings drive, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/iac/resources`, `POST /api/v0/iac/unmanaged-resources`, `POST /api/v0/iac/management-status`, `POST /api/v0/iac/management-status/explain`, `POST /api/v0/iac/terraform-import-plan/candidates`, `GET /api/v0/terraform/providers`, `GET /api/v0/terraform/modules`, `GET /api/v0/replatforming/posture`, and `GET /api/v0/replatforming/rogue-resources` for shared-key callers locally through the pinned coreserve library mux over the findings reader pool below; resources also reads the graph through the shared `ESHU_API_GRAPH_READ_*` runtime, which this flag opens, and the two replatforming posture routes read only the graph (`needsDB=false`), so they serve even before the reader pool probes ready. `POST /api/v0/iac/dead` is switched independently by `ESHU_API_IAC_DEAD_COMPUTE` below. Anything else leaves those nine IaC/Terraform/replatforming routes failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. These routes sit inside the shared-key gate: without `ESHU_API_UNIFIED_AUTH=1` every other credential fails closed locally with `401`. On without a probed reader every PG-legged flipped route answers the local not-configured 503; on without the graph, resources and the two replatforming posture routes do. See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_IAC_DEAD_COMPUTE` (env) | No | off | Dead-IaC local compute (`eshu-hq/eshu-api#410`, findings drive, dark by default; gate `docs/internal/decisions/iac-census-dead-gate.md`). `1` or `true` (any case, trimmed) serves `POST /api/v0/iac/dead` (and `/api/v1/iac/dead`; trailing-slash `404` matches core) for shared-key callers locally through the pinned `coreserve` v0.9.4 library mux (parent `31b6dc7a9fb7`, `#12198` streaming dead-IaC reachability) over the shared findings reader pool below with zero core calls and zero Neo4j contact (`needsGraph=false`, never reads `ESHU_API_GRAPH_READ_*`). Anything else leaves `POST /api/v0/iac/dead` failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot inside `RequireAuth` (every other credential without `ESHU_API_UNIFIED_AUTH=1` fails closed with `401`). G1–G8 passed at `go/coreserve v0.9.3` (staging-ready: G5 peak RSS `0.167 GiB`–`0.288 GiB <= 1.5 GiB`; at `MAX_CONNS=4`, G2 victim p95 `1.062x–1.383x <= 1.50x`, G3 wait `0.020x–0.209x <= 0.50x`, G4 `0` errors across `1,178,805` victim + `1,745` dead requests, G6 cancel `30–38 µs` / `0` extra statements, G7 CPU `<= 201 ms`, G8 `584 <= 600` statements). When on with a configured `ESHU_API_FINDINGS_READ_DSN`, `ESHU_API_FINDINGS_READ_MAX_CONNS` MUST be at least `4` (otherwise boot is refused); unset DSN still boots degraded (`db_ready=false`) answering local `503`. Rollback is unsetting this flag (zero data migrates). See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_TERRAFORM_DRIFT_COMPUTE` (env) | No | off | Terraform config-vs-state drift local compute (`eshu-hq/eshu-api#444`, findings drive, dark by default; census `docs/internal/decisions/terraform-drift-census.md`). `1` or `true` (any case, trimmed) serves `POST /api/v0/terraform/config-state-drift/findings` (and its `/api/v1` alias) for shared-key callers locally through the pinned coreserve library mux over the shared findings reader pool below (`+0` pool connections, `+0` grants: reads only a strict subset of `iacGrants` over `public.fact_records` and `public.ingestion_scopes`). Reads PostgreSQL only and never touches `ESHU_API_GRAPH_READ_*` or opens Neo4j. Anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On without a probed findings reader pool, it answers the local not-configured 503 (not invoking a nil-DB library mux). Foreign credentials (`Bearer` non-key tokens and browser session cookies) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less calls and junk cookies keep `401`. Rollback is unsetting this flag (zero data migrates). See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` (env) | No | off | AWS runtime-drift findings local compute (`eshu-hq/eshu-api#369`, findings drive, dark by default; census `docs/internal/decisions/aws-runtime-drift-census.md`). `1` or `true` (any case, trimmed) serves `POST /api/v0/aws/runtime-drift/findings` (and its trailing-slash twin, which the library 404s like core) for shared-key callers locally through the pinned coreserve library mux over the shared findings reader pool below with zero core calls; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. PG-only (zero PG grant delta over the existing `internal/findingsread.Grants` union, zero Neo4j dependency): enabling this flag alone never loads or opens the `ESHU_API_GRAPH_READ_*` runtime, and an unready graph never 503s this route. On without a probed reader (`ESHU_API_FINDINGS_READ_DSN`), answers the local not-configured 503 (failing closed locally, never a nil-DB panic). Foreign credential classes (non-key Bearers, session cookies) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). See [Findings lanes](#findings-lanes-pr1) |
| `ESHU_API_FINDINGS_READ_DSN` (env, secret) | Only with a findings, investigations drift, or semantic compute flag on | empty | Findings reader DSN (findings drive PR1, reused by Wave 2D investigations drift packet `#241` and lazily reused via `b.findingsReader.source()` by Wave 2 semantic evidence lanes `#274`/`#275`), read only when one of the six findings flags above or `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` is on, or when `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` / `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` is on (with `ESHU_API_KEY` set); one primary-pinned pool (`findings_read`, `"findings read"` store spans) gives the shared findings and investigations drift (`#241`) library muxes their Postgres handle for the documentation, secrets/IAM, IaC (including `#410` dead-IaC), Terraform config-vs-state drift, AWS runtime-drift, and investigations drift packet (`#241`) families and is lazily shared at `+0` grants / `+0` `poolbudget` terms with the Wave 2 semantic evidence mux (which reads a strict subset of `DocumentationGrants`; `docs/internal/decisions/semantic-census.md`). Connect as a non-superuser primary role (suggested `eshu_api_findings_read`) holding the census grants plus the schema probe rows (`docs/internal/decisions/secrets-iam-census.md`, `docs/internal/decisions/documentation-census.md`, `docs/internal/decisions/iac-census.md`, `docs/internal/decisions/terraform-drift-census.md`, `docs/internal/decisions/aws-runtime-drift-census.md`, `docs/internal/decisions/semantic-census.md`, `internal/findingsread.Grants`, `public` only: the column union of the secrets/IAM, documentation, and IaC manifests — 112 columns across 12 tables: 11 `fact_records` (including `domain_family` at `go/coreserve v0.9.23`), 6 `ingestion_scopes` (including `scope_kind`), 4 `scope_generations`, 9 `infra_resource_entities`, 1 `infra_resource_entity_dirty_repos`, 13 `iac_reachability_rows`, 3 `content_files` (`content`, `relative_path`, `repo_id` ONLY — never `artifact_type`, `commit_sha`, `content_hash`, `content_lower`, `language`, or `line_count`), 2 `relationship_generations`, 6 `resolved_relationships`, 15 `terraform_module_declarations`, 17 `terraform_provider_declarations`, and 25 `vault_inventory_current` (non-secret structural columns only; `fencing_token`, `bound_service_accounts`, and `updated_at` stay ungranted; `#12262`/`#12264`)). The census includes `fact_records.payload` (reducer secrets/IAM posture facts, documentation findings, packets, and facts, AWS runtime drift findings, Terraform config-vs-state drift findings, semantic code hints and documentation observations, and Terraform content-entity facts), `ingestion_scopes.payload`, `iac_reachability_rows`, and bounded `content_files.content`, so provision the role knowing it can read them. A missing documentation grant can fail silently: without `ingestion_scopes.source_key`, `facts?repo=` still answers 200 with a different body, so grant the whole manifest. **Session TimeZone:** documentation `observed_at` values are rendered by PostgreSQL in the session `TimeZone`, and neither core nor this pool sets one, so it comes from the DSN `timezone` parameter, `PGTZ`, the role or database default, or the server default, in that order. This role is not core's, so a role-level `ALTER ROLE ... SET timezone` on core's role does not carry over: make the reader resolve the same zone as core (for example the same `timezone=` DSN parameter on both) or the flipped documentation routes answer different offsets than core. Provision exactly that set; the boot probe is at-least only on sufficiency and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** a later family PR widens the census, and a role not yet re-granted then probes incompatible and keeps every findings, `#241`, and semantic route on the local 503 until it is re-granted and the process restarted. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves every flipped findings, `#241`, or semantic route on the local 503. On an enforcement-configured boot an unparseable value refuses the boot without echoing it; with no enforcement source (or empty `ESHU_API_KEY` on the semantic lanes) the lane returns before the reader is read |
| `ESHU_API_FINDINGS_READ_MAX_CONNS` (env) | No (`>= 4` required when `ESHU_API_IAC_DEAD_COMPUTE` is on and DSN is set) | `2` | Per-replica findings reader pool ceiling, from `2` (`4` minimum enforced at boot when `ESHU_API_IAC_DEAD_COMPUTE` is on and `ESHU_API_FINDINGS_READ_DSN` is configured) to the primary's `max_connections`; it joins the joint primary-line check as the twelfth term, after the repositories reader and before the package-registry reader pool (the thirteenth term), the content reader pool (the fourteenth term), the semantic search reader pool (the fifteenth term), the work-item evidence reader pool (the sixteenth term), the service-catalog reader pool (the seventeenth term), Wave 2's manifest reader pool (the eighteenth term via `reservePrimaryLinePool`), Wave 2's correlations reader pool (the nineteenth term via `reservePrimaryLinePool`), Wave 2's incident reader pool (the twentieth term via `reservePrimaryLinePool`), the codeowners reader pool (the twenty-first term), and the compare reader pool below (the twenty-second and final term; share 124 per replica; raising to 4 adds `+2` over the `2` default and fits inside the 124 share). The pool is shared by the documentation, secrets/IAM, IaC, Terraform drift, AWS runtime-drift, investigations drift packet (`#241`), and Wave 2 semantic evidence (`#274`/`#275`, `+0` connections; see `ESHU_API_FINDINGS_READ_DSN` above) families, so a slow family can queue the others. On an enforcement-configured boot, set without the DSN or out of range (or `< 4` with `ESHU_API_IAC_DEAD_COMPUTE` on and DSN set) refuses the boot; with no enforcement source the lane returns before the reader is read, so this value cannot refuse that boot |
| `ESHU_API_PACKAGE_REGISTRY_COMPUTE` (env) | No | off | Package registry local compute (`eshu-hq/eshu-api#69`, issues #248-#254, dark by default). `1` or `true` (any case, trimmed) enables the lane for the seven `GET /api/v0/package-registry/*` routes; all seven routes are flipped; they are `GET /api/v0/package-registry/packages/count` (#252) and `GET /api/v0/package-registry/packages/inventory` (#253), both graph-only, `GET /api/v0/package-registry/packages` (#251), `GET /api/v0/package-registry/versions` (#254), and `GET /api/v0/package-registry/dependencies` (#249), each graph plus the reader pool for the empty-page collector readiness probe, and `GET /api/v0/package-registry/correlations` (#248), the reader pool for the correlation facts, the repository selector catalog, and the empty-page probe, plus the graph for the selector fallback, so it also needs the reader role re-granted for the #248 selector catalog columns (see the DSN row), and `GET /api/v0/package-registry/dependency-chains` (#250), the reader pool for the consumption and publisher correlation reads and the repository selector catalog, plus the graph for the selector fallback, with no readiness probe and no grant beyond #248's; every flipped route requires both the graph source and a probed pool and is served locally for shared-key callers. Every package-registry route is now flipped, so the family answers locally behind the flag and nothing in it forwards when the flag is on. Anything else leaves every package-registry route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. On, the lane builds a pinned coreserve library mux only when both the graph source (`ESHU_API_GRAPH_READ_*`, shared with the other lanes) and the package-registry reader pool are present and the pool's role probes compatible; a missing piece leaves every flipped route on the local 503, not a mux with a missing dependency. Each leaf's flip is what turned a missing piece into the local 503, so all seven (`packages/count`, `packages/inventory`, `packages`, `versions`, `dependencies`, `dependency-chains`, and `correlations`) answer the local 503 for a missing piece. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback is unsetting this flag; no data migrates. See `docs/internal/decisions/package-registry-census.md` |
| `ESHU_API_PACKAGE_REGISTRY_READ_DSN` (env, secret) | Only with the package-registry compute flag on | empty | Package-registry reader DSN (`eshu-hq/eshu-api#69`, issues #248-#254), read only when `ESHU_API_PACKAGE_REGISTRY_COMPUTE` is on; one primary-pinned pool gives the library mux its Postgres handle (the correlation store, the collector-readiness store, and the Content catalog the repository selector reads). Connect as a non-superuser primary role (suggested `eshu_api_package_registry_read`) holding the census grants plus the schema probe rows (`internal/packageregistryread.Grants`, `public` only, 18 columns across 4 tables): column-level `SELECT` on `fact_records` (including `domain_family` at `go/coreserve v0.9.23` for partition pruning and `payload`, so the role can read fact payloads), `ingestion_scopes` (`active_generation_id`, `payload`, `scope_id`, `scope_kind`; `payload` holds repository catalog metadata such as names, paths, and remote URLs), `scope_generations`, and `collector_instances`. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** #248 added `ingestion_scopes.payload` and `ingestion_scopes.scope_kind` to the census for the selector catalog, so a role granted from the earlier vehicle manifest probes `incompatible`; re-grant the role before enabling this build, because an incompatible probe leaves the whole lane (all seven flipped routes, the graph-only two included, since the mux is built only over a compatible pool) on the local 503 until the role is re-granted and the process restarted. A superuser, a standby, or a read-only primary is refused at connect. Unset leaves every flipped route on the local 503 (all seven: `packages/count`, `packages/inventory`, `packages`, `versions`, `dependencies`, `dependency-chains`, and `correlations`). On an enforcement-configured boot an unparseable value refuses the boot without echoing it |
| `ESHU_API_PACKAGE_REGISTRY_READ_MAX_CONNS` (env) | No | `2` | Per-replica reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the thirteenth term with the auth, admin writer, delta-union reader, collector-failure reader, supply-chain reader, supply-chain suppression writer, code-flow reader, code-content reader, status reader, impact reader, repositories reader, and findings reader pools, ahead of the content reader pool (fourteenth term), the semantic search reader pool (fifteenth term), the work-item evidence reader pool (sixteenth term), the service-catalog reader pool (seventeenth term), Wave 2's manifest reader pool (eighteenth term via `reservePrimaryLinePool`), Wave 2's correlations reader pool (nineteenth term via `reservePrimaryLinePool`), Wave 2's incident reader pool (twentieth term via `reservePrimaryLinePool`), the codeowners reader pool (twenty-first term), and the compare reader pool (twenty-second and final term; share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults the twenty-two demand 71, leaving 53 per replica to spare). On an enforcement-configured boot, set without the DSN or out of range refuses the boot; with no enforcement source the lane returns before the reader source is ever read, so this value is not examined |
| `ESHU_API_DEPENDENCIES_COMPUTE` (env) | No | off | Dependencies local compute (`eshu-hq/eshu-api#212`, epic `#69`, dark by default). `1` or `true` (any case, trimmed) serves `GET /api/v0/dependencies` (and `/api/v1/dependencies` via the v1 alias) for shared-key callers locally through the pinned coreserve library mux (`DB: nil`, empty `Getenv` allowlist, `GovernanceAudit: nil`, `Profile: production`, `GraphBackend: neo4j`) over the shared graph adapter (`ESHU_API_GRAPH_READ_*`; zero PostgreSQL pools, zero `poolbudget` delta); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and touches no graph configuration. Read once at boot. On without an enforcement source (empty `ESHU_API_KEY` and no scoped-token file) logs one error, opens no graph, and leaves the lane unmounted. On without `ESHU_API_GRAPH_READ_URI` boots degraded (`graph_ready=false`) and answers the local 503 (failing closed locally); an invalid graph config refuses the boot under this flag. Foreign credential classes (scoped Bearer, OIDC, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep the standing dest 401. All 14 sibling `w8bNarrowWave` routes are untouched by this flag. Live flag-ON enablement is gated on recorded owner sign-off extending the shared graph-read credential to this route and live Neo4j proof (dark merge needs no consent: flag OFF opens no graph driver). Rollback is unsetting this flag, with no data migration. See `docs/internal/decisions/dependencies-census.md` |
| `ESHU_API_CONTENT_FILES_READ_COMPUTE`, `ESHU_API_CONTENT_FILES_LINES_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_READ_COMPUTE`, `ESHU_API_CONTENT_FILES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE`, `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE`, `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE` (env) | No | off | Content local compute (`eshu-hq/eshu-api#400`-`#406`, epic #69, dark by default), one flag per content `POST`. `1` or `true` (any case, trimmed) on a route whose leaf has merged (today all seven: files read, files lines, entities read, files search, entities search, dockerfile-installs search and php-config search; proofs for the last two in `contracts/content-search-dockerfile-php-compute.md`) serves that route for shared-key callers locally through the pinned coreserve library mux over the content reader pool below, with zero core-origin HTTP calls. Anything else leaves every content route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; while all seven are off nothing else is read and no pool opens. Any one on with a valid local embedder value, a blank or `production` `ESHU_QUERY_PROFILE`, a shared key and a set `ESHU_API_CONTENT_READ_DSN` opens the shared pool; the shared mux is built only after the boot probe reports the role compatible. With a flag on: an `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` other than unset, `hash`, `local_hash`, or `auto_hash` refuses the boot (the only variable the mux mirrors); an `ESHU_QUERY_PROFILE` in eshu-api's environment that is neither blank nor `production` (trimmed) refuses the boot (the mux answers as `production` and never reads the variable; core-api must also run `production`, an enablement condition eshu-api cannot check); `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` is never passed to the mux, and only when it is non-empty while the embedder is unset or blank does it turn flipped ON files and entities search routes into the local 503, with one error log (with `hash`, `local_hash`, or `auto_hash` both searches are served; the remedy for the refused case is `auto_hash` on both deployments); no reader DSN or a probe that does not pass leaves every flipped on route on the local 503. With no shared key nothing opens and every content route answers 401 to every caller, flipped or not. With a shared key, scoped tokens, OIDC bearers, and session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); the local mux performs no identity lookup for the shared key, so its answers differ from core's while core's identity store is unavailable or erroring, or when the shared key is also an issued scoped token (the #69 carve-out). `ESHU_CONTENT_SEARCH_BUDGET_MS` is not wired (core-api does not apply it either). Live enablement is blocked: no content search flag (files, entities, dockerfile-installs, PHP-config) goes on in any environment until eshu-api `main` pins a `go/coreserve` tag whose parent contains the eshu-hq/eshu#12063 fix, that bump removes any log carve-out section and its test, and the deployed build's boot probe answers compatible against the target database's migration ledger ([ruled condition](../../contracts/content-search-files-entities-compute.md#live-enablement)). At the coreserve v0.8.2 pin the pin and removal parts of that condition are met; once the bump is on eshu-api `main`, only the deployed boot probe remains. Latency and pool condition: before any content flag goes on live, record on #69 the chosen `ESHU_API_CONTENT_READ_MAX_CONNS` with pool-budget arithmetic showing it fits after the read-only re-census, and a harness run at that ceiling, at expected peak concurrent content callers per replica, on a representative corpus, giving local-path p50/p95 and reader `WaitCount`/`WaitDuration` per operation (any prior relay-path comparison in the original ruling is historical pre-P8, since P8 deleted the outbound core HTTP relay; [ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563)). |
| `ESHU_API_CONTENT_READ_DSN` (env, secret) | Only with a content compute flag on | empty | Content reader DSN (`eshu-hq/eshu-api#400`-`#406`), read only when a content compute flag is on and a shared key is configured; one primary-pinned pool (`search_path=public`) gives the content library mux its Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_content_read`) holding `internal/contentread.Grants` (`docs/internal/decisions/content-census.md`): `USAGE` on `public`; column `SELECT` on `content_files`, `content_entities`, `ingestion_scopes`, and `content_substring_index_state`; `EXECUTE` on `eshu_require_content_substring_indexes_ready()`, `eshu_content_substring_indexes_valid()`, and `eshu_require_content_lower_trgm_index_ready()`. The role reads indexed source text (`content_files.content`, `content_entities.source_cache`). Provision exactly that set — least-privilege is the provisioning instruction — but know the boot probe is at-least only on sufficiency — it proves the role holds every census grant — and not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. The boot probe judges every row, `EXECUTE` included, so a `REVOKE ... FROM PUBLIC` on a readiness function probes incompatible. A superuser, a standby, or a read-only primary is refused at connect. Unset, or any probe verdict other than compatible, leaves every flipped on content route on the local 503 until the role is fixed and the process restarted. An unparseable value refuses the boot without echoing it. The primary-line pool-budget condition is cleared for ops-qa by the 2026-12-05 re-census (71 of 124 per replica across all twenty-two primary-line defaults, 53 spare; ops-prod remains uncensused); live enablement still waits on the deployed boot probe and the ruled latency/pool harness run |
| `ESHU_API_CONTENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica content reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the fourteenth term with the thirteen pools above, after the package-registry reader and ahead of the semantic search reader pool (fifteenth term), the work-item evidence reader pool (sixteenth term), the service-catalog reader pool (seventeenth term), Wave 2's manifest reader pool (eighteenth term via `reservePrimaryLinePool`), Wave 2's correlations reader pool (nineteenth term via `reservePrimaryLinePool`), Wave 2's incident reader pool (twentieth term via `reservePrimaryLinePool`), the codeowners reader pool (twenty-first term), and the compare reader pool (twenty-second and final term; share 124 per replica under the 2026-12-05 ops-qa re-census; at full sibling defaults all twenty-two demand 71, leaving 53 per replica to spare). Set without the DSN, or out of range, refuses the boot when a content flag is on and a shared key is configured |
| `ESHU_API_SEMANTIC_SEARCH_COMPUTE` (env) | No | off | Semantic search local compute (`eshu-hq/eshu-api#441`, dark by default; census `docs/internal/decisions/semantic-search-census.md`, contract `contracts/semantic-search-compute.md`). `1` or `true` (any case, trimmed) serves `POST /api/v0/search/semantic` (and its trailing-slash twin, which the pinned `coreserve` mux answers `404` matching core's exact-path mount) locally for shared-key callers through the pinned `coreserve` library mux over `internal/searchread`; anything else fails closed locally via `serveW8aTerminated` (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read and no pool opens. On with a valid local embedder (`""`, `hash`, `local_hash`, or `auto_hash`, trimmed, case-sensitive), a blank or `production` `ESHU_QUERY_PROFILE`, and a shared key: an invalid embedder or non-production `ESHU_QUERY_PROFILE` refuses boot; non-empty `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` without a local embedder logs one error at boot and blocks the lane with a uniform local `503` across every mode (`keyword`, `hybrid`, `semantic`) with zero mux/pool/HTTP egress; unset `ESHU_API_SEARCH_READ_DSN` or a failed/non-compatible role probe leaves the route on local `503`, not invoking `coreserve.NewCoreServeMux` on a nil/unready pool. Only `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` is mirrored into `CoreServeDeps.Getenv`; provider profile JSON, profile IDs, source policies, and credentials are withheld. local handler timeout (`30s`) returns retryable `503` with `Retry-After: 1` when the library has written nothing (any status written by the pinned library on context deadline, such as `500`, passes through unchanged with no `Retry-After`). Shared-key identity lookup stays unperformed (the `#69` carve-out); foreign tokens and browser cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset this flag and restart |
| `ESHU_API_SEARCH_READ_DSN` (env, secret) | Only with `ESHU_API_SEMANTIC_SEARCH_COMPUTE` on | empty | Semantic search reader DSN (`eshu-hq/eshu-api#441`), read only when `ESHU_API_SEMANTIC_SEARCH_COMPUTE` is on, embedder/profile checks pass, a shared key is set, and the provider-profiles block guard did not trip. One primary-pinned pool (`search_path=public`) gives the pinned `coreserve` mux its Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_search_read`) holding `internal/searchread.Grants` (`USAGE` ON SCHEMA `public` plus column-level `SELECT` across the 10 census tables, including 64-way hash-partitioned `eshu_search_index_terms` (`relkind='p'`) and `pg_catalog.jsonb` `document`/`payload` columns). `searchread.Probe` inspects `pg_catalog` only and never reads `eshu_schema_migrations`. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_SEARCH_READ_MAX_CONNS` (env) | No | `2` | Per-replica semantic search reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the joint primary-line check as the fifteenth term (validating the 15-term prefix of 57) after the content reader pool and ahead of the work-item evidence reader pool (sixteenth term), the service-catalog reader pool (seventeenth term), Wave 2's manifest reader pool (eighteenth term via `reservePrimaryLinePool`), Wave 2's correlations reader pool (nineteenth term via `reservePrimaryLinePool`), Wave 2's incident reader pool (twentieth term via `reservePrimaryLinePool`), the codeowners reader pool (twenty-first term), and the compare reader pool (twenty-second and final term; share 124 per replica under the 2026-12-05 ops-qa re-census; full 22-term default demand is 71, leaving 53 per replica to spare). Setting without `ESHU_API_SEARCH_READ_DSN` or out of range refuses boot when the lane opens the reader pool |
| `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` (env) | No | off | Work-item local compute (`eshu-hq/eshu-api#313`, plus Goal 5 `#12264` read-model routes, dark by default). `1` or `true` (any case, trimmed) serves `GET`/`HEAD /api/v0/work-items/evidence`, `GET`/`HEAD /api/v0/work-items`, and `GET`/`HEAD /api/v0/work-items/{work_item_key}` for shared-key callers locally over `ESHU_API_WORK_ITEMS_READ_DSN` via `coreserve.NewCoreServeMux` (`Graph = nil`, `GovernanceAudit = nil`, `Profile = production`, `Governance` from `ESHU_GOVERNANCE_*`, `supplyChainChain` with `DB: nil`), with zero core-origin HTTP calls. Trailing-slash spellings reach the pinned `coreserve` mux and answer `404` matching core's exact-path mounts; for shared-key callers, `GET`/`HEAD` subpaths beyond `/` (e.g. `/extra`) answer `404` locally with zero library and zero core contact; foreign credentials (scoped/OIDC bearer, browser session cookies) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) never invoke the local library and fail closed locally. Requires `ESHU_QUERY_PROFILE` blank or `production`; with empty `ESHU_API_KEY` nothing opens even if `ESHU_SCOPED_TOKENS_FILE` is set (`w8bNarrowReadGate` answers `401` to every caller); missing/incompatible DSN leaves the routes on permanent local `503` without `Retry-After`; retryable `503` with `Retry-After: 1` applies only when the `30s` request budget expires with nothing written by the library, while any status written by the pinned library on context deadline (for example `500`) passes through unchanged with no `Retry-After`. Rollback is unsetting this flag. #69 shared-key identity-lookup / zero-audit carve-out: no PostgreSQL identity-token lookup runs locally and no governance-audit row is appended, so parity excludes (1) identity store unavailable (`503` + `DecisionUnavailable` on core), (2) other identity-store error (`401` + denial row on core), and (3) shared key also issued as a scoped token; pre-live-enablement checks (owner acceptance, token-hash absence in DB and `ESHU_SCOPED_TOKENS_FILE`, operator alerting confirmation, matching `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE`) are required before turning the flag on live. See `docs/internal/decisions/work-items-census.md` and `contracts/work-items-compute.md` |
| `ESHU_API_WORK_ITEMS_READ_DSN` (env, secret) | Only with `ESHU_API_WORK_ITEMS_EVIDENCE_COMPUTE` on | empty | Work-item reader DSN (`eshu-hq/eshu-api#313`, widened for Goal 5 `#12262`/`#12264`). Connect as a non-superuser primary role (suggested `eshu_api_work_items_read`) holding `internal/workitemread.Grants`: `USAGE` on `public` and column `SELECT` on `fact_records` (10 cols, including `domain_family` at `go/coreserve v0.9.23`), `ingestion_scopes` (2 cols), `scope_generations` (3 cols), and `work_items_current` (29 cols, excluding bookkeeping columns `fencing_token` and `row_updated_at`) — 44 columns across 4 tables. **Grant before deploy:** an existing role must be granted the 29 `work_items_current` columns before rollout, or the boot probe reports `incompatible` and the lane serves its local 503. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions are refused at connect. When `ESHU_API_KEY` is empty, the boot returns before reading this value |
| `ESHU_API_WORK_ITEMS_READ_MAX_CONNS` (env) | No | `2` | Per-replica work-item reader pool ceiling, from `2` to the primary's `max_connections`; joins the primary-line check as the sixteenth term (validating the 16-term prefix of 59) after the semantic search reader and ahead of the service-catalog reader (seventeenth term), Wave 2's manifest reader (eighteenth term), Wave 2's correlations reader (nineteenth term), Wave 2's incident reader (twentieth term via `reservePrimaryLinePool`), the codeowners reader (twenty-first term), and the compare reader (twenty-second and final term; `PrimaryDefaultDemand() = 71` at full 22 defaults, `53` spare on the `124` share). Set without the DSN or out of range refuses the boot when enabled with a shared key; unread when `ESHU_API_KEY` is empty |
| `ESHU_API_SERVICE_CATALOG_COMPUTE` (env) | No | off | Service-catalog correlations local compute (`eshu-hq/eshu-api#276`, dark by default). `1` or `true` (any case, trimmed) serves exact `GET`/`HEAD /api/v0/service-catalog/correlations` for shared-key callers locally over `ESHU_API_SERVICE_CATALOG_READ_DSN` via `coreserve.NewCoreServeMux` (`Graph = nil`, `GovernanceAudit = nil`, `Profile = production`, `Governance` from `ESHU_GOVERNANCE_*`, `supplyChainChain` with `DB: nil`), with zero core-origin HTTP calls. Trailing-slash `GET`/`HEAD /api/v0/service-catalog/correlations/` reach the pinned `coreserve` mux and answer `404` matching core's exact-path mount; for shared-key callers, `GET`/`HEAD` subpaths beyond `/` (e.g. `/extra`) answer `404` locally with zero library and zero core contact; foreign credentials (scoped/OIDC bearer, browser session cookies) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); non-`GET`/non-`HEAD` methods (`POST`, `PUT`, `OPTIONS`) never invoke the local library and fail closed locally. Requires `ESHU_QUERY_PROFILE` blank or `production`; with empty `ESHU_API_KEY` nothing opens even if `ESHU_SCOPED_TOKENS_FILE` is set (`w8bNarrowReadGate` answers `401` to every caller); missing/incompatible DSN leaves the route on permanent local `503` without `Retry-After`; retryable `503` with `Retry-After: 1` applies only when the `30s` request budget expires with nothing written by the library, while any status written by the pinned library on context deadline (for example `500`) passes through unchanged with no `Retry-After`. Rollback is unsetting this flag. #69 shared-key identity-lookup / zero-audit carve-out: no PostgreSQL identity-token lookup runs locally and no governance-audit row is appended, so parity excludes (1) identity store unavailable (`503` + `DecisionUnavailable` on core), (2) other identity-store error (`401` + denial row on core), and (3) shared key also issued as a scoped token; pre-live-enablement checks (owner acceptance, token-hash absence in DB and `ESHU_SCOPED_TOKENS_FILE`, operator alerting confirmation, matching `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE`) are required before turning the flag on live. See `docs/internal/decisions/service-catalog-census.md` and `contracts/service-catalog-compute.md` |
| `ESHU_API_SERVICE_CATALOG_READ_DSN` (env, secret) | Only with `ESHU_API_SERVICE_CATALOG_COMPUTE` on | empty | Service-catalog correlations reader DSN (`eshu-hq/eshu-api#276`). Connect as a non-superuser primary role (suggested `eshu_api_service_catalog_read`) holding `internal/servicecatalogread.Grants`: `USAGE` on `public` and column `SELECT` on `fact_records` (8 cols, explicitly including `domain_family` at `go/coreserve v0.9.23` and `source_uri` so `local_descriptors` never silently degrades to `"unavailable"`), `ingestion_scopes` (4 cols, including `payload` and `scope_kind` for non-canonical repository slug matching), and `scope_generations` (3 cols). The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions are refused at connect. When `ESHU_API_KEY` is empty, the boot returns before reading this value |
| `ESHU_API_SERVICE_CATALOG_READ_MAX_CONNS` (env) | No | `2` | Per-replica service-catalog reader pool ceiling, from `2` to the primary's `max_connections`; joins the primary-line check as the seventeenth term (validating the 17-term prefix of 61) after the work-item evidence reader and ahead of Wave 2's manifest reader (eighteenth term), Wave 2's correlations reader (nineteenth term), Wave 2's incident reader (twentieth term via `reservePrimaryLinePool`), the codeowners reader (twenty-first term), and the compare reader (twenty-second and final term; `PrimaryDefaultDemand() = 71` across 22 defaults, `53` spare on the `124` share). Set without the DSN or out of range refuses the boot when enabled with a shared key; unread when `ESHU_API_KEY` is empty |
| `ESHU_API_CODEOWNERS_COMPUTE` (env) | No | off | Codeowners ownership local compute (`eshu-hq/eshu-api#205`, epic #69, dark by default; Option 3A; widened at `go/coreserve v0.9.19` for `eshu#12459`/`#12460`/`#12463`). `1` or `true` (any case, trimmed) switches shared-key calls to `GET /api/v0/codeowners/ownership` and `POST /api/v0/ownership/resolve` (and their `/api/v1` aliases) to local computation through the pinned coreserve library mux over the shared `graphread.QueryRunner` (`ESHU_API_GRAPH_READ_*`) and the probed `internal/codeownersread` pool below, with zero core-origin HTTP calls. Anything else keeps the routes on `serveW8bNarrowTerminated` byte for byte and opens neither store. Read once at boot. ON builds the library mux only when BOTH `graphReady` and `dbReady` hold; a missing graph, unset DSN or non-compatible boot probe answers dest local `503` (no `Retry-After`) so the boxed-nil `ServiceCatalogCorrelationStore` `500` in pinned `serve_router.go` is unreachable. Each local call runs under the 30 s `CodeownersRequestBudget` and answers dest local `503` with `Retry-After: 1` if the budget expires before headers are written. Foreign credential classes (non-key Bearer, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401`. Rollback is unsetting this flag; no data migrates. See `docs/internal/decisions/codeowners-census.md` |
| `ESHU_API_CODEOWNERS_READ_DSN` (env, secret) | Only with `ESHU_API_CODEOWNERS_COMPUTE` on | empty | Codeowners reader DSN (`eshu-hq/eshu-api#205`), read only when `ESHU_API_CODEOWNERS_COMPUTE` is on and an enforcement source is configured; one primary-pinned pool (`search_path=public`, spans labeled `"codeowners read"`) gives the codeowners library mux its Postgres handle for `ListServiceCatalogCorrelationsQuery`, `ListServiceCatalogCorrelationsBatchQuery`, and `ContentReader` repository-catalog selector lookups (`ListRepositories`, `MatchRepositories`). Connect as a non-superuser primary role (suggested `eshu_api_codeowners_read`) holding `internal/codeownersread.Grants`: `USAGE` on `public` plus column-level `SELECT` on 18 columns across 3 tables (`fact_records`: `domain_family, fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id, source_system, source_uri` — `go/coreserve v0.9.23` adds `domain_family` for service-catalog correlation pruning and `observed_at, source_system, source_uri` for `#12977` Leg 1b Terraform-state ARN ownership fallback; `ingestion_scopes`: `active_generation_id, collector_kind, payload, scope_id, scope_kind` — `go/coreserve v0.9.24` adds `collector_kind` for the Leg 1b git-scope fence, so an existing role upgrading needs it granted before deploy — `go/coreserve v0.9.19` (`eshu#12460`/`#12463`) adds `payload` and `scope_kind` for repository selector resolution, so an existing role upgrading from v0.9.18 needs `GRANT SELECT ("payload", "scope_kind") ON TABLE "public"."ingestion_scopes" TO "eshu_api_codeowners_read"` before deploy; `scope_generations`: `generation_id, scope_id, status`; 0 SQL functions). The boot probe checks `pg_catalog`, `has_schema_privilege`, `has_column_privilege`, and `pg_catalog.jsonb` on `fact_records.payload` and `ingestion_scopes.payload` (at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`) — table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted; no `eshu_schema_migrations` requirement). A superuser, standby, or read-only primary is refused at connect. Unset or a non-compatible probe leaves the route on dest local `503`. An unparseable value refuses the boot without echoing it |
| `ESHU_API_CODEOWNERS_READ_MAX_CONNS` (env) | No | `2` | Per-replica codeowners reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the twenty-first term (validating the twenty-one-term prefix of 69) after the content reader (fourteenth), semantic search reader (fifteenth), work-item evidence reader (sixteenth), service-catalog reader (seventeenth), Wave 2 manifest reader (eighteenth), Wave 2 correlations reader (nineteenth), and Wave 2 incident reader (twentieth), ahead of the twenty-second and final compare reader term below (`PrimaryDefaultDemand` = 71 of 124 per replica across all twenty-two consumers under the 2026-12-05 ops-qa re-census, leaving 53 spare; 894 of 1000 server connections on 1 + 1 replicas; 71 of 82 / 965 of 1000 at 2 + 1 replicas). Set without the DSN or out of range refuses the boot when `ESHU_API_CODEOWNERS_COMPUTE` is on and an enforcement source (shared key or scoped-token file) is configured |
| `ESHU_API_COMPARE_COMPUTE` (env) | No | off | Compare environments local compute (`eshu-hq/eshu-api#399`, epic #69, dark by default; Option A). `1` or `true` (any case, trimmed) switches shared-key calls to `POST /api/v0/compare/environments` (and its `/api/v1` alias) to local computation through the pinned coreserve library mux over the shared `graphread.QueryRunner` (`ESHU_API_GRAPH_READ_*`, default parent-first caller-deadline classification) and the probed `internal/compareread` pool below, with zero core-origin HTTP calls. Anything else keeps the route on `serveCompareTerminated` byte for byte and opens neither store. Read once at boot. ON builds the library mux only when BOTH `graphReady` and `dbReady` hold; two distinct local `503` shapes apply: (1) permanent unconfigured `503` (no `Retry-After`, zero core hits) when library is nil, `!graphReady`, or `!dbReady` (closing both the nil-Neo4j panic trap and the silent nil-DB `inferred` -> `unsupported` downgrade trap in pinned `CompareHandler`), and (2) retryable budget-expiry `503` with `Retry-After: 1` (`outcome="local_retryable_503"`) if the 30 s `CompareRequestBudget` expires before the library writes headers. Foreign credential classes (non-key Bearer, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401`. Live-enablement preconditions: (1) provision `eshu_api_compare_read` with `internal/compareread.Grants()` before setting `ESHU_API_COMPARE_READ_DSN` (grant first, deploy second), (2) ops-qa pool budget cleared (`71` of `124`, spare `53`; ops-prod remains uncensused), (3) recorded owner graph-read consent before flag-ON live enablement (`internal/graphread/doc.go`), (4) flag-ON live proof confirming zero core-origin calls plus both `eshu-api` PostgreSQL (`"compare read"`) and graph store spans. Rollback is unsetting this flag; no data migrates. See `docs/internal/decisions/compare-census.md` |
| `ESHU_API_COMPARE_READ_DSN` (env, secret) | Only with `ESHU_API_COMPARE_COMPUTE` on | empty | Compare reader DSN (`eshu-hq/eshu-api#399`), read only when `ESHU_API_COMPARE_COMPUTE` is on and an enforcement source is configured; one primary-pinned pool (`search_path=public`, spans labeled `"compare read"`) gives the compare library mux its Postgres handle for `ListStatement` and `GetFileStatement` in `service.LoadServiceQueryEvidence`. Connect as a non-superuser primary role (suggested `eshu_api_compare_read`) holding `internal/compareread.Grants()`: `USAGE` on `public` plus column-level `SELECT` on 8 columns of `public.content_files` (`artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id`; explicitly omitting `content_lower` and every other table; 0 SQL functions). The boot probe uses PG 18 OID-based `pg_catalog` joins (`has_schema_privilege(n.oid, 'USAGE')`, `has_column_privilege(rel.relid, a.attnum, 'SELECT')`; at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`) — table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted; no `eshu_schema_migrations` requirement). A superuser, standby, or read-only primary is refused at connect. Unset or a non-compatible probe leaves the route on permanent dest local `503` (no `Retry-After`). An unparseable value refuses the boot without echoing it |
| `ESHU_API_COMPARE_READ_MAX_CONNS` (env) | No | `2` | Per-replica compare reader pool ceiling, from `2` to the primary's `max_connections`; it joins the joint primary-line check as the twenty-second term (validating the twenty-two-term prefix of 71) ahead of the twenty-third and final services reader term (`PrimaryDefaultDemand` = 73 of 124 per replica across all twenty-three consumers under the 2026-12-05 ops-qa re-census, leaving 51 spare; 898 of 1000 server connections on 1 + 1 replicas; 73 of 82 / 971 of 1000 at 2 + 1 replicas). Set without the DSN or out of range refuses the boot when `ESHU_API_COMPARE_COMPUTE` is on and an enforcement source (shared key or scoped-token file) is configured |
| `ESHU_API_SERVICES_COMPUTE` (env) | No | off | Services Wave 1 local compute (`eshu-hq/eshu-api#277` `api-surface/endpoints`, `#278` `context`, `#279` `downstream-consumers`, `#281` `story`; epic #69, dark by default; `#280` `intelligence-report` routes independently via `leafbWaveTerminal` behind `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` on `go/coreserve v0.9.4`). `1` or `true` (any case, trimmed) switches shared-key calls on those four `/api/v0/services/{service_name}/*` routes (and their `/api/v1` aliases) to local computation through the pinned `coreserve.NewCoreServeMux` (`GraphBackend: GraphBackendNeo4j`, `Profile: production`, `Governance` from `ESHU_GOVERNANCE_*`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, filtered `Getenv`) over the shared `graphread.QueryRunner` (default parent-first caller-deadline classification) and the probed `internal/servicesread` pool below, with zero core-origin HTTP calls. Anything else keeps all four routes on `serveEntityTerminated` byte for byte and opens neither store. Read once at boot; other five `entityWave` entries and `#280` are untouched. ON builds the library mux only when BOTH `graphReady` and `dbReady` hold; two distinct local `503` shapes apply: (1) permanent unconfigured `503` (no `Retry-After`, zero core hits) when library is nil, `!graphReady`, or `!dbReady`, and (2) retryable budget-expiry `503` with `Retry-After: 1` (`outcome="local_retryable_503"`) if the 30 s `ServicesRequestBudget` expires before the library writes headers. Foreign credential classes (non-key Bearer, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401` with zero core contact. Carries the `#69` shared-key identity-lookup / zero-audit carve-out (`ScopedTokenResolver: nil`, `GovernanceAudit: nil`). Rollback is unsetting this flag; no data migrates. See `docs/internal/decisions/services-census.md` and `contracts/services-compute.md` |
| `ESHU_API_SERVICES_READ_DSN` (env, secret) | Only with `ESHU_API_SERVICES_COMPUTE`, `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`, or a consuming Wave 2 lane on | empty | Services reader DSN (`eshu-hq/eshu-api#277,#278,#279,#280,#281`), constructed lazily before `applyWaveComputeLanes` with zero DSN reads when OFF and read at most once per boot when `ESHU_API_SERVICES_COMPUTE` is on (with `ESHU_API_KEY`), `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` is on (with `ESHU_API_KEY`), or a consuming Wave 2 lane warms `b.servicesReader`; one primary-pinned pool (`search_path=public`, spans labeled `"services read"`) gives the services and `#280` library muxes their services/incidents Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_services_read`) holding `internal/servicesread.Grants()`: `USAGE` on `public` plus column-level `SELECT` on 265 columns across 23 relations (`content_files` 8 cols omitting `content_lower`, `content_file_references` 4, `content_substring_index_state` 2, `content_entities` 10, `ingestion_scopes` 8, `scope_generations` 3, `resolved_relationships` 12, `relationship_generations` 3, `fact_records` 17 including `domain_family` at `go/coreserve v0.9.23` and `stable_fact_key` for `#280` and omitting `schema_version`, `workflow_work_items` 5 for `ExplainContainerImageCandidate`, `SECURITY INVOKER` view `container_image_identity_current_supports` 33, plus underlay `container_image_identity_supports` 19 and `container_image_identity_scope_state` 13, `kubernetes_live_objects_current` 20 from `go/coreserve v0.9.14` for the story's `live_kubernetes` section, and `go/coreserve v0.9.18` (`eshu#12237`) adds `incidents_current` 22, `observability_assets_current` 23, and `pagerduty_entities_current` 19 for service-story observability & incident enrichment — an existing role upgrading from v0.9.17 needs `GRANT SELECT` on those three rows before deploy; the `eshu#12259` service-story supply-chain posture enrichment adds `sbom_components_current` 10, `security_scanning_alerts_current` 8, `supply_chain_impact_finding_supports` 12, and `go/coreserve v0.9.24` (`eshu#13052`/`#13063`, migrations 534/537) widens those to 9 (`provider`) and 13 (`known_exploited`) and adds `security_scanning_alert_coverage_current` 8, `scanner_image_result_fact_classifications` 3, and `scanner_image_result_fact_associations` 1; `go/coreserve v0.9.25` (`eshu#13107` / migration 545) retires the former `supply_chain_impact_finding_supports_backfill` 3 and `supply_chain_impact_finding_supports_dirty` 1 readiness grants) and `EXECUTE` on `eshu_content_substring_indexes_valid()` and `eshu_require_content_substring_indexes_ready()`. The boot probe checks PG 18 `pg_catalog` OIDs, `relkind` (`'v'` + `security_invoker=true` on the view, `'r'/'p'` on tables), `pg_catalog.jsonb` on JSONB columns, and function `EXECUTE` privilege (at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`) — table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted; no `eshu_schema_migrations` requirement). Superuser, standby, or read-only sessions are refused at connect. Unset or a non-compatible probe leaves enabled routes on permanent dest local `503` (no `Retry-After`). An unparseable value refuses the boot without echoing it |
| `ESHU_API_SERVICES_READ_MAX_CONNS` (env) | No | `2` | Per-replica services reader pool ceiling, from `2` to the primary's `max_connections`; joins the joint primary-line check as the twenty-third term after the compare reader, and is also validated jointly with `ESHU_API_SUPPLY_CHAIN_READ_MAX_CONNS` and all Wave 5 pools via `postServicesPrimaryLineTerms` when `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` opens both lazy readers. Set without the DSN or out of range refuses the boot when an active consumer with a shared key (`ESHU_API_KEY`) opens `b.servicesReader` |
| `ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE` (env) | No | off | Service intelligence report local compute (`GET /api/v0/services/{service_name}/intelligence-report`, `eshu-hq/eshu-api#280`, `leafbWave` family, epic #69, dark by default). `1` or `true` (any case, trimmed) switches shared-key `GET`/`HEAD` calls on that route (and its `/api/v1` alias; trailing slash or subtree rejects locally with `404`) to local computation through `coreserve.MountServiceIntelligenceReport` (`go/coreserve v0.9.4`, `GraphBackend: GraphBackendNeo4j`, `Profile: production`, filtered empty `Getenv`, `ReadImpactFromWinners` from `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` (unset defaults to `true` under `go/coreserve v0.9.4`; explicit `false` opts back into legacy mode), injected shared auth context via `coreserve.ContextWithSharedAuthContext`) over the shared `graphread.QueryRunner` (default parent-first caller-deadline classification), the probed `internal/servicesread` pool (`265` cols), and the probed `internal/supplyread` pool, with zero core-origin HTTP calls. Anything else keeps `#280` on `serveLeafBTerminated` byte for byte, reads ONLY this flag, and opens zero stores; `ESHU_API_SERVICES_COMPUTE` stays completely independent. When ON, mounts the library mux ONLY when ALL THREE readiness predicates hold (`servicesDBReady && supplyChainDBReady && graphReady`) — refusing `nil` stores to eliminate silent `SupplyChainDB: nil` fallback — and answers permanent local `503 backend_unavailable` (no `Retry-After`, zero core contact) when any store, `apiKey`, or `library` is missing, plus retryable `503` (`Retry-After: 1`, `outcome="local_retryable_503"`) if the `30 s` `ServiceIntelligenceReportRequestBudget` expires before headers are written. Non-blank `ESHU_QUERY_PROFILE` other than `"production"`, invalid `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`, invalid graph config, unparseable reader DSN, or `postServicesPrimaryLineTerms` pool-budget overflow (`services_read + supply_read > 124` even when `ESHU_API_SUPPLY_CHAIN_COMPUTE` is OFF) refuses boot. Foreign Bearer and session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); missing/junk credentials and empty `apiKey` keep `401` with zero core contact. Rollback: unset the flag. See `docs/internal/decisions/services-census.md` and `contracts/services-compute.md` |
| `ESHU_API_REPLATFORMING_COMPUTE` (env) | No | off | Local compute flag for the four replatforming endpoints under `w8aWave` (`GET /api/v0/replatforming/selectors` #256, `POST /api/v0/replatforming/ownership-packets` #435, `POST /api/v0/replatforming/plans` #436, `POST /api/v0/replatforming/rollups` #437; dark by default). `1` or `true` (any case, trimmed) routes shared-key callers through the locally pinned PG-only `coreserve.NewCoreServeMux` (`DB: reader.DB`, `Graph: nil`, `Profile: "production"`, `ESHU_GOVERNANCE_*`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, empty-allowlist `Getenv`), with zero Neo4j handles and zero core-origin HTTP calls. Anything else keeps all four routes on `serveW8aTerminated` byte for byte and opens no reader pool; every other `w8aWave` row stays untouched. Read once at boot; trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses the boot. With empty `ESHU_API_KEY`, nothing opens (`w8aReadGate` answers `401` externally while direct terminal calls fail closed with permanent local `503`). Unset `ESHU_API_REPLATFORMING_READ_DSN` or a non-compatible schema probe leaves `dbReady == false` so shared-key calls answer permanent local `503` (no `Retry-After`, preventing `coreserve`'s nil-DB panic); exceeding the 30 s `ReplatformingRequestBudget` before headers are written answers `local_retryable_503` with `Retry-After: 1`. Foreign credentials require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep `401` with zero core hits. Rollback: unset the flag; no schema changes migrate. See `docs/internal/decisions/replatforming-census.md` |
| `ESHU_API_REPLATFORMING_READ_DSN` (env, secret) | Only with `ESHU_API_REPLATFORMING_COMPUTE` on | empty | Replatforming reader DSN (`eshu-hq/eshu-api#69` Wave 2B: #256, #435, #436, #437), read only when `ESHU_API_REPLATFORMING_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured; one primary-pinned PostgreSQL pool (`search_path=public`, spans labeled `"replatforming read"`). Connect as a non-superuser primary role (suggested `eshu_api_replatforming_read`) holding `internal/replatformingread.Grants()`: `USAGE` on `public` plus column-level `SELECT` on 15 columns across 2 tables (`fact_records` 9 including `domain_family` at `go/coreserve v0.9.23`, `ingestion_scopes` 6; zero custom SQL functions, no `eshu_schema_migrations` probe). The boot probe verifies PG 18 `pg_catalog` OIDs, `relkind IN ('r', 'p')`, and `fact_records.payload` as `pg_catalog.jsonb`. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect; unset or failed probe leaves all four routes on permanent local `503`. An unparseable DSN refuses the boot without echoing it |
| `ESHU_API_REPLATFORMING_READ_MAX_CONNS` (env) | No | `2` | Per-replica replatforming reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the Wave 5 cumulative primary-line check via `postServicesPrimaryLineTerms` as the twenty-seventh primary-line consumer (`ReplatformingReadConns = 2`; 27-consumer prefix `81`, full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica on `1 + 1` replicas, leaving `37` spare / `926` of `1000` server connections; on `2 + 1` replicas `87 > 82` refuses at `1013 > 1000` while `82` passes at `998`). Set without `ESHU_API_REPLATFORMING_READ_DSN` or out of range refuses boot when `ESHU_API_REPLATFORMING_COMPUTE` is on and `ESHU_API_KEY` is non-empty |
| `ESHU_API_ENTITIES_COMPUTE` (env) | No | off | Entities family local compute (`eshu-hq/eshu-api#220` `GET /api/v0/entities/{entity_id}/context`, `#408` `POST /api/v0/entities/resolve`; epic #69, dark by default). `1` or `true` (any case, trimmed) switches shared-key calls on those two routes (and their `/api/v1` aliases) to local computation through `coreserve.NewCoreServeMux` (`GraphBackend: GraphBackendNeo4j`, `GraphDriven: false`, `Profile: production`, `Governance` from `ESHU_GOVERNANCE_*`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, empty `Getenv`) over the shared `graphread.QueryRunner` (`ForEntitiesLane()`, `graphread.EntitiesSpanName`, default parent-first caller-deadline classification) and the probed `internal/entityread` pool below, with zero core-origin HTTP calls. Anything else keeps both routes on `serveEntityTerminated` byte for byte and opens neither store. Read once at boot; remaining `entityWave` entries are untouched. ON validates `ESHU_QUERY_PROFILE` (`""` or `"production"`) and builds the library mux ONLY when BOTH `graphReady` and `dbReady` hold; with empty server `ESHU_API_KEY`, nothing opens (fail-closed unwired: `entityReadGate` answers `401` externally while direct terminal calls bypassing the gate fail closed with permanent local `503`). With a shared key configured, two distinct local `503` shapes apply: (1) permanent unconfigured `503` (no `Retry-After`, zero core hits) when library is nil, `!graphReady`, or `!dbReady` (preventing upstream silent nil-Neo4j / nil-Content fallback), and (2) retryable budget-expiry `503` with `Retry-After: 1` (`outcome="local_retryable_503"`) if the 30 s `EntitiesRequestBudget` expires before the library writes headers. Foreign credential classes require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401`. Carries the `#69` shared-key identity-lookup / zero-audit carve-out. Pre-live parity prerequisites: `ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`, and `ESHU_INFRA_SEARCH_KEY_READ` (off on core-api; empty `Getenv` keeps `startCoreInfraSearchKeyRead` off locally). Rollback is unsetting this flag; no data migrates. See `docs/internal/decisions/entities-census.md` and `contracts/entities-compute.md` |
| `ESHU_API_ENTITY_READ_DSN` (env, secret) | Only with `ESHU_API_ENTITIES_COMPUTE` on | empty | Entity reader DSN (`eshu-hq/eshu-api#220`, `#408`), read only when `ESHU_API_ENTITIES_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured; one primary-pinned pool (`search_path=public`, spans labeled `"entity read"`) gives the entities library mux its Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_entity_read`) holding `internal/entityread.Grants()`: `USAGE` on `public`, column-level `SELECT` on 22 columns across 4 tables (`content_entities` 10, `content_files` 7 omitting `content` and `content_lower`, `content_substring_index_state` 2, `ingestion_scopes` 3), and `EXECUTE` on `eshu_content_substring_indexes_valid()` and `eshu_require_content_substring_indexes_ready()` (no `eshu_schema_migrations` requirement). The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. The boot probe checks PG 18 `pg_catalog` OIDs, `relkind IN ('r', 'p')`, `pg_catalog.jsonb` on 2 JSONB columns (`content_entities.metadata`, `ingestion_scopes.payload`), and function `EXECUTE` privilege. Superuser, standby, or read-only sessions are refused at connect. Unset or a non-compatible probe leaves both routes on permanent dest local `503` (no `Retry-After`). An unparseable value refuses the boot without echoing it |
| `ESHU_API_ENTITY_READ_MAX_CONNS` (env) | No | `2` | Per-replica entity reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `postServicesPrimaryLineTerms` as the thirtieth and final consumer (`EntityReadConns = 2`; full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica under the 2026-12-05 ops-qa re-census, leaving `37` spare, `926` of `1000` server connections on `1 + 1` replicas; a hypothetical `2 + 1` surge share of `82` refuses all 30 defaults at `87` / `1013` of `1000` while `82` passes at `998`). Setting without the DSN or out of range refuses the boot when `ESHU_API_ENTITIES_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured |
| `ESHU_API_MANIFEST_COMPUTE` (env) | No | off | Repository manifest-dependencies local compute seam (`GET /api/v0/repository/manifest-dependencies`, `eshu-hq/eshu-api#268`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), while keyless/bad-key callers keep `401` and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_MANIFEST_READ_DSN` (env, secret) | Only with `ESHU_API_MANIFEST_COMPUTE` on | empty | Manifest reader DSN (`eshu-hq/eshu-api#268`), read only when `ESHU_API_MANIFEST_COMPUTE` is on and a shared key is configured; one primary-pinned pool (`search_path=public`, spans labeled `"manifest read"`) gives the manifest library mux its Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_manifest_read`) holding `internal/manifestread.Grants`: `USAGE` on `public` plus column-level `SELECT` on 4 tables / 31 columns (`fact_records` 17 including `domain_family` at `go/coreserve v0.9.24` (partition pruning on every manifest leg — an existing role upgrading needs `GRANT SELECT ("domain_family") ON TABLE "public"."fact_records" TO "eshu_api_manifest_read"` before deploy), `generation_retention_events` 2, `ingestion_scopes` 2, `scope_generations` 10). The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. A superuser, a standby, or a read-only primary is refused at connect. Unset or a non-compatible probe leaves the lane on the local 503; an unparseable value refuses the boot without echoing it |
| `ESHU_API_MANIFEST_READ_MAX_CONNS` (env) | No | `2` | Per-replica manifest reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the eighteenth term (18-term prefix `63` of `124` ahead of the nineteenth correlations reader term, twentieth incident reader term, twenty-first codeowners reader term, and twenty-second and final compare reader term; full 22-term default demand `71` of `124`, `53` spare, `894` of `1000` on 1+1 replicas, `965` of `1000` on 2+1 replicas). Setting without `ESHU_API_MANIFEST_READ_DSN` or out of range refuses boot when `ESHU_API_MANIFEST_COMPUTE` is on with a shared key |
| `ESHU_API_RUNTIME_DECLARATIONS_COMPUTE` (env) | No | off | Runtime-declarations query local compute (`POST /api/v0/runtime-declarations/query`, `eshu-hq/eshu-api#440`, dark by default; census `docs/internal/decisions/runtime-declarations-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve` mux over the shared `ESHU_API_GRAPH_READ_*` Neo4j adapter (`ForRuntimeDeclarationsLane`, zero PostgreSQL pools, zero `poolbudget` delta); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and opens no graph driver. Read once at boot. Enabling without `ESHU_API_GRAPH_READ_URI` leaves the route on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls); invalid graph config refuses boot; keyless/bad-key callers keep `401` and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_KUBERNETES_COMPUTE` (env) | No | off | Kubernetes local compute (`GET /api/v0/kubernetes/correlations`, `eshu-hq/eshu-api#244`, plus the live-object reads `GET /api/v0/kubernetes/resources`, `GET /api/v0/kubernetes/resources/summary`, and `GET /api/v0/kubernetes/topology/{object_id}` at `go/coreserve v0.9.14` (`eshu-hq/eshu#12426`), each also under `/api/v1`, dark by default; census `docs/internal/decisions/kubernetes-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve` mux over the shared `internal/correlationsread` pool below (`ESHU_API_CORRELATIONS_READ_DSN`, suggested role `eshu_api_correlations_read`, `internal/correlationsread.Grants`, 5 tables / 57 columns since `go/coreserve v0.9.23`, zero `content_*` grants) and, when `ESHU_API_GRAPH_READ_*` is configured, the shared `internal/graphread` `QueryRunner` (`WithSpanName("kubernetes graph read")`, `GraphBackend: neo4j`; QA-only `graphread` consent, production not granted). The graph is optional: without it topology and graph-bound filters answer core's own `503 backend_unavailable` and the PostgreSQL reads still serve; an invalid graph config refuses boot before the reader pool opens. An escaped `object_id` (`%2F`) reaches core undecoded; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Independently toggleable from `ESHU_API_OBSERVABILITY_COMPUTE`: enabling without `ESHU_API_CORRELATIONS_READ_DSN` or with a non-compatible role probe leaves the route on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). **Grant before deploy:** provision the role before enabling. Rollback: unset the flag |
| `ESHU_API_OBSERVABILITY_COMPUTE` (env) | No | off | Observability coverage correlations and fleet asset reads local compute (`GET /api/v0/observability/coverage/correlations`, `eshu-hq/eshu-api#246`, plus `GET /api/v0/observability/dashboards`, `GET /api/v0/observability/rules`, and `GET /api/v0/observability/signals` at `go/coreserve v0.9.18` (`eshu-hq/eshu#12237`), each also under `/api/v1`, dark by default; census `docs/internal/decisions/observability-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve` mux over the shared `internal/correlationsread` pool below (`ESHU_API_CORRELATIONS_READ_DSN`, suggested role `eshu_api_correlations_read`, `internal/correlationsread.Grants`, 5 tables / 57 columns since `go/coreserve v0.9.23`, zero `content_*` grants) and, when `ESHU_API_GRAPH_READ_*` is configured, the shared `internal/graphread` `QueryRunner` (`WithSpanName("observability graph read")` when observability-only, or `"kubernetes graph read"` when both shared-correlations flags are ON, `GraphBackend: neo4j`; QA-only `graphread` consent, production not granted). The graph is optional: without it graph-bound asset filters answer `503 backend_unavailable` while PostgreSQL-only reads still serve; an invalid graph config refuses boot before the reader pool opens. Anything else leaves the routes failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Independently toggleable from `ESHU_API_KUBERNETES_COMPUTE`: enabling without `ESHU_API_CORRELATIONS_READ_DSN` or with a non-compatible role probe leaves the routes on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). **Grant before deploy:** provision the role before enabling. Rollback: unset the flag |
| `ESHU_API_CORRELATIONS_READ_DSN` (env, secret) | Only with `ESHU_API_KUBERNETES_COMPUTE` or `ESHU_API_OBSERVABILITY_COMPUTE` on | empty | Shared correlations reader DSN (`eshu-hq/eshu-api#244`, `#246`, `eshu#12237`), read at most once per boot only when `ESHU_API_KUBERNETES_COMPUTE` or `ESHU_API_OBSERVABILITY_COMPUTE` is on and a shared key is configured. Connect as a non-superuser primary role (suggested `eshu_api_correlations_read`) holding `internal/correlationsread.Grants` (`USAGE` on `public` plus column-level `SELECT` on 5 tables / 57 columns: `fact_records` (7 cols including `domain_family` at `go/coreserve v0.9.23`), `ingestion_scopes`, `scope_generations`, the 22 read columns of `kubernetes_live_objects_current` (migration 466), and since `go/coreserve v0.9.18` the 23 read columns of `observability_assets_current` (migration 474), zero `content_*`). Upgrading from `v0.9.17` needs `GRANT SELECT` on those 23 columns of `public.observability_assets_current` before the new image rolls; without it the boot probe files the role incompatible and both correlations lanes serve the local 503. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. **Grant before deploy:** an ungranted or incompatible role probes incompatible and keeps enabled lane(s) on local `503`. Superuser, standby, or read-only sessions refuse at connect. Unset or failed probe leaves enabled lane(s) on local `503`; unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_CORRELATIONS_READ_MAX_CONNS` (env) | No | `2` | Per-replica correlations reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the nineteenth term (19-term prefix `65` of `124` ahead of the twentieth incident reader term, twenty-first codeowners reader term, and twenty-second and final compare reader term; full 22-term default demand `71` of `124`, `53` spare, `894` of `1000` on 1+1 replicas, `965` of `1000` on 2+1 replicas). Setting without `ESHU_API_CORRELATIONS_READ_DSN` or out of range refuses boot when either flag is on with a shared key |
| `ESHU_API_INCIDENT_COMPUTE` (env) | No | off | Incident context and fleet PagerDuty reads local compute (`GET /api/v0/incidents/{incident_id}/context`, `eshu-hq/eshu-api#233`, plus `GET /api/v0/incidents`, `GET /api/v0/incidents/services`, `GET /api/v0/incidents/escalation-policies`, and `GET /api/v0/incidents/oncall` at `go/coreserve v0.9.18` (`eshu-hq/eshu#12237`), each also under `/api/v1`, dark by default; census `docs/internal/decisions/incidents-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve` mux over the `internal/incidentread` pool below (`ESHU_API_INCIDENT_READ_DSN`) and, when `ESHU_API_GRAPH_READ_*` is configured, the shared `internal/graphread` `QueryRunner` (`WithSpanName("incident graph read")`, `GraphBackend: neo4j`; QA-only `graphread` consent, production not granted). The graph is optional: without it graph-bound filters and graph enrichments degrade with a boot warning while PostgreSQL reads still serve; an invalid graph config refuses boot before the reader pool opens. Anything else leaves the routes failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Enabling without `ESHU_API_INCIDENT_READ_DSN` or with a non-compatible role probe leaves shared-key callers on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_INCIDENT_READ_DSN` (env, secret) | Only with `ESHU_API_INCIDENT_COMPUTE` on | empty | Incident reader DSN (`eshu-hq/eshu-api#233`, `eshu#12237`), read only when `ESHU_API_INCIDENT_COMPUTE` is on and a shared key is configured. Connect as a non-superuser primary role (suggested `eshu_api_incident_read`) holding `internal/incidentread.Grants` (`USAGE` on `public` plus column-level `SELECT` on 12 relations / 185 columns including the `SECURITY INVOKER` view `public.container_image_identity_current_supports`, its underlay tables, `incidents_current` (22 cols), `observability_assets_current` (23 cols), and `pagerduty_entities_current` (19 cols), plus at `go/coreserve v0.9.23` `fact_records.domain_family` and `cicd_runs_current` (16 cols, `#12978`)). The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unset or failed probe leaves the lane on local `503`; unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_INCIDENT_READ_MAX_CONNS` (env) | No | `2` | Per-replica incident reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the twentieth term (validating the 20-term prefix of `67`, ahead of the twenty-first codeowners reader term and twenty-second and final compare reader term; full 22-term default demand is `71` of `124` per replica, `53` spare, `894` of `1000` on 1+1 replicas, `965` of `1000` on 2+1 replicas). Setting without `ESHU_API_INCIDENT_READ_DSN` or out of range refuses boot when `ESHU_API_INCIDENT_COMPUTE` is on with a shared key |
| `ESHU_API_METRICS_COMPUTE` (env) | No | off | Metrics time-series local compute (`GET /api/v0/metrics/timeseries`, `eshu-hq/eshu-api#245`, dark by default; census `docs/internal/decisions/metrics-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`, `Metrics: src`, zero PostgreSQL pools, zero Neo4j drivers, zero `poolbudget` terms, zero core-origin calls) backed by a bounded non-redirect HTTP client (`Timeout: 30s`, `CheckRedirect` refused, `Proxy: nil`, TLS 1.2+) passed to `coreserve.NewPrometheusMetricsTimeSeriesSourceFromEnvWithClient`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and reads no collector/metrics env vars. Read once at boot. With empty `ESHU_API_KEY` (missing enforcement source), fails closed unwired (`401` externally at `w8aReadGate`, local `503` on direct terminal calls). Non-blank `ESHU_QUERY_PROFILE` other than `production`, or malformed/ambiguous `ESHU_COLLECTOR_INSTANCES_JSON` / `ESHU_PROMETHEUS_MIMIR_COLLECTOR_INSTANCE_ID`, refuses boot without echoing secrets or URL credentials. When collector config is absent (`(nil, nil)`), mounts `coreserve.NewCoreServeMux` with `Metrics: nil` so the route matches core's unconfigured response locally with zero egress and zero core-origin calls. Foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). **#69 shared-key identity-lookup & zero-audit carve-out:** `ScopedTokenResolver: nil` and `GovernanceAudit: nil` perform no PostgreSQL identity-token lookup and write zero governance-audit rows, excluding three cases from parity with core: (1) identity store unavailable (`503` + `DecisionUnavailable` row on core vs local served), (2) other identity-store resolution error (`401` + denial row on core vs local served), and (3) shared key also issued as a scoped token (scoped principal on core vs shared principal locally). Pre-live enablement checks: owner acceptance of the carve-out, shared key hash absent from the identity token table and value absent from `ESHU_SCOPED_TOKENS_FILE`, operator alerting confirmed on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`, and matching `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE`. Rollback: unset the flag |
| `ESHU_API_INVESTIGATION_PACKET_RENDER_COMPUTE` (env) | No | off | Investigation packet render local compute (`POST /api/v0/investigation/packet/render`, `eshu-hq/eshu-api#431`, dark by default; census `docs/internal/decisions/investigation-render-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through a dedicated `http.ServeMux` mounted via `coreserve.MountInvestigationPacketRender` (pure stateless renderer: `0` PostgreSQL pools, `0` Neo4j connections, `0` HTTP egress, `0` `poolbudget` terms, zero core-origin calls; supports `/api/v1` alias rewriting and reuses/initializes shared `otelsdk` providers); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and builds neither telemetry nor a handler mux. Read once at boot. With empty `ESHU_API_KEY` (missing enforcement source), fails closed unwired so external callers receive `401` and direct terminal calls answer local `503 backend_unavailable` (`details.reason="unconfigured"`) without allocating telemetry; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). **#69 shared-key identity-lookup & zero-audit carve-out:** the local mux performs no PostgreSQL identity-token lookup and writes zero governance-audit rows, excluding three cases from parity with core: (1) identity store unavailable (`503` + `DecisionUnavailable` row on core vs local served), (2) other identity-store resolution error (`401` + denial row on core vs local served), and (3) shared key also issued as a scoped token (scoped principal on core vs shared principal locally). Pre-live enablement checks: owner acceptance of the carve-out, shared key hash absent from the identity token table and value absent from `ESHU_SCOPED_TOKENS_FILE`, operator alerting confirmed on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`, and matching `ESHU_API_V0_SUNSET_DATE`. Rollback: unset the flag |
| `ESHU_API_CLOUD_INVENTORY_COMPUTE` (env) | No | off | Cloud inventory local compute (`GET /api/v0/cloud/inventory`, `eshu-hq/eshu-api#202`, dark by default; census `docs/internal/decisions/cloud-census.md`, contract `contracts/cloud-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve.NewCoreServeMux` (`DB != nil`, `Graph: nil`, `GraphDriven: false`, empty `Getenv` allowlist, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`) over the shared `internal/cloudread` pool below (`ESHU_API_CLOUD_READ_DSN`, zero Neo4j); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Non-blank `ESHU_QUERY_PROFILE` other than `production` refuses boot. An empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `w8bNarrowReadGate`, local `503` on direct terminal calls); unset `ESHU_API_CLOUD_READ_DSN` or a non-compatible boot probe leaves shared-key callers on fail-closed local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, never calling `coreserve` with `DB == nil`), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Carries the `#69` shared-key identity-lookup/zero-audit carve-out; match `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE` with `core-api` before live enablement. Rollback: unset the flag |
| `ESHU_API_CLOUD_RESOURCES_COMPUTE` (env) | No | off | Cloud resources local compute (`GET /api/v0/cloud/resources`, `eshu-hq/eshu-api#203`, plus `GET /api/v0/cloud/resources/summary` and `GET /api/v0/cloud/dns-records` at `go/coreserve v0.9.11`, dark by default; census `docs/internal/decisions/cloud-census.md`, contract `contracts/cloud-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve.NewCoreServeMux` (`DB != nil`, `Graph != nil`, `GraphBackend: neo4j`, `GraphDriven: false`, empty `Getenv` allowlist, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`) over the shared `internal/cloudread` pool (`ESHU_API_CLOUD_READ_DSN`) and shared `internal/graphread` `QueryRunner` (`WithSpanName("cloud graph read")`; QA-only `graphread` consent, production not granted); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Requires strict `dbReady && graphReady` before mux wiring (preventing boxed-nil `500`); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, local `503` on direct terminal calls); missing DSN, probe, or graph leaves shared-key callers on local `503 backend_unavailable` (zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Non-blank `ESHU_QUERY_PROFILE` other than `production` refuses boot. Carries the `#69` shared-key carve-out; match `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE` with `core-api` before live enablement. Rollback: unset the flag |
| `ESHU_API_CLOUD_SSM_HOST_INVENTORY_COMPUTE` (env) | No | off | Cloud SSM host inventory local compute (`GET /api/v0/cloud/ssm-host-inventory` and Wave 3 `#12458` `GET /api/v0/cloud/ssm-host-inventory/summary`, `eshu-hq/eshu-api#204`, dark by default; census `docs/internal/decisions/cloud-census.md`, contract `contracts/cloud-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve.NewCoreServeMux` (`DB != nil`, `Graph != nil`, `GraphBackend: neo4j`, `GraphDriven: false`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`) over the shared `internal/cloudread` pool (`ESHU_API_CLOUD_READ_DSN`, selecting all 18 `fact_records` columns) and shared `internal/graphread` `QueryRunner` (`WithSpanName("cloud graph read")`; QA-only `graphread` consent, production not granted), with a strict 3-variable `Getenv` allowlist forwarding ONLY `ESHU_SSM_HOST_MAX_CAPTURE_AGE`, `ESHU_SSM_HOST_MAX_CROSS_TYPE_SKEW`, and `ESHU_SSM_HOST_MAX_PLATFORM_OBSERVATION_AGE` (matching core's `503 read_model_unavailable` when unset and host freshness bounds when set); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Requires strict `dbReady && graphReady` before mux wiring (preventing nil-`Graph` silent active-facts-only downgrade); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `w8bNarrowReadGate`, local `503` on direct terminal calls); missing DSN, probe, or graph leaves shared-key callers on local `503 backend_unavailable` (zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Non-blank `ESHU_QUERY_PROFILE` other than `production` refuses boot. Carries the `#69` shared-key carve-out; match `ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, and `ESHU_SSM_HOST_MAX_*` with `core-api` before live enablement. Rollback: unset the flag |
| `ESHU_API_CLOUD_RUNTIME_DRIFT_COMPUTE` (env) | No | off | Cloud runtime-drift findings local compute (`POST /api/v0/cloud/runtime-drift/findings`, `eshu-hq/eshu-api#370`, dark by default; census `docs/internal/decisions/cloud-census.md`, contract `contracts/cloud-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally through the pinned `coreserve.NewCoreServeMux` (`DB != nil`, `Graph: nil`, `GraphDriven: false`, empty `Getenv` allowlist, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`) over the shared `internal/cloudread` pool (`ESHU_API_CLOUD_READ_DSN`, zero Neo4j); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. Requires strict `dbReady` before mux wiring (preventing nil-`Inner` panic in `PostgresMultiCloudRuntimeDriftStore`); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `driftReadGate`, local `503` on direct terminal calls); missing DSN or probe leaves shared-key callers on local `503 backend_unavailable` (zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Non-blank `ESHU_QUERY_PROFILE` other than `production` refuses boot. Carries the `#69` shared-key carve-out; match `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE` with `core-api` before live enablement. Rollback: unset the flag |
| `ESHU_API_CLOUD_READ_DSN` (env, secret) | Only with a cloud compute flag on | empty | Shared cloud reader DSN (epic `eshu-hq/eshu-api#69`, Wave 2A: shared by `#202`, `#203`, `#204`, and `#370`), read at most once per boot via the weak-memoized `cloudLaneRuntime` only when a cloud compute flag is on with a shared key. Connect as a non-superuser primary role (suggested `eshu_api_cloud_read`) holding `internal/cloudread.Grants()` (`USAGE` on `public` plus column-level `SELECT` across 7 tables / 58 columns: `cloud_resource_origin_inputs` 9, `dns_records_current` 20, `fact_records` 18, `graph_node_owner` 2, `graph_node_owner_backfill_state` 1, `ingestion_scopes` 5, `scope_generations` 3; zero views, zero functions). **Grant before deploy:** `go/coreserve v0.9.20` (`eshu#12444`/`#12511`, migrations 485–487) adds `cloud_resource_origin_inputs`, and `eshu#12927` (migration 524) adds `fact_records.domain_family` partition pruning, so an existing role needs `GRANT SELECT ("config_repo_id", "fact_id", "generation_id", "is_tombstone", "leg", "management_origin", "match_key", "observed_at", "scope_id") ON TABLE "public"."cloud_resource_origin_inputs" TO "eshu_api_cloud_read"` and `GRANT SELECT ("domain_family") ON TABLE "public"."fact_records" TO "eshu_api_cloud_read"` before deploy. The boot probe checks PG 18 `pg_catalog` OIDs, `relkind IN ('r', 'p')`, and `pg_catalog.jsonb` on `fact_records.payload` and `graph_node_owner.winning_row`. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unset or failed probe leaves enabled cloud lane(s) on local `503`; unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_CLOUD_READ_MAX_CONNS` (env) | No | `2` | Per-replica shared cloud reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the twenty-fourth consumer (`CloudReadDefaultMaxConns = 2`; 26-consumer prefix `79`, full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica, leaving `37` spare, `926` of `1000` on `1 + 1` replicas; on `2 + 1` replicas `87 > 82` refuses at `1013 > 1000` while `82` passes at `998`). Setting without `ESHU_API_CLOUD_READ_DSN` or out of range refuses boot when a cloud flag opens the reader pool |
| `ESHU_API_EVIDENCE_ADMISSION_DECISIONS_COMPUTE` (env) | No | off | Evidence admission-decisions local compute (`GET`/`HEAD /api/v0/evidence/admission-decisions` and `/api/v1` alias, `eshu-hq/eshu-api#221`, dark by default). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/evidence_boot.go` behind `d4ReadGate`, serving shared-key callers locally via a per-boot weak-memoized PG-only `coreserve.NewCoreServeMux` (`Graph = nil`, `GraphDriven = false`, `Profile = production`, empty `Getenv`, `ScopedTokenResolver = nil`, `GovernanceAudit = nil`) over `evidenceReaderFor(deps)` (`ESHU_API_EVIDENCE_READ_DSN`, shared with `#223` and `#409`) with zero core-origin HTTP calls. Requires `ESHU_QUERY_PROFILE` blank or `production`; unset DSN or non-compatible probe fails closed for shared-key callers with permanent local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core calls, never building a nil-DB mux); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, with local `503 backend_unavailable` applying only to direct terminal calls); `30s` budget expiry answers retryable `503` + `Retry-After: 1`; keyless/junk cookie stays `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). `#69` shared-key identity-lookup / zero-audit carve-out and pre-live env parity checks (`ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`) apply. Rollback: unset the flag. See `docs/internal/decisions/evidence-census.md` and `contracts/evidence-compute.md` |
| `ESHU_API_EVIDENCE_BUNDLE_COMPUTE` (env) | No | off | Evidence bundle local compute (`GET`/`HEAD /api/v0/evidence/bundle` and `/api/v1` alias, `eshu-hq/eshu-api#222`, dark by default). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/evidence_boot.go` behind `d4ReadGate`, serving shared-key callers locally via a per-boot weak-memoized dual-store `coreserve.NewCoreServeMux` (`GraphBackend = neo4j`, `GraphDriven = false`, `Profile = production`, `statusGateGetenv` forwarding `ESHU_STATUS_SUMMARY_READ_ENABLED` and `ESHU_STATUS_SUMMARY_STALE_AFTER`, `ScopedTokenResolver = nil`, `GovernanceAudit = nil`) reusing `b.statusReader.source()` (`ESHU_API_STATUS_READ_DSN`) and `b.statusGraph.source()` (`ESHU_API_GRAPH_READ_*`) with zero extra `poolbudget` terms and zero core-origin HTTP calls. Requires `ESHU_QUERY_PROFILE` blank or `production` and valid `ESHU_STATUS_SUMMARY_STALE_AFTER`; requires BOTH `statusStoreReady && statusGraphReady` (otherwise fails closed for shared-key callers with permanent local `503 backend_unavailable`, `details.reason="unconfigured"`, never degrading silently to `repository_count = 0`); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, with local `503 backend_unavailable` applying only to direct terminal calls); `30s` budget expiry answers retryable `503` + `Retry-After: 1`; keyless/junk cookie stays `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). `#69` shared-key identity-lookup / zero-audit carve-out, pre-live env parity checks (`ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`, `ESHU_STATUS_SUMMARY_READ_ENABLED`, `ESHU_STATUS_SUMMARY_STALE_AFTER`), and QA-only `graphread` consent scope (production not granted) apply. Rollback: unset the flag. See `docs/internal/decisions/evidence-census.md` and `contracts/evidence-compute.md` |
| `ESHU_API_EVIDENCE_RELATIONSHIPS_COMPUTE` (env) | No | off | Evidence relationships drilldown local compute (`GET`/`HEAD /api/v0/evidence/relationships/{resolved_id}` and `/api/v1` alias, `eshu-hq/eshu-api#223`, dark by default). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/evidence_boot.go` behind `d4ReadGate`, serving shared-key callers locally via the shared per-boot PG-only `coreserve.NewCoreServeMux` (`Graph = nil`, `GraphDriven = false`, `Profile = production`, empty `Getenv`, `ScopedTokenResolver = nil`, `GovernanceAudit = nil`) over `evidenceReaderFor(deps)` (`ESHU_API_EVIDENCE_READ_DSN`, shared with `#221` and `#409`) with zero core-origin HTTP calls. Requires `ESHU_QUERY_PROFILE` blank or `production`; unset DSN or non-compatible probe fails closed for shared-key callers with permanent local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core calls, never returning library `501`); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, with local `503 backend_unavailable` applying only to direct terminal calls); `30s` budget expiry answers retryable `503` + `Retry-After: 1`; keyless/junk cookie stays `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). `#69` shared-key identity-lookup / zero-audit carve-out and pre-live env parity checks (`ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`) apply. Rollback: unset the flag. See `docs/internal/decisions/evidence-census.md` and `contracts/evidence-compute.md` |
| `ESHU_API_EVIDENCE_CITATIONS_COMPUTE` (env) | No | off | Evidence citations local compute (`POST /api/v0/evidence/citations` and `/api/v1` alias, `eshu-hq/eshu-api#409`, dark by default). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/evidence_boot.go` behind `d4ReadGate`, serving shared-key callers locally via the shared per-boot PG-only `coreserve.NewCoreServeMux` (`Graph = nil`, `GraphDriven = false`, `Profile = production`, empty `Getenv`, `ScopedTokenResolver = nil`, `GovernanceAudit = nil`) over `evidenceReaderFor(deps)` (`ESHU_API_EVIDENCE_READ_DSN`, shared with `#221` and `#223`) with zero core-origin HTTP calls. Requires `ESHU_QUERY_PROFILE` blank or `production`; unset DSN or non-compatible probe fails closed for shared-key callers with permanent local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core calls, never returning library `501`); an empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, with local `503 backend_unavailable` applying only to direct terminal calls); `30s` budget expiry answers retryable `503` + `Retry-After: 1`; keyless/junk cookie stays `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). `#69` shared-key identity-lookup / zero-audit carve-out and pre-live env parity checks (`ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`) apply. Rollback: unset the flag. See `docs/internal/decisions/evidence-census.md` and `contracts/evidence-compute.md` |
| `ESHU_API_EVIDENCE_READ_DSN` (env, secret) | Only with an evidence/deployable-unit flag on | empty | Shared evidence reader DSN (epic `eshu-hq/eshu-api#69`, shared by `evidence` routes `#221/#223/#409` and `investigations` deployable-unit packet `#240`), read at most once per boot via `evidenceReaderFor(deps)` only when a consuming compute flag is on. Connect as a non-superuser primary role (suggested `eshu_api_evidence_read`) holding `internal/evidenceread.Grants()` (`USAGE` on `public` plus column-level `SELECT` across 7 tables / 68 columns: `admission_decisions` 24, `admission_decision_evidence` 6, `content_entities` 10, `content_files` 8, `ingestion_scopes` 4, `relationship_generations` 4, `resolved_relationships` 12; zero views, zero functions). The boot probe checks PG 18 `pg_catalog` OIDs, `relkind IN ('r', 'p')`, and `pg_catalog.jsonb` on all 7 JSONB columns. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unset or failed probe leaves enabled lane(s) on local `503`; unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_EVIDENCE_READ_MAX_CONNS` (env) | No | `2` | Per-replica shared evidence reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the twenty-fifth consumer (`EvidenceReadDefaultMaxConns = 2`; full 26-consumer default sum `79` ahead of the replatforming, CI/CD, freshness, and entity reader terms below). Setting without `ESHU_API_EVIDENCE_READ_DSN` or out of range refuses boot when a consuming flag opens the reader pool |
| `ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` (env) | No | off | Infra resources count local compute (`GET /api/v0/infra/resources/count`, `eshu-hq/eshu-api#235`, dark by default; census `docs/internal/decisions/infra-census.md`, contract `contracts/infra-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `d4ReadGate` through a per-boot weak-memoized dual-store `coreserve.NewCoreServeMux` (`internal/infraread` PostgreSQL pool + shared `graphread.QueryRunner` with `WithSpanName("infra graph read")`, `GraphBackendNeo4j`, `GraphDriven: false`, empty `Getenv` allowlist, `Profile: "production"`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and opens nothing. Read once at boot. Fails closed locally with `503 backend_unavailable` (zero core-origin calls; never silently downgrading to a full-graph scan) unless BOTH `dbReady && graphReady` hold; keyless/bad-key callers keep `401`, foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`), and empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, local `503 backend_unavailable` applying only to direct terminal calls). Invalid non-blank `ESHU_QUERY_PROFILE`, unparseable `ESHU_API_INFRA_READ_DSN`, or primary-line budget overflow refuses boot. Carries the `#69` shared-key identity-lookup/zero-audit carve-out and QA-only `graphread` consent scope (production not granted). Rollback: unset the flag |
| `ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE` (env) | No | off | Infra resources inventory local compute (`GET /api/v0/infra/resources/inventory`, `eshu-hq/eshu-api#236`, dark by default; census `docs/internal/decisions/infra-census.md`, contract `contracts/infra-compute.md`). `1` or `true` (any case, trimmed) shares the same per-boot weak-memoized dual-store `coreserve.NewCoreServeMux` and `internal/infraread` pool as `ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` behind `d4ReadGate` (requiring BOTH `dbReady && graphReady`, failing closed locally with `503 backend_unavailable` otherwise, zero core-origin calls, never silently downgrading to a full-graph scan; empty server `ESHU_API_KEY` fails closed unwired with `401` externally at `d4ReadGate`, local `503 backend_unavailable` applying only to direct terminal calls); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Carries the same `#69` carve-out, pre-live env parity checks (`ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`), and QA-only `graphread` consent scope. Rollback: unset the flag |
| `ESHU_API_INFRA_READ_DSN` (env, secret) | Only with `#235` or `#236` flag on | empty | Least-privilege PostgreSQL reader DSN for the Wave 2C infra aggregate routes (`#235` `resources/count`, `#236` `resources/inventory`; `internal/infraread`), read at most once per boot ONLY when `ESHU_API_INFRA_RESOURCES_COUNT_COMPUTE` or `ESHU_API_INFRA_RESOURCES_INVENTORY_COMPUTE` is on with a shared key. Never read or opened when only `#428` (`relationships`) and/or `#429` (`resources/search`) are on. Connect as a non-superuser primary role (suggested `eshu_api_infra_read`) holding `internal/infraread.Grants()` (`USAGE` on `public` plus column-level `SELECT` across 2 tables / 10 TEXT columns: `infra_resource_entities` 9, `infra_resource_entity_dirty_repos` 1; zero JSONB columns, zero views, zero functions). The boot probe checks PG 18 `pg_catalog` OIDs and `relkind IN ('r', 'p')`. The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unset or failed probe leaves `#235/#236` on fail-closed local `503`; unparseable DSN refuses boot without echoing secrets |
| `ESHU_API_INFRA_READ_MAX_CONNS` (env) | No | `2` | Per-replica infra aggregate reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `reservePrimaryLinePool` as the twenty-sixth consumer (`poolbudget.InfraReadDefaultMaxConns = 2`; 26-consumer prefix `79`, full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica, leaving `37` spare, `926` of `1000` on `1 + 1` replicas; on `2 + 1` replicas `87 > 82` refuses at `1013 > 1000` while `82` passes at `998`). Setting without `ESHU_API_INFRA_READ_DSN` or out of range refuses boot when `#235` or `#236` opens the reader pool; never read when only `#428/#429` are on |
| `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE` (env) | No | off | Infra relationships local compute (`POST /api/v0/infra/relationships`, `eshu-hq/eshu-api#428`, dark by default; census `docs/internal/decisions/infra-census.md`, contract `contracts/infra-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `d4ReadGate` through a per-boot weak-memoized Neo4j-only `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: shared graphread.QueryRunner.WithSpanName("infra graph read")`, `GraphBackendNeo4j`, `GraphDriven: false`, empty `Getenv` allowlist, `Profile: "production"`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, zero PostgreSQL pools, zero `ESHU_API_INFRA_READ_*` env reads); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Fails closed locally with `503 backend_unavailable` if `graphReady` is false (zero core-origin calls); keyless/bad-key callers keep `401`, foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`), and empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, local `503 backend_unavailable` applying only to direct terminal calls). Carries the `#69` shared-key carve-out and QA-only `graphread` consent scope (production not granted). Rollback: unset the flag |
| `ESHU_API_INFRA_RESOURCES_SEARCH_COMPUTE` (env) | No | off | Infra resources search local compute (`POST /api/v0/infra/resources/search`, `eshu-hq/eshu-api#429`, dark by default; census `docs/internal/decisions/infra-census.md`, contract `contracts/infra-compute.md`). `1` or `true` (any case, trimmed) shares the same per-boot weak-memoized Neo4j-only `coreserve.NewCoreServeMux` as `ESHU_API_INFRA_RELATIONSHIPS_COMPUTE` behind `d4ReadGate` (`DB: nil`, zero PostgreSQL pools, zero `ESHU_API_INFRA_READ_*` reads, `GraphDriven: false`, empty `Getenv` keeping `ESHU_INFRA_SEARCH_KEY_READ` off so `startCoreInfraSearchKeyRead` spawns zero `fulltext.Readiness.Watch` goroutines and `graphread/cypher_scan.go` never sees `CALL db.index.fulltext.queryNodes`); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Fails closed locally with `503 backend_unavailable` if `graphReady` is false, and empty server `ESHU_API_KEY` fails closed unwired (`401` externally at `d4ReadGate`, local `503 backend_unavailable` applying only to direct terminal calls). Pre-live parity checks: `ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SCOPED_TOKENS_FILE`, and `ESHU_INFRA_SEARCH_KEY_READ` (off on core-api), plus QA-only `graphread` consent scope (production not granted). Rollback: unset the flag |
| `ESHU_API_CICD_COMPUTE` (env) | No | off | CI/CD run-correlations D4 local compute (`eshu-hq/eshu-api#199` `GET /api/v0/ci-cd/run-correlations`, `#200` `/count`, `#201` `/inventory`, plus `eshu-hq/eshu#12257`/`#12258`/`#12259` `GET /api/v0/ci-cd/runs` and `GET /api/v0/ci-cd/deployments`; epic #69, dark by default; census `docs/internal/decisions/ci-cd-census.md`). `1` or `true` (any case, trimmed) switches shared-key calls across all five paths (and their `/api/v1` aliases) to local computation through `coreserve.NewCoreServeMux` (`Graph: nil`, `Profile: production`, `Governance` from `ESHU_GOVERNANCE_*`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, empty `Getenv` allowlist) over the probed `internal/cicdread` pool below, with zero Neo4j handles and zero core-origin HTTP calls. Anything else keeps all five routes on `serveD4Terminated` byte for byte and opens no pool. Read once at boot inside `applyWave5Lanes`. Non-blank `ESHU_QUERY_PROFILE` other than `production` refuses boot when on. When on, two distinct local `503` shapes apply: (1) permanent unconfigured `503` (no `Retry-After`, zero core hits) when library is nil, or `!dbReady` (closing nil-DB `500`/`404` traps), and (2) retryable budget-expiry `503` with `Retry-After: 1` (`outcome="local_retryable_503"`) if the 30 s `CICDRequestBudget` expires before headers are written. Foreign credential classes (non-key Bearer, session cookie) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking local `401` with zero core contact. Rollback is unsetting this flag; no data migrates |
| `ESHU_API_CICD_READ_DSN` (env, secret) | Only with `ESHU_API_CICD_COMPUTE` on | empty | CI/CD reader DSN (`eshu-hq/eshu-api#199,#200,#201`), read only when `ESHU_API_CICD_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured; one primary-pinned PG-only pool (`search_path=public`, spans labeled `"cicd read"`) gives the CI/CD library mux its Postgres handle. Connect as a non-superuser primary role (suggested `eshu_api_cicd_read`) holding `internal/cicdread.Grants()`: `USAGE` on `public` plus column-level `SELECT` on 68 columns across 7 tables (`collector_instances`: `collector_kind, deactivated_at, enabled`; `content_files`: `artifact_type, commit_sha, content, content_hash, language, line_count, relative_path, repo_id`; `fact_records`: `domain_family, fact_id, fact_kind, generation_id, is_tombstone, observed_at, payload, scope_id` — `go/coreserve v0.9.23` adds `domain_family` and `observed_at` for `#12974` deployment coverage; `ingestion_scopes`: `active_generation_id, payload, scope_id, scope_kind`; `scope_generations`: `generation_id, scope_id, status`; `cicd_runs_current`: 23 columns and `cicd_deployments_current`: 19 columns, listed in the census, from the `eshu#12257` migration-497 read models, which an existing role needs granted before deploy; 0 views, 0 custom SQL functions). The boot probe checks PG 18 `pg_catalog` OIDs, `relkind IN ('r', 'p')`, and `pg_catalog.jsonb` on `fact_records.payload` and `ingestion_scopes.payload` (at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`) — table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted; no `eshu_schema_migrations` requirement). Superuser, standby, or read-only sessions refuse at connect. Unset or a non-compatible probe leaves all five routes on permanent local `503` (no `Retry-After`). An unparseable value refuses boot without echoing it |
| `ESHU_API_CICD_READ_MAX_CONNS` (env) | No | `2` | Per-replica CI/CD reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative primary-line check via `postServicesPrimaryLineTerms` as the twenty-eighth consumer (`CicdReadConns = 2`; 28-consumer prefix `83`, full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica under the 2026-12-05 ops-qa re-census, leaving `37` spare, `926` of `1000` on `1 + 1` replicas; on `2 + 1` replicas `87` exceeds the `82` share at `1013 > 1000` while `82` passes at `998`). Setting without `ESHU_API_CICD_READ_DSN` or out of range refuses boot when `ESHU_API_CICD_COMPUTE` is on with a shared key (`ESHU_API_KEY`) |
| `ESHU_API_FRESHNESS_COMPUTE` (env) | No | off | Freshness Wave 2B local compute flag (`#226` `GET /api/v0/freshness/changed-since`, `#227` `GET /api/v0/freshness/generations`, `#228` `GET /api/v0/freshness/services/changed-since`, plus `/api/v1` aliases; census `docs/internal/decisions/freshness-census.md`, dark by default). `1` or `true` (any case, trimmed) routes shared-key requests locally through the pinned `coreserve.NewCoreServeMux` (`DB`: `internal/freshnessread`, `Graph: nil`, `Profile: production`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, `Governance` from `ESHU_GOVERNANCE_*`, allowlisted `freshnessGateGetenv` forwarding only `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED`) with zero Neo4j handles and zero core-origin HTTP calls. Anything else keeps all three routes on `serveFreshnessTerminated` byte for byte and opens no reader pool. Trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses boot. With an empty server `ESHU_API_KEY`, the lane fails closed unwired without opening stores (`401` externally at `freshnessReadGate`; local `503` applies only to direct terminal calls bypassing the gate). With non-empty `ESHU_API_KEY`, missing DSN or a failed/incompatible schema probe fails closed with permanent local `503` (no `Retry-After`, checked BEFORE upstream query validation `400` so an unready lane never leaks `400`); 30 s `FreshnessRequestBudget` expiry returns retryable `503` with `Retry-After: 1` (`outcome="local_retryable_503"`). Foreign credentials require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep `401`. Rollback: unset flag |
| `ESHU_API_FRESHNESS_READ_DSN` (env, secret) | Only with `ESHU_API_FRESHNESS_COMPUTE` on | empty | Freshness reader DSN (`eshu-hq/eshu-api#226,#227,#228`), read only when `ESHU_API_FRESHNESS_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured; opens one primary-pinned pool (`appName="eshu-api-freshness-read"`, `search_path=public`, spans labeled `"freshness read"`) via `adminwrite.OpenPinnedWith`. Connect as a non-superuser primary role (`eshu_api_freshness_read`) holding `internal/freshnessread.Grants()`: `USAGE` on `public` plus column-level `SELECT` across 75 columns in 11 base tables (`changed_since_key_state` 4, `changed_since_link_deltas` 11, `changed_since_links` 9, `changed_since_scope_cursor` 4, `fact_records` 8, `fact_work_items` 8, `generation_retention_events` 3, `ingestion_scopes` 7, `scope_generations` 10, `service_evidence_snapshots` 5, `service_materialization_generations` 6; zero custom functions, no `eshu_schema_migrations` probe; `fact_records.payload` verified as `pg_catalog.jsonb`). The boot probe is at-least only on sufficiency, not on destructive or uncensused privilege (`eshu-hq/eshu-api#709`): table `INSERT`, `UPDATE`, `DELETE`, `TRUNCATE`, or `MAINTAIN` on a census table (`INSERT` and `UPDATE` also by column), census-table owner membership, schema `CREATE`, an elevated role attribute, or membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, held directly or through any member role, probes `incompatible` naming the excess — a deliberate fail-closed over-approximation: an `INHERIT FALSE`, `SET FALSE` membership that `SET ROLE` cannot assume still files excess — so an already-provisioned role holding any of those now probes `incompatible` and its lane serves the local 503 until the role is re-censused and the process restarted. Superuser, standby, or read-only sessions refuse at connect. Unset or non-compatible probe leaves the three routes on local `503`; unparseable DSN refuses boot without leaking secrets |
| `ESHU_API_FRESHNESS_READ_MAX_CONNS` (env) | No | `2` | Per-replica freshness reader pool ceiling, from `2` to `1000` (`poolbudget.PrimaryServerMaxConnections`); joins the cumulative post-services primary-line check via `postServicesPrimaryLineTerms` as the twenty-ninth consumer (`FreshnessReadConns = 2`; 29-consumer prefix `85`, full 30-consumer `PrimaryDefaultDemand() = 87` of `124` per replica under the 2026-12-05 QA environment re-census, leaving `37` spare, `926` of `1000` on `1 + 1` replicas; on `2 + 1` replicas `87 > 82` refuses at `1013 > 1000` while `82` passes at `998`). Setting without `ESHU_API_FRESHNESS_READ_DSN` or out of range refuses boot when `ESHU_API_FRESHNESS_COMPUTE` is on and `ESHU_API_KEY` is configured |
| `ESHU_CHANGED_SINCE_LEDGER_READ_ENABLED` (env) | No | off | Option A changed-since link-ledger read switch forwarded solely from `freshnessGateGetenv` into `coreserve.NewCoreServeMux` when `ESHU_API_FRESHNESS_COMPUTE` is on (when `"true"`, `GET /api/v0/freshness/changed-since` reads `changed_since_scope_cursor`, `changed_since_links`, `changed_since_link_deltas`, and `changed_since_key_state`, falling back cleanly to `fact_records` when no linked chain covers the window) |
| `ESHU_API_INVESTIGATIONS_DEPLOYABLE_UNIT_COMPUTE` (env) | No | off | Deployable-unit investigation packet local compute (`GET /api/v0/investigations/deployable-unit/packet`, `eshu-hq/eshu-api#240`, dark by default; census `docs/internal/decisions/investigations-census.md`, contract `contracts/investigations-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `d4ReadGate` via `coreserve.NewCoreServeMux` (`Profile: production`, `GraphDriven: false`, empty `Getenv` allowlist, `Graph: nil`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`), reusing the shared PG-only `evidence_read` pool (`evidenceReaderFor`, `ESHU_API_EVIDENCE_READ_DSN`, zero Neo4j, `+0` new primary-line pools); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; invalid `ESHU_QUERY_PROFILE` (neither unset nor `"production"`) or primary-line budget overflow refuses boot. With empty server `ESHU_API_KEY`, boot logs missing `"enforcement source (shared key)"` and leaves the lane unwired without opening stores: external callers receive `401` at `d4ReadGate` (zero core contact), while local `503 backend_unavailable` (`details.reason="unconfigured"`) is defense-in-depth only on direct terminal calls bypassing the wave gate. With non-empty `ESHU_API_KEY` and unready/missing `evidence_read`, shared-key callers fail closed with local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, closing `#240` boxed-nil degradation); keyless/bad-key callers keep `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Carries the `#69` shared-key identity-lookup and zero-audit carve-out; pre-live checks require matching `ESHU_QUERY_PROFILE` and `ESHU_API_V0_SUNSET_DATE` and shared key absent from `ESHU_SCOPED_TOKENS_FILE` / identity token table. Rollback: unset the flag |
| `ESHU_API_INVESTIGATIONS_DRIFT_COMPUTE` (env) | No | off | Drift investigation packet local compute (`GET /api/v0/investigations/drift/packet`, `eshu-hq/eshu-api#241`, dark by default; census `docs/internal/decisions/investigations-census.md`, contract `contracts/investigations-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `driftReadGate` via `coreserve.NewCoreServeMux` (`Profile: production`, `GraphDriven: false`, empty `Getenv` allowlist, `Graph: nil`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`), reusing PG-only `findings_read` (`deps.Boot.findingsReader`, `ESHU_API_FINDINGS_READ_DSN`, zero Neo4j, `+0` new primary-line pools); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; invalid `ESHU_QUERY_PROFILE` or cumulative primary-line overflow refuses boot. With empty server `ESHU_API_KEY`, boot logs missing `"enforcement source (shared key)"` and leaves the lane unwired without opening stores: external callers receive `401` at `driftReadGate` (zero core contact), while local `503 backend_unavailable` (`details.reason="unconfigured"`) is defense-in-depth only on direct terminal calls bypassing the wave gate. With non-empty `ESHU_API_KEY` and unready/missing `findings_read`, shared-key callers fail closed with local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, closing `#241` nil-Inner degradation); keyless/bad-key callers keep `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Carries the `#69` shared-key identity-lookup and zero-audit carve-out and pre-live env parity checks. Rollback: unset the flag |
| `ESHU_API_INVESTIGATIONS_SERVICES_COMPUTE` (env) | No | off | Service investigation local compute (`GET /api/v0/investigations/services/{service_name}`, `eshu-hq/eshu-api#242`, dark by default; census `docs/internal/decisions/investigations-census.md`, contract `contracts/investigations-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `entityReadGate` via `coreserve.NewCoreServeMux` (`Profile: production`, `GraphDriven: false`, empty `Getenv` allowlist, `GraphBackend: neo4j`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`), requiring BOTH `impact_read` (`deps.Boot.impactReader`, `ESHU_API_IMPACT_READ_DSN`, `+0` new primary-line pools) AND shared `graphread` (`deps.Graph`, `WithSpanName("investigations services graph read")`, dark merge (flag OFF) needs no live consent, QA flag-ON enablement requires recorded owner sign-off extending `ESHU_API_GRAPH_READ_*` to `#242`, and production remains blocked on a separate read-only Neo4j user plus production consent); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; invalid `ESHU_QUERY_PROFILE`, invalid PG/graph config, or cumulative primary-line overflow refuses boot. With empty server `ESHU_API_KEY`, boot logs missing `"enforcement source (shared key)"` and leaves the lane unwired without opening stores: external callers receive `401` at `entityReadGate` (zero core contact), while local `503 backend_unavailable` (`details.reason="unconfigured"`) is defense-in-depth only on direct terminal calls bypassing the wave gate. With non-empty `ESHU_API_KEY` and unready/missing `impact_read` or unconfigured graph, shared-key callers fail closed with local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls); keyless/bad-key callers keep `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Carries the `#69` shared-key identity-lookup and zero-audit carve-out and pre-live env parity checks. Rollback: unset the flag |
| `ESHU_API_INVESTIGATIONS_SUPPLY_CHAIN_IMPACT_COMPUTE` (env) | No | off | Supply-chain impact investigation packet local compute (`GET /api/v0/investigations/supply-chain/impact/packet`, `eshu-hq/eshu-api#243`, dark by default; census `docs/internal/decisions/investigations-census.md`, contract `contracts/investigations-compute.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally behind `packetReadGate` via `coreserve.NewCoreServeMux` (`Profile: production`, `GraphDriven: false`, `GraphBackend: neo4j`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`), requiring BOTH `supply_chain_read` (`deps.Boot.supplyChainReader`, `ESHU_API_SUPPLY_CHAIN_READ_DSN`, `+0` new primary-line pools) AND shared `graphread` (`deps.Graph`, `WithSpanName("investigations supply-chain graph read")` for non-canonical `repository_id` selector fallback, dark merge (flag OFF) needs no live consent, QA flag-ON enablement requires recorded owner sign-off extending `ESHU_API_GRAPH_READ_*` to `#243`, and production remains blocked on a separate read-only Neo4j user plus production consent), with `supplyChainGateGetenv` forwarding ONLY `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ` and `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot; invalid `ESHU_QUERY_PROFILE`, invalid PG/graph config, or cumulative primary-line overflow refuses boot. With empty server `ESHU_API_KEY`, boot logs missing `"enforcement source (shared key)"` and leaves the lane unwired without opening stores: external callers receive `401` at `packetReadGate` (zero core contact), while local `503 backend_unavailable` (`details.reason="unconfigured"`) is defense-in-depth only on direct terminal calls bypassing the wave gate. With non-empty `ESHU_API_KEY` and unready/missing `supply_chain_read` or unconfigured graph, shared-key callers fail closed with local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls); keyless/bad-key callers keep `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Carries the `#69` shared-key identity-lookup and zero-audit carve-out; pre-live checks require matching `ESHU_QUERY_PROFILE`, `ESHU_API_V0_SUNSET_DATE`, `ESHU_SUPPLY_CHAIN_IMPACT_WINNERS_READ`, and `ESHU_ADVISORY_CATALOG_ROLLUP_READ_ENABLED` plus shared key absent from `ESHU_SCOPED_TOKENS_FILE` / identity token table. Rollback: unset the flag |
| `ESHU_API_FACT_SCHEMA_VERSIONS_COMPUTE` (env) | No | off | Fact schema versions list local compute seam (`GET /api/v0/fact-schema-versions`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `g2ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_FACT_SCHEMA_VERSIONS_KIND_COMPUTE` (env) | No | off | Fact schema version by kind local compute seam (`GET /api/v0/fact-schema-versions/{fact_kind}`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `g2ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_IMAGES_COMPUTE` (env) | No | off | Container images list local compute seam (`GET /api/v0/images`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `w8bNarrowReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_IMAGES_TAG_HISTORY_COMPUTE` (env) | No | off | Container image tag-history local compute seam (`GET /api/v0/images/tag-history`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `w8bNarrowReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_INVESTIGATION_WORKFLOWS_COMPUTE` (env) | No | off | Investigation workflows list local compute seam (`GET /api/v0/investigation-workflows`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `d4ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_INVESTIGATION_WORKFLOWS_RESOLVE_COMPUTE` (env) | No | off | Investigation workflows resolve local compute seam (`POST /api/v0/investigation-workflows/resolve`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `d4ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_QUERY_PLAYBOOKS_COMPUTE` (env) | No | off | Query playbooks list local compute seam (`GET /api/v0/query-playbooks`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `d4ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_QUERY_PLAYBOOKS_RESOLVE_COMPUTE` (env) | No | off | Query playbooks resolve local compute seam (`POST /api/v0/query-playbooks/resolve`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `d4ReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE` (env) | No | off | Relationships catalog local compute (`POST /api/v0/relationships/catalog`, `eshu-hq/eshu-api#433`, dark by default; census `docs/internal/decisions/relationships-census.md`). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/relationships_boot.go` behind `d4ReadGate`, serving shared-key callers locally via the shared per-boot Neo4j-only `coreserve.NewCoreServeMux` (`DB: nil`, `GraphDriven: false`, `Profile: "production"`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`) over `graphread.QueryRunner.WithSpanName("relationships graph read")` with zero core-origin HTTP calls; anything else keeps `serveD4Terminated` byte for byte and opens nothing. Read once at boot. Fails closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core calls) when `ESHU_API_GRAPH_READ_*` is unconfigured (`401` externally at `d4ReadGate` when server `ESHU_API_KEY` is empty); `30s` `WaveComputeRequestBudget` expiry answers `503` + `Retry-After: 1`; keyless/junk cookie stays `401`; foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_RELATIONSHIPS_EDGES_COMPUTE` (env) | No | off | Relationships edges local compute (`POST /api/v0/relationships/edges`, `eshu-hq/eshu-api#434`, dark by default; census `docs/internal/decisions/relationships-census.md`). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/relationships_boot.go` behind `d4ReadGate`, sharing the same per-boot Neo4j-only `coreserve.NewCoreServeMux` over `graphread.QueryRunner.WithSpanName("relationships graph read")` with zero PostgreSQL pools and zero core-origin HTTP calls; anything else keeps `serveD4Terminated` byte for byte and opens nothing. Same fail-closed `503`, `30s` budget `503` + `Retry-After: 1`, `401`/relay auth matrix, and QA-only `graphread` consent scope as `ESHU_API_RELATIONSHIPS_CATALOG_COMPUTE`. Rollback: unset the flag |
| `ESHU_API_REPORT_BUNDLE_CAPTURE_COMPUTE` (env) | No | off | Report bundle capture local compute seam (`POST /api/v0/report/bundle/capture`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `leafbWaveGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_REPORT_BUNDLE_VALIDATE_COMPUTE` (env) | No | off | Report bundle validate local compute seam (`POST /api/v0/report/bundle/validate`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `leafbWaveGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_ANSWER_QUALITY_SCORE_COMPUTE` (env) | No | off | Storeless local compute for `POST /api/v0/answer-quality/score` (`eshu-hq/eshu-api#337`, `cli_support` family, epic `#69`, dark by default; census `docs/internal/decisions/answer-quality-score-census.md`). `1` or `true` (any case, trimmed) wires `cmd/eshu-api/answer_quality_score_boot.go` behind `leafbWaveGate`, serving shared-key callers locally (including `/api/v1/answer-quality/score` via `v1PrefixAliasMiddleware` and trailing-slash `404` matching core) through `coreserve.MountAnswerQualityScore` (`go/coreserve v0.9.4`, `DB: nil`, `Graph: nil`, zero `poolbudget` impact, `1 MiB` strict JSON body cap -> `413`, unknown/trailing/invalid JSON -> `400`, plain JSON and `application/eshu.envelope+json` parity) wrapped in the `30s` `WaveComputeRequestBudget` (`Retry-After: 1` `503` on expiry) and panic containment (`api/library_panic.go`, `eshu_api_library_panics_total{route="/api/v0/answer-quality/score"}`) with zero core-origin HTTP calls; anything else keeps `serveLeafBTerminated` byte for byte, reads nothing else, and opens zero OTEL providers. Read once at boot. When ON, trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses boot before touching `ESHU_API_KEY`, mounting, or telemetry. With empty `ESHU_API_KEY`, boot logs one `ERROR` naming missing `"enforcement source (shared key)"` and leaves the lane unwired without allocating telemetry (`401` externally at `leafbWaveGate`, local `503 backend_unavailable` `details.reason="unconfigured"` defense-in-depth on direct terminal calls). With non-empty `ESHU_API_KEY`, boot mounts only `POST /api/v0/answer-quality/score` and reuses or initializes shared OTEL providers via `waveTelemetry`. Foreign bearer and session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); keyless and junk/CSRF-only cookie callers keep `401`. Rollback: unset the flag |
| `ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` (env) | No | off | Semantic code hints local compute (`GET /api/v0/semantic/code-hints`, `eshu-hq/eshu-api#274`, epic `#69`, dark by default; census `docs/internal/decisions/semantic-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally (including `/api/v1/semantic/code-hints` via `semanticV1RewriteHandler` and trailing-slash `404` matching core) through `coreserve.NewCoreServeMux` (`Graph: nil`, `GraphDriven: false`, empty `Getenv`, `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`, `GovernanceAudit: nil`, `Governance` from `ESHU_GOVERNANCE_*`, `Profile: production`) wired by `cmd/eshu-api/semantic_boot.go` via lazy reuse of `b.findingsReader.source()` (`findings_read` pool, `"findings read"` store spans, `+0` grants / `+0` `poolbudget` terms over a strict subset of `DocumentationGrants`) and `waveTelemetry` (reusing `existingWaveTelemetry` including `b.findingsReader.tel`); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and touches no findings reader or OTEL config. Read once at boot. Trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses boot; malformed `ESHU_API_FINDINGS_READ_DSN`, invalid `ESHU_API_FINDINGS_READ_MAX_CONNS`, or primary-line pool-budget overflow refuses boot. Empty `ESHU_API_KEY` fails closed unwired (`401` at `w8bNarrowReadGate`, local `503` on direct terminal calls) without reading `ESHU_API_FINDINGS_READ_DSN` or opening OTEL providers; unset `ESHU_API_FINDINGS_READ_DSN` leaves shared-key callers on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, zero pool or OTEL providers opened, never calling `coreserve` with `DB == nil`); when `ESHU_API_FINDINGS_READ_DSN` is set, `findingsReaderRuntime.build()` opens `findings_read_pool` and reuses or opens `otel_providers` before `findingsread.Probe`, so a non-compatible or failing probe still leaves the semantic mux unwired on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, never calling `coreserve` with `DB == nil`). Each local call runs under the `30s` `WaveComputeRequestBudget` (`Retry-After: 1` `503` on expiry before headers are written). Foreign bearer and session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); keyless and junk-cookie callers keep `401`. Rollback: unset the flag |
| `ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE` (env) | No | off | Semantic documentation observations local compute (`GET /api/v0/semantic/documentation-observations`, `eshu-hq/eshu-api#275`, epic `#69`, dark by default; census `docs/internal/decisions/semantic-census.md`). `1` or `true` (any case, trimmed) serves shared-key callers locally (including `/api/v1/semantic/documentation-observations` via `semanticV1RewriteHandler` and trailing-slash `404` matching core) through `coreserve.NewCoreServeMux` (`Graph: nil`, `GraphDriven: false`, empty `Getenv`, `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`, `GovernanceAudit: nil`, `Governance` from `ESHU_GOVERNANCE_*`, `Profile: production`) wired by `cmd/eshu-api/semantic_boot.go` via lazy reuse of `b.findingsReader.source()` (`findings_read` pool, `"findings read"` store spans, `+0` grants / `+0` `poolbudget` terms over a strict subset of `DocumentationGrants`, shared with findings lanes and code-hints) and `waveTelemetry` (reusing `existingWaveTelemetry` including `b.findingsReader.tel`); anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls) and touches no findings reader or OTEL config. Read once at boot. Trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses boot; malformed `ESHU_API_FINDINGS_READ_DSN`, invalid `ESHU_API_FINDINGS_READ_MAX_CONNS`, or primary-line pool-budget overflow refuses boot. Empty `ESHU_API_KEY` fails closed unwired (`401` at `w8bNarrowReadGate`, local `503` on direct terminal calls) without reading `ESHU_API_FINDINGS_READ_DSN` or opening OTEL providers; unset `ESHU_API_FINDINGS_READ_DSN` leaves shared-key callers on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, zero pool or OTEL providers opened, never calling `coreserve` with `DB == nil`); when `ESHU_API_FINDINGS_READ_DSN` is set, `findingsReaderRuntime.build()` opens `findings_read_pool` and reuses or opens `otel_providers` before `findingsread.Probe`, so a non-compatible or failing probe still leaves the semantic mux unwired on local `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls, never calling `coreserve` with `DB == nil`). Each local call runs under the `30s` `WaveComputeRequestBudget` (`Retry-After: 1` `503` on expiry before headers are written). Foreign bearer and session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); keyless and junk-cookie callers keep `401`. Rollback: unset the flag |
| `ESHU_API_WORKLOADS_CONTEXT_COMPUTE` (env) | No | off | Workloads context local compute seam (`GET /api/v0/workloads/{workload_id}/context`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `entityReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_WORKLOADS_STORY_COMPUTE` (env) | No | off | Workloads story local compute seam (`GET /api/v0/workloads/{workload_id}/story`, epic `eshu-hq/eshu-api#69`, dark by default). `1` or `true` (any case, trimmed) routes shared-key callers to the local compute lane behind `entityReadGate`; anything else leaves the route failing closed locally (`503 backend_unavailable`, zero outbound calls). Read once at boot. With no registered leaf wirer (or an unready lane), shared-key callers fail closed locally with `503 backend_unavailable` (`details.reason="unconfigured"`, zero core-origin calls), keyless/bad-key callers keep `401`, and foreign bearer/session cookies require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Rollback: unset the flag |
| `ESHU_API_SURFACE_INVENTORY_COMPUTE` (env) | No | off | Storeless local compute for `GET /api/v0/surface-inventory` (`eshu-hq/eshu-api#312`, dark by default). `1` or `true` (any case, trimmed) serves shared-key requests locally through the single shared `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`, zero `poolbudget` entry) wrapped in bounded `30s` execution (`Retry-After: 1` `503` on expiry) and panic containment (`api/library_panic.go`); foreign credentials require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Read once at boot; when both this and `ESHU_API_VISUALIZATIONS_COMPUTE` are off, nothing else is read, no mux is built, and no OTEL providers open for this lane. With either flag on, trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses the boot. With `apiKey == ""`, boot logs one `ERROR` naming missing `"enforcement source (shared key)"`, leaves library slots `nil`, and opens no OTEL providers or mux; external HTTP callers receive `401 Unauthorized` from `g2ReadGate` (`api/g2_terminate.go:146`), while `library == nil -> local 503` (no `Retry-After`) is defense-in-depth for direct handler calls bypassing the gate. With non-empty `apiKey`, boot reuses an earlier active lane's `otelsdk` providers or builds lane-owned `otelsdk` providers (`GET /metrics` OTEL tail, OTLP gRPC `TracerProvider` when an OTLP endpoint is set, `otel_providers` closer). **#69 shared-key identity-lookup carve-out:** the local mux performs no identity-store lookup and writes zero governance-audit rows, excluding three cases from parity: (1) identity store unavailable (`503` + `DecisionUnavailable` row on core vs local served), (2) other identity-store error (`401` + denial row on core vs local served), (3) shared key also an issued scoped token (scoped principal on core vs shared principal locally). Pre-live checks: owner acceptance of the carve-out, check shared key hash absent from identity token table and value absent from `ESHU_SCOPED_TOKENS_FILE`, confirm alerting on `DecisionUnavailable` / `eshu_dp_auth_identity_store_unavailable_total`, and verify `core-api` runs `ESHU_QUERY_PROFILE` unset/`"production"` with matching `ESHU_API_V0_SUNSET_DATE`. See `docs/internal/decisions/surface-inventory-census.md` and `contracts/surface-inventory-compute.md` |
| `ESHU_API_VISUALIZATIONS_COMPUTE` (env) | No | off | Storeless local compute for `POST /api/v0/visualizations/derive` (`eshu-hq/eshu-api#445`, dark by default). `1` or `true` (any case, trimmed) shares the single boot-built `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`, zero `poolbudget` entry) and `otelsdk` providers with `ESHU_API_SURFACE_INVENTORY_COMPUTE` for shared-key requests under the same `30s` deadline, panic containment, `ESHU_QUERY_PROFILE` boot check, empty-`apiKey` (`401` at `g2ReadGate` externally; `library == nil -> local 503` defense-in-depth), fail-closed `401` on foreign credentials without `ESHU_API_UNIFIED_AUTH=1`, #69 shared-key identity-lookup carve-out (three excluded behaviors + zero local governance audit rows), and pre-live-enablement checks. See `docs/internal/decisions/visualizations-census.md` and `contracts/visualizations-compute.md` |
| `ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE` (env) | No | off | Storeless local compute for `GET /api/v0/collector-extraction-readiness` (`eshu-hq/eshu-api#206`) and `GET /api/v0/collector-extraction-readiness/{family}` (`eshu-hq/eshu-api#207`, dark by default). `1` or `true` (any case, trimmed) serves shared-key `GET` and `HEAD` requests locally through `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`, empty `Getenv`, `ScopedTokenResolver: nil`, `GovernanceAudit: nil`, `Profile: production`, zero `poolbudget` entry) wrapped in bounded `30s` execution (`Retry-After: 1` `503` on expiry) and panic containment (`api/library_panic.go`, emitting only closed route patterns `/api/v0/collector-extraction-readiness` and `/api/v0/collector-extraction-readiness/{family}`); multi-segment paths under `{family}/` reject locally with `404` without touching the library; foreign credentials require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Read once at boot; while off, nothing else is read, no mux is built, and no OTEL providers open. With the flag on, trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses the boot. With `apiKey == ""`, boot logs one `ERROR` naming missing `"enforcement source (shared key)"`, leaves the library slot `nil`, and opens no OTEL providers or mux (`401` externally at `g2ReadGate`, local `503` defense-in-depth on direct calls). With non-empty `apiKey`, boot reuses an earlier active lane's `otelsdk` providers or builds lane-owned `otelsdk` providers. Carries the same `#69` shared-key identity-lookup carve-out and pre-live checks as the storeless G2 lanes. Rollback: unset the flag |
| `ESHU_API_SERVICE_REPORT_COMPUTE` (env) | No | off | Storeless local compute for `POST /api/v0/service/report/compose` (`eshu-hq/eshu-api#442`, `cli_support` family, dark by default). `1` or `true` (any case, trimmed) serves shared-key requests locally through `coreserve.MountServiceReportCompose` (`DB: nil`, `Graph: nil`, zero `poolbudget` entry) wrapped in bounded `30s` execution (`Retry-After: 1` `503` on expiry) and panic containment (`api/library_panic.go`, `eshu_api_library_panics_total{route="/api/v0/service/report/compose"}`); foreign credentials require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`). Read once at boot; while off, nothing else is read, no mux is built, and no OTEL providers open. With the flag on, trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses the boot. With `apiKey == ""`, boot logs one `ERROR` naming missing `"enforcement source (shared key)"`, leaves the library slot `nil`, and opens no OTEL providers or mux; external HTTP callers receive `401 Unauthorized` from `leafbWaveGate`, while `library == nil -> local 503` (no `Retry-After`) is defense-in-depth for direct calls. With non-empty `apiKey`, boot reuses an earlier active lane's `otelsdk` providers or builds lane-owned `otelsdk` providers (`GET /metrics` OTEL tail, OTLP gRPC `TracerProvider` when an OTLP endpoint is set, `otel_providers` closer). Carries the same `#69` shared-key identity-lookup carve-out and pre-live checks as the storeless G2 lanes. See `docs/internal/decisions/service-report-census.md` and `contracts/service-report-compute.md` |
| `ESHU_API_CAPABILITIES_COMPUTE` (env) | No | off | Capabilities local compute (`eshu-hq/eshu-api#197`, epic #69, dark by default; census `docs/internal/decisions/capabilities-census.md`). `1` or `true` (any case, trimmed) serves `GET /api/v0/capabilities` (and its `/api/v1/capabilities` alias and trailing-slash 404 twin) for shared-key callers locally through the pinned `coreserve` library mux over the embedded generated capability catalog (`DB: nil`, `Graph: nil`, empty `Getenv` allowlist, `GovernanceAudit: nil`, `Profile: production`); anything else fails closed locally via `serveLeafBTerminated` (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off nothing else is read and no mux builds. Pure in-memory static read: zero PostgreSQL connections, zero Neo4j connections, zero `poolbudget` impact. Non-key Bearers (scoped tokens, OIDC) and browser session cookies (`eshu_session`, `__Host-eshu_session`) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less, junk-cookie, CSRF-only-cookie, and empty-key callers keep the standing local `401` with zero core contact. On with no enforcement source (empty `ESHU_API_KEY` and no `ESHU_SCOPED_TOKENS_FILE`) logs one error and leaves the lane unmounted (local `503` defense-in-depth, gate `401` on empty key); a configured-but-broken `ESHU_SCOPED_TOKENS_FILE` refuses the boot. Rollback is unsetting this flag |
| `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` (env) | No | off | Component-extensions filesystem-readback local compute (`eshu-hq/eshu-api#210` `GET /api/v0/component-extensions`, `#211` `GET /api/v0/component-extensions/{component_id}/diagnostics`, epic #69, dark by default). `1` or `true` (any case, trimmed) serves shared-key callers on both routes (and their `/api/v1` aliases and trailing-slash `404` twins) locally through `coreserve.NewCoreServeMux` (`DB: nil`, `Graph: nil`, `ComponentHome: strings.TrimSpace(getenv("ESHU_COMPONENT_HOME"))`, empty `Getenv` allowlist, zero `ComponentPolicy`, `ScopedTokenResolver: nil`, `BrowserSessionResolver: nil`, `GovernanceAudit: nil`, `Profile: production`) under a `30 s` `ComponentExtensionsRequestBudget` (`Retry-After: 1` `503` on expiry) with zero PostgreSQL pools, zero Neo4j handles, zero `poolbudget` terms, and zero core-origin HTTP calls. Anything else keeps both routes on `serveCompextTerminated` byte for byte, reads only this flag, and opens zero OTEL providers. Read once at boot. **Fail-closed boot guards when ON:** (1) trimmed `ESHU_QUERY_PROFILE` neither `""` nor `"production"` refuses boot, and (2) any non-empty (after `strings.TrimSpace`) trust/provenance policy env var (`ESHU_COMPONENT_TRUST_MODE`, `ESHU_COMPONENT_ALLOW_IDS`, `ESHU_COMPONENT_ALLOW_PUBLISHERS`, `ESHU_COMPONENT_REVOKE_IDS`, `ESHU_COMPONENT_REVOKE_PUBLISHERS`, `ESHU_COMPONENT_CORE_VERSION`, `ESHU_COMPONENT_PROVENANCE_CERTIFICATE_IDENTITY`, `ESHU_COMPONENT_PROVENANCE_OIDC_ISSUER`, `ESHU_COMPONENT_PROVENANCE_PREDICATE_TYPE`, `ESHU_COMPONENT_COSIGN_BINARY`) refuses boot because `coreserve v0.9.1` cannot mirror non-zero `ComponentPolicy`. With `ESHU_COMPONENT_HOME` unset, local reads return core's `503 component_registry_unavailable` (no `Retry-After`). With empty `ESHU_API_KEY`, boot logs one `ERROR` naming missing `"enforcement source (shared key)"`, leaves the library slot nil (external `401` at `compextReadGate`; direct-call local `503` defense-in-depth), and opens zero OTEL providers. Non-key Bearers (scoped tokens, OIDC) and browser session cookies (`eshu_session`, `__Host-eshu_session`) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less and junk-cookie callers keep taking dest `401`. Rollback is unsetting this flag |
| `ESHU_COMPONENT_HOME` (env) | Only with `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` on | empty | Local component-extension registry directory (`eshu-hq/eshu-api#210`, `#211`), read (trimmed) at boot only when `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` is on and a shared key (`ESHU_API_KEY`) is configured. Passed to `coreserve.CoreServeDeps.ComponentHome` for read-only filesystem readback (`registry.json` and installed package manifests); never echoed in responses or logs. When empty, both routes answer core's `503 component_registry_unavailable` locally without `Retry-After` |
| `ESHU_API_ASK_COMPUTE` (env) | No | off | Ask local compute (`eshu-hq/eshu-api#338`, epic #69, dark by default; census `docs/internal/decisions/ask-census.md`). `1` or `true` (any case, trimmed) serves `POST /api/v0/ask` (and its `/api/v1/ask` alias and trailing-slash `404` twin) for shared-key callers locally through `coreserve.BuildAsk` (`coreserve v0.9.0`) with zero direct PostgreSQL handles, zero direct Neo4j handles, and zero `poolbudget` impact; anything else fails closed locally via `serveLeafBTerminated` (`503 backend_unavailable`, zero outbound calls). Read once at boot; while off, `POST /api/v0/ask` is never mounted (`503 backend_unavailable`), and `coreserve.BuildAsk` plus the Ask env keys are skipped completely when both `ESHU_API_ASK_COMPUTE` and `ESHU_API_STATUS_COMPUTE` are off (when `ESHU_API_STATUS_COMPUTE` is on with `ESHU_API_ASK_COMPUTE` off, `BuildAsk` still runs once via `askGateGetenv` to wire `NarrationPosture()` for `GET /api/v0/status/answer-narration`). When ON, the built Ask handler is attached even when `ESHU_ASK_ENABLED` is unset or false so `POST /api/v0/ask` answers core's exact default-off `503` JSON (`{"state":"unavailable","reason":"ask is not enabled; ..."}`) locally with zero core-origin contact. Inner read-only MCP tool calls dispatch in-process through a deferred `Server.Handler` (reusing enabled local lanes and failing closed locally for unconfigured ones). Environment access passes through an allowlisted, collision-guarded `askGateGetenv` exposing ONLY the 5 static Ask keys (`ESHU_ASK_ENABLED`, `ESHU_ASK_NARRATION_ENABLED`, `ESHU_ASK_MAX_ITERATIONS`, `ESHU_ASK_MAX_TOOL_CALLS_PER_TURN`, `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`) plus at most 1 safe `credential_source.handle` env var name from the selected `agent_reasoning` profile when `kind == "environment_variable"` (handles colliding case-insensitively with runtime secrets, DSNs, flags, or standard process env vars such as `ESHU_*`, `PG*`, `DATABASE_*`, `NEO4J_*`, `OTEL_*`, `AWS_*`, `GITHUB_*`, `GH_*`, `KUBERNETES_*`, `PATH`, `HOME` are rejected and fail closed to default-off `503`). Per-request write deadlines are managed via `http.ResponseController.SetWriteDeadline` for both sync JSON and SSE (`Accept: text/event-stream`), clearing the global `45 s` `serverWriteTimeout` while the engine runs and bounding each socket `Write`/`Flush` and final flush at `45 s`. Non-key Bearers (scoped tokens, OIDC) and browser session cookies (`eshu_session`, `__Host-eshu_session`) require `ESHU_API_UNIFIED_AUTH=1` (otherwise `401`); credential-less, junk-cookie, CSRF-only-cookie, and empty-key callers keep the standing local `401` with zero core contact. Rollback is unsetting this flag |
| `ESHU_API_ADMIN_MUTATION_<OP>_COMPUTE` (env, 11 flags) | No | off | Per-operation admin mutation local compute (`eshu-hq/eshu-api#497`, dark by default). One flag per mutation route, no master flag; see [Admin mutation lanes](#admin-mutation-lanes-s3-host). Only `workflow_retire_unclaimed`, `replay`, `collector_failures_acknowledge`, `reopen`, `dead_letter`, `skip`, `backfill`, `reindex`, `refinalize`, `recover_generations` and `repository_retirements` can serve locally on this build, and only with their writer pool below (and the audit pool for every lane but `refinalize`, which mounts with no audit appender); any other set flag turns its route into a permanent local 503 |
| `ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `workflow_retire_unclaimed` lane (`eshu-hq/eshu-api#336`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_REPLAY_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `replay` lane (`eshu-hq/eshu-api#331`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_REPLAY_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `collector_failures_acknowledge` lane (`eshu-hq/eshu-api#320`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_REOPEN_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `reopen` lane (`eshu-hq/eshu-api#330`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_REOPEN_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_DEAD_LETTER_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `dead_letter` lane (`eshu-hq/eshu-api#323`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_DEAD_LETTER_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_SKIP_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `skip` lane (`eshu-hq/eshu-api#334`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_SKIP_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_BACKFILL_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `backfill` lane (`eshu-hq/eshu-api#318`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_BACKFILL_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_REINDEX_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `reindex` lane (`eshu-hq/eshu-api#329`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_REINDEX_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_REFINALIZE_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `refinalize` lane (`eshu-hq/eshu-api#328`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503. No audit pool is needed for this lane; the audit DSN is ignored when only it is on |
| `ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `repository_retirements` lane (`eshu-hq/eshu-api#333`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's 105-row manifest for the operation plus the schema probe rows, on PostgreSQL 18 or newer (the wirer refuses older servers). Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_REFINALIZE_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `recover_generations` lane (`eshu-hq/eshu-api#327`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's 21-row manifest for the operation plus the schema probe rows. Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `scope_retirements` lane (`eshu-hq/eshu-api#878`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's 17-row manifest for the operation plus the schema probe rows, on PostgreSQL 18 or newer (the wirer refuses older servers). Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_DSN` (env, secret) | Only with that flag on | empty | Writer DSN of the `nvd_baseline_trip_close` lane (core `eshu#11135`/`#13131`). Read only with the flag on. Connect as a non-superuser primary role holding exactly core's 3-row / 19-unit manifest for `vulnerability_nvd_baseline_trip_latches` plus the schema probe rows (zero `INSERT` or `DELETE` grants). Unset leaves the lane on the local 503 |
| `ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_MAX_CONNS` (env) | No | `2` | Per-replica writer pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_ADMIN_WRITE_AUDIT_DSN` (env, secret) | Only with a mutation lane on | empty | Governance audit role DSN for the admin mutation lanes. Read only when a lane with a handler is on. A separate login from every writer role, holding only core's audit append manifest plus the schema probe rows. Unset leaves the lane on the local 503 (except the `refinalize` lane, which mounts with no audit appender) |
| `ESHU_API_ADMIN_WRITE_AUDIT_MAX_CONNS` (env) | No | `2` | Per-replica audit pool ceiling, from `2` up; set without the DSN refuses the boot |
| `ESHU_API_DRAIN_READINESS_DELAY` (env) | No | `5s` | Go duration. After the first SIGTERM or SIGINT, `/readyz` answers `503` with reason `draining` and the process keeps serving every request for this long before it closes the listener, while the endpoint removal propagates. `0s` is allowed (use it when the chart sleeps in a native `preStop`). Ceiling `60s`; above the ceiling, negative, or unparsable refuses the boot and names the variable. Every SIGTERM or SIGINT waits this long, even with no request in flight |
| `ESHU_API_DRAIN_BUDGET` (env) | No | `60s` | Go duration. How long in-flight requests get to finish after the listener closes. Floor `57s` (read 10 s + write 45 s + 2 s ledger finalize), ceiling `10m`; below the floor, above the ceiling, negative, or unparsable refuses the boot and names the variable. When any long-running admin mutation lane (`#327` `recover_generations`, `#328` `refinalize`, `#333` `repository_retirements`; `360s` execution budget + `15s` write headroom) is enabled, boot enforces the derived `387s` floor (read 10 s + write 375 s + 2 s finalize; set `ESHU_API_DRAIN_BUDGET` to at least `390s` and Kubernetes `terminationGracePeriodSeconds` to at least `420s`) and refuses the default `60s` budget |
| `ESHU_API_V0_SUNSET_DATE` (env) | No | `Thu, 01 Jul 2027 00:00:00 GMT` | Date sent in the `Sunset` header on `/api/v0/*` replies. While any compute lane is on, it must equal core-api's value (see below) |

A quick example:

```bash
ESHU_API_KEY='change-me' /tmp/eshu-api --addr :8080
```

`ESHU_API_V0_SUNSET_DATE` has to be an RFC 1123 date. If it doesn't
parse, we quietly fall back to the default above rather than failing
the boot over a header.

`/api/v0/*` replies carry `Deprecation` and this `Sunset` header; `/api/v1/*`
calls run the same local handlers after rewriting the path and never
carry `Deprecation` or `Sunset`.

## About the API key

The key travels by env only. There's no flag for it, and that's on
purpose: flags show up in process listings, env values don't. Callers
send the same value back as `Authorization: Bearer <key>`.

If you leave `ESHU_API_KEY` unset, the service still starts, but every
gated `/api/*` call gets a `401`. Empty means fail closed, never fail
open.

## Which routes need a token, and which don't

Here's the part people get wrong, so let's be precise. This page is
the home of the public-route carve-outs — other pages summarise and
link here.

Most `/api/*` routes need a valid Bearer token, and a missing or wrong
token gets a `401`. But not all of them do. Twenty `/api/*` routes
register outside the auth gate in `api/router.go` and
`api/router_auth.go`, because they run
before a caller can have a credential: first-run setup, signing in,
and the pages that help you sign in. They are:

- Setup wizard (4): `GET /api/v0/auth/setup-state`,
  `POST /api/v0/auth/setup/claim`, `POST /api/v0/auth/setup/admin`,
  `POST /api/v0/auth/setup/mfa`
- Local session, pre-auth (4): `POST /api/v0/auth/local/login`,
  `POST /api/v0/auth/local/invitations/accept`,
  `POST /api/v0/auth/local/break-glass/session`,
  `POST /api/v0/auth/local/password/rotate`
- OIDC sign-in (2): `GET /api/v0/auth/oidc/login`,
  `GET /api/v0/auth/oidc/callback`
- GitHub sign-in (2): `GET /api/v0/auth/github/login`,
  `GET /api/v0/auth/github/callback`
- SAML sign-in (3):
  `GET /api/v0/auth/saml/providers/{provider_id}/metadata`,
  `GET /api/v0/auth/saml/providers/{provider_id}/login`,
  `POST /api/v0/auth/saml/providers/{provider_id}/acs`
- Docs and login picker (4): `GET /api/v0/docs`, `GET /api/v0/redoc`,
  `GET /api/v0/auth/providers`, `GET /api/v0/auth/sign-in-policy`
- Spec (1): `GET /api/v0/openapi.json` (exact path only — the
  trailing-slash twin sits behind the auth gate, like the login-picker
  twins)

Public here means "no shared-key check at this layer", not "no checks
at all". These routes execute local pre-auth discovery, login/callback,
or setup-state compute handlers (or fail closed locally with `503
backend_unavailable` when their compute flag or store is unconfigured;
setup seals with `410` once an identity exists). Method matters too: a
non-GET spelling of a public GET keeps the usual `401`, and
unregistered trailing-slash spellings hit the gated `/api/` fallback
(`401` unauthenticated, `503 backend_unavailable` authenticated, zero
outbound core relay). If you're auditing the surface, read
the registration comments in `api/router.go` and `api/router_auth.go`
alongside this list.
They're the source of truth.

Everything else under `/api/*` sits behind the gate. Like the core,
we serve `GET /api/v0/openapi.json` publicly (exact path only), so it
is listed above instead of here.

Outside `/api/*`, `GET /health`, `GET /readyz`, and `GET /metrics` are
public and answered locally. They never disclose any key or DSN.

`GET /health` always answers `200`: it reports `status`, `service`, and
the served contract versions. `GET /readyz` is the readiness gate: once
the process has begun its graceful drain it answers `503` with reason
`draining`; otherwise it runs `localReadyCheck` (the 2 s bounded PG ping
over `auth_session` and `auth_audit` when `ESHU_API_UNIFIED_AUTH=1`, or
ready immediately when no local readiness check is registered) with zero
core TCP dial, returning `200` (`status: "ok"`) or `503` (`status:
"unavailable"`, closed failure reason in `details.reason`). Every verdict
files `eshu_api_readiness_total{result,reason}`, so a failing probe is
visible on `/metrics` without reading the probe body. Point the
Kubernetes readiness probe at `/readyz`, never `/health`.

## Server timeouts

The production server bounds every connection, so no slow client can
hold a worker indefinitely:

| Bound | Value | Why |
| --- | --- | --- |
| `ReadHeaderTimeout` | 5 s | First bound a slow client meets |
| `ReadTimeout` | 10 s | Bounds the full request read, body included |
| `WriteTimeout` | 45 s | Clears the 30 s compute request budget with room for response writes |
| `IdleTimeout` | 60 s | Recycles idle keep-alive connections |

Shutdown drain (`eshu-hq/eshu-api#499`) never changes these bounds. A
lane that adds a handler budget above `WriteTimeout` must raise the
`57s` drain floor in the same change (see [Operate](../guides/operate.md)).

When `ESHU_API_UNIFIED_AUTH=1` is wired, scoped tokens, OIDC bearers, and
browser session cookies verify locally via `authLibraryChain`; when
unified auth is unconfigured, foreign credential classes fail closed
locally (`401 authentication_required`) with zero outbound core relay.

## Admin mutation lanes (S3 host)

Each of the twelve admin mutation routes has its own flag. Each flag
is read once at boot. `1` or `true` (any case, trimmed) switches that
operation on. Anything else, including unset, leaves it off. There is
no master flag, and one operation's flag never moves another route.

| Operation | Route | Flag |
| --- | --- | --- |
| `workflow_retire_unclaimed` | `POST /api/v0/admin/workflow-retire-unclaimed` | `ESHU_API_ADMIN_MUTATION_WORKFLOW_RETIRE_UNCLAIMED_COMPUTE` |
| `collector_failures_acknowledge` | `POST /api/v0/admin/collector-failures/acknowledge` | `ESHU_API_ADMIN_MUTATION_COLLECTOR_FAILURES_ACKNOWLEDGE_COMPUTE` |
| `replay` | `POST /api/v0/admin/replay` | `ESHU_API_ADMIN_MUTATION_REPLAY_COMPUTE` |
| `reopen` | `POST /api/v0/admin/reopen` | `ESHU_API_ADMIN_MUTATION_REOPEN_COMPUTE` |
| `refinalize` | `POST /api/v0/admin/refinalize` | `ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE` |
| `recover_generations` | `POST /api/v0/admin/recover-generations` | `ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE` |
| `backfill` | `POST /api/v0/admin/backfill` | `ESHU_API_ADMIN_MUTATION_BACKFILL_COMPUTE` |
| `dead_letter` | `POST /api/v0/admin/dead-letter` | `ESHU_API_ADMIN_MUTATION_DEAD_LETTER_COMPUTE` |
| `skip` | `POST /api/v0/admin/skip` | `ESHU_API_ADMIN_MUTATION_SKIP_COMPUTE` |
| `reindex` | `POST /api/v0/admin/reindex` | `ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE` |
| `repository_retirements` | `POST /api/v0/admin/repository-retirements` | `ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE` |
| `scope_retirements` | `POST /api/v0/admin/scope-retirements` (plus `GET /api/v0/admin/scope-retirements/{id}`) | `ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE` |
| `nvd_baseline_trip_close` | `POST /api/v0/admin/nvd-baseline-trip/close` | `ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE` |

The slash twin and the `/api/v1` alias of each route follow the same
flag. The shared-key gate does not change: with the flag on or off,
only the shared key passes, and every other caller gets the same local
`401` as today.

- **Off (the default):** the boot reads only these thirteen variables. The
  route fails closed locally (`503 backend_unavailable`, `reason:
  "unconfigured"`, no `Retry-After`).
- **On and configured:** the operation handler runs in this process with
  core's shared auth context and makes no core call. Each operation
  needs its own handler, added by its own change.
- **On and unconfigured:** the route answers a local `503
  backend_unavailable` with `details.reason` `unconfigured`, no
  `Retry-After`, and never relays. The boot logs one error line,
  `admin mutation lane is on but unconfigured`, naming the operation,
  the flag, and what is missing. A missing piece never refuses the boot.
  Only a handler's own invalid configuration refuses it.

On this build only `workflow_retire_unclaimed`, `replay`,
`collector_failures_acknowledge`, `reopen`, `dead_letter`, `skip`,
`backfill`, `reindex`, `refinalize`, `recover_generations` and
`repository_retirements` have a handler (see the next sections). The
boot injects core's shared auth context
(`ContextWithSharedAuthContext`, coreserve v0.6.2) after the shared key
passes. Every other flag lands in the unconfigured case: setting one
turns that mutation into a permanent local `503` on every replica that
carries it. Merging this host enables nothing; each operation gets its
own enablement change. In particular `repository_retirements` stays
unconfigured-`503` on this build even though the pinned coreserve v0.6.2
exports its mount: no wirer is registered (eshu-hq/eshu-api#333).

### `workflow_retire_unclaimed` lane

With its flag on, the route runs core's own handler
(`MountAdminWorkflowRetireUnclaimed`, behind core's shared-principal
guard) in this process. It needs all of these, or it answers the local
`503` and logs what is missing:

- the writer pool (`ESHU_API_ADMIN_WRITE_WORKFLOW_RETIRE_UNCLAIMED_DSN`)
  and the audit pool (`ESHU_API_ADMIN_WRITE_AUDIT_DSN`), on two different
  logins. Both open lazily through core's bounded connector, with
  `search_path` forced to `public` and the primary pin;
- a boot schema probe of each role against core's manifest (5 s bound).
  Only `compatible` serves. `unknown` (a database ahead of the pinned
  core, which logs one WARN), `incompatible` and a failed probe each
  leave the lane on the `503`. A failed probe clears on the next restart,
  so a primary outage at boot needs a restart once the primary is back;
  `unknown` clears only after eshu-api re-pins to a core that embeds the
  newer migrations;
- a working governance audit appender. The lane never runs with audit
  off, which is stricter than core.

With no writer DSN set, nothing opens: the audit pool and the lane's OTEL
providers stay closed even when the audit DSN is present, and the lane
answers the local `503`.

Invalid pool configuration refuses the boot: a ceiling without its DSN,
an unparseable DSN, the two pools on one login, or a primary-line budget
that the writer and audit pools overrun together with the auth library
pools. The pools publish `eshu_api_db_pool_*` gauges under
`pool="admin_mutation_workflow_retire_unclaimed"` and
`pool="admin_mutation_audit"`, and close at drain as
`admin_mutation_pools`. With `ESHU_API_AUTH_COMPUTE` off the lane builds
its own OTEL providers, so `GET /metrics` also carries the OTEL registry.

### `replay` lane

With `ESHU_API_ADMIN_MUTATION_REPLAY_COMPUTE` on, `POST /api/v0/admin/replay`
runs core's own handler (`MountAdminReplay`, behind core's shared-principal
guard) in this process, with the same requirements and failure behavior as
the `workflow_retire_unclaimed` lane: the writer pool
(`ESHU_API_ADMIN_WRITE_REPLAY_DSN`, pool label `admin_mutation_replay`) and
the shared audit pool on two logins, a passing boot schema probe of each
role, and a working audit appender; anything missing answers the local
`503`. The body's `idempotency_key` is mandatory and is claimed on
`admin_replay_requests`, the ledger core shares with reopen, so a key one
of them used answers `409` on the other. Core caps nothing on the body's
`limit` (default 100) and this lane adds no cap; see
[331-replay.md](../internal/decisions/admin-mutations/331-replay.md).

### `collector_failures_acknowledge` lane

With its flag on, the route runs core's own handler
(`MountAdminCollectorFailuresAcknowledge`, behind core's shared-principal
guard) in this process. The rules of the `workflow_retire_unclaimed` lane
above apply unchanged, with its own writer pool
(`ESHU_API_ADMIN_WRITE_COLLECTOR_FAILURES_ACKNOWLEDGE_DSN`, gauges under
`pool="admin_mutation_collector_failures_acknowledge"`) beside the shared
audit pool. With several lanes on, every writer login and the audit login must
all differ, or the boot refuses.

The handler reads the collector instance projection, not its
configuration: an enabled instance whose projection is not current
answers `500` "collector terminal failure acknowledgement failed" on this
lane (with the flag off it fails closed locally with `503
backend_unavailable`). Keep the flag off until no enabled instance
reports a stale projection.

### `reopen` lane

With `ESHU_API_ADMIN_MUTATION_REOPEN_COMPUTE` on, `POST /api/v0/admin/reopen`
runs core's own handler (`MountAdminReopen`, behind core's shared-principal
guard) in this process, with the same requirements and failure behavior as
the `workflow_retire_unclaimed` lane: the writer pool
(`ESHU_API_ADMIN_WRITE_REOPEN_DSN`, pool label `admin_mutation_reopen`) and
the shared audit pool on two logins, a passing boot schema probe of each
role, and a working audit appender; anything missing answers the local
`503`. The body's `idempotency_key` is mandatory and is claimed on
`admin_replay_requests`, the ledger core shares with replay, so a key one
of them used answers `409` on the other. Core clamps the body's `limit` to
1000 (also the default). Core's reopen transaction sets a 5 s
`lock_timeout`, which also bounds the wait on the scope row fence: a reopen
that waits longer answers `500` and leaves its key in progress, so a retry
needs a new key. This lane adds no cap, retry or timeout of its own; see
[330-reopen.md](../internal/decisions/admin-mutations/330-reopen.md).

### `dead_letter` lane

With `ESHU_API_ADMIN_MUTATION_DEAD_LETTER_COMPUTE` on,
`POST /api/v0/admin/dead-letter` runs core's own handler
(`MountAdminDeadLetter`, behind core's shared-principal guard) in this
process, with the same requirements and failure behavior as the
`workflow_retire_unclaimed` lane: the writer pool
(`ESHU_API_ADMIN_WRITE_DEAD_LETTER_DSN`, pool label
`admin_mutation_dead_letter`) and the shared audit pool on two logins, a
passing boot schema probe of each role, and a working audit appender;
anything missing answers the local `503`. The `Idempotency-Key` header is
optional and is claimed on `admin_replay_requests`, the ledger core shares
with replay, reopen, backfill, skip and reindex, so a key one of them used
answers `409` on another; without the header the request runs keyless and
re-runs converge on the same `dead_letter` state. Core defaults the body's
`limit` to 100 with no upper cap and the lock has no `SKIP LOCKED`, so a
dead-letter can wait on a row another writer holds. This lane adds no cap,
retry or timeout of its own; see
[323-dead-letter.md](../internal/decisions/admin-mutations/323-dead-letter.md).

### `skip` lane

With `ESHU_API_ADMIN_MUTATION_SKIP_COMPUTE` on, `POST /api/v0/admin/skip`
runs core's own handler (`MountAdminSkip`, behind core's shared-principal
guard) in this process, with the same requirements and failure behavior as
the `workflow_retire_unclaimed` lane: the writer pool
(`ESHU_API_ADMIN_WRITE_SKIP_DSN`, pool label `admin_mutation_skip`) and
the shared audit pool on two logins, a passing boot schema probe of each
role, and a working audit appender; anything missing answers the local
`503`. The `Idempotency-Key` header is optional: keyless requests run
convergent with no ledger row, while a sent key is claimed on
`admin_replay_requests`, the ledger core shares with replay, reopen and
every other keyed D7 operation, so a key one of them used answers `409`
on another. A keyed skip resolves the selector before the claim, so an
ambiguous selector answers `409` with the key unconsumed. Core caps the
update at 100 rows; see
[334-skip.md](../internal/decisions/admin-mutations/334-skip.md).
### `reindex` lane
With `ESHU_API_ADMIN_MUTATION_REINDEX_COMPUTE` on, `POST /api/v0/admin/reindex`
runs core's own handler (`MountAdminReindex`, behind core's shared-principal
(`ESHU_API_ADMIN_WRITE_REINDEX_DSN`, pool label `admin_mutation_reindex`) and
`503`. The default `workspace` scope upserts one fleet watermark for the
`repository` ingester; `scope: repository` with 1 to 100 selectors resolves
each selector through the repository catalog over the same writer pool and
upserts one watermark per git default-branch scope. The `Idempotency-Key`
header is optional and is claimed on `admin_replay_requests`, the ledger
core shares with replay, so a key one of them used answers `409` on the
other. The repository scope resolves every selector before the claim, so an
unresolved selector answers 400 and leaves the key unconsumed. This lane
adds no cap, retry or timeout of its own; see
[329-reindex.md](../internal/decisions/admin-mutations/329-reindex.md).

### `refinalize` lane

With `ESHU_API_ADMIN_MUTATION_REFINALIZE_COMPUTE` on, `POST /api/v0/admin/refinalize`
runs core's own handler (`MountAdminRefinalize`, behind core's shared-principal
guard) in this process, with only the writer pool
(`ESHU_API_ADMIN_WRITE_REFINALIZE_DSN`, pool label `admin_mutation_refinalize`)
and a passing boot schema probe of the writer role against core's 18-row
refinalize manifest; anything missing answers the local `503`. There is no
audit appender, no audit event, no idempotency key, and no ledger row: the
body carries only `scope_ids` (empty or missing answers 400), the second run
over the same scopes converges (guarded counters zeroed), and a busy fence
answers `409 blocked/claim_fence_busy` after core's cumulative fence budget
(about 30 s). A refinalize that outlasts the 30 s OFF relay bound keeps
running ON while the OFF lane would have cut at 30 s, so parity holds only
inside the OFF bound; the server 45 s write timeout and the drain budget are
unchanged. This lane adds no cap, retry or timeout of its own; see
[328-refinalize.md](../internal/decisions/admin-mutations/328-refinalize.md).
From coreserve v0.8.2 the writer manifest moves `fact_work_items.attempt_count`
from UPDATE to SELECT: grant that SELECT to the writer role before rolling a
v0.8.2 build, or the probe answers `privilege_missing` and the lane serves the
local `503`. Keep the UPDATE until no v0.8.1 build can run.

### `recover_generations` lane

With `ESHU_API_ADMIN_MUTATION_RECOVER_GENERATIONS_COMPUTE` on,
`POST /api/v0/admin/recover-generations` runs core's own handler
(`MountAdminRecoverGenerations`, behind core's shared-principal guard) in
this process, with the writer pool
(`ESHU_API_ADMIN_WRITE_RECOVER_GENERATIONS_DSN`, pool label
`admin_mutation_recover_generations`) and the shared audit pool on two
logins, a passing boot schema probe of each role against core's 21-row
recover-generations manifest (writer; from coreserve v0.8.2 it needs SELECT,
not UPDATE, on `fact_work_items.attempt_count`, as the `refinalize` lane
above) and the audit append manifest (audit), and a working audit appender; anything missing answers the local
`503`. The body carries the mandatory `reason` and `idempotency_key`
(each missing answers 400 with its refused audit event); the key is
claimed on `admin_replay_requests`, the ledger core shares with replay,
reopen, backfill, dead-letter, skip and reindex, so a key one of them
completed answers `409` on another, a completed key replays with
`duplicate: true`, and a key reused with a different scope set (or
between a scoped and an `all_scopes` request) answers `409`. A key whose
rebuild was fenced out or crashed between claim and finalize stays
`in_progress` and answers `409` until a new key rebuilds. A rebuild that
left scopes out is still accepted, under the `_partial` audit reason.
`all_scopes` rebuilds every recoverable scope and lengthens the table
fence hold with the scope count. Parity with the OFF relay holds only
inside the 30 s OFF bound; the server 45 s write timeout and the drain
budget are unchanged. This lane adds no cap, retry or timeout of its
own; see
[327-recover-generations.md](../internal/decisions/admin-mutations/327-recover-generations.md).

### `repository_retirements` lane

With `ESHU_API_ADMIN_MUTATION_REPOSITORY_RETIREMENTS_COMPUTE` on, `POST
/api/v0/admin/repository-retirements` runs core's own handler
(`MountAdminRepositoryRetirements`, behind core's shared-principal
guard) in this process, with the writer pool
(`ESHU_API_ADMIN_WRITE_REPOSITORY_RETIREMENTS_DSN`, pool label
`admin_mutation_repository_retirements`), the audit pool, a passing
boot schema probe of both roles against core's 105-row manifest (plus
the schema probe rows), and PostgreSQL 18 or newer (the wirer reads
`server_version_num` and refuses older servers); anything missing
answers the local `503`. The body carries `repositories` (1–25
selectors), a mandatory `reason`, and a mandatory body
`idempotency_key` (no header key is read); the tombstone is the
idempotency record, so a same-key re-POST resumes the open row with
`duplicate:true` while a same-key re-POST after completion answers
400 and opens nothing. Each committed step (mark / fence / per-repo
purge) stays durable and converges by same-key re-POST; there is no
satellite deadline, and parity holds only inside the 30 s OFF bound.
This lane adds no cap, retry or timeout of its own; see
[333-repository-retirements.md](../internal/decisions/admin-mutations/333-repository-retirements.md).

### `scope_retirements` lane

With `ESHU_API_ADMIN_MUTATION_SCOPE_RETIREMENTS_COMPUTE` on, `POST
/api/v0/admin/scope-retirements` and `GET
/api/v0/admin/scope-retirements/{id}` run core's own handlers
(`MountAdminScopeRetirements`, behind core's shared-principal guard)
in this process as one pair on one lane: the writer pool
(`ESHU_API_ADMIN_WRITE_SCOPE_RETIREMENTS_DSN`, pool label
`admin_mutation_scope_retirements`), the audit pool, a passing boot
schema probe of both roles against core's 17-row manifest, and
PostgreSQL 18 or newer; anything missing answers the local `503` on
both routes. The body carries `scope_ids` (deduplicated), a mandatory
`reason` for confirmed requests, a mandatory body `idempotency_key`,
`dry_run` (default true), and `confirm_scope_ids` echoing the dry-run
report's scope list for a confirmed request. The ledger row is the
idempotency record: a confirmed request marks and fences tombstones
in Postgres for the reducer lease runner to retract asynchronously,
and the GET reads the ledger status for one retirement id. No graph
handle opens on this lane.

### `nvd_baseline_trip_close` lane

With `ESHU_API_ADMIN_MUTATION_NVD_BASELINE_TRIP_CLOSE_COMPUTE` on, `POST
/api/v0/admin/nvd-baseline-trip/close` runs core's own handler
(`MountAdminNVDBaselineTripClose`, behind core's shared-principal guard)
in this process over the writer pool
(`ESHU_API_ADMIN_WRITE_NVD_BASELINE_TRIP_CLOSE_DSN`, pool label
`admin_mutation_nvd_baseline_trip_close`), the shared audit pool, and a
passing boot schema probe of both roles against core's 3-row / 19-unit
manifest (zero `INSERT` or `DELETE` grants, no `admin_replay_requests`,
and no graph handle); anything missing answers the local `503`. The body
carries `baseline_run_id`, `reason`, and `actor` (unknown fields
rejected); closing an eligible open latch answers `200` (`closed`), an
ineligible open latch before six quiet hours answers `422` (`refused`),
a shut or absent latch answers `200` (`nothing_to_close`), and a
concurrent revision CAS change answers `409`.

### `backfill` lane

With `ESHU_API_ADMIN_MUTATION_BACKFILL_COMPUTE` on, `POST /api/v0/admin/backfill`
runs core's own handler (`MountAdminBackfill`, behind core's shared-principal
guard) in this process, with the same requirements and failure behavior as
the `workflow_retire_unclaimed` lane: the writer pool
(`ESHU_API_ADMIN_WRITE_BACKFILL_DSN`, pool label `admin_mutation_backfill`) and
the shared audit pool on two logins, a passing boot schema probe of each
role, and a working audit appender; anything missing answers the local
`503`. The `Idempotency-Key` header is optional: keyless, each request
records one new row; keyed, one row per key on `admin_replay_requests`,
the ledger core shares with replay, reopen, recover-generations,
dead-letter, skip and reindex, so a key one of them used answers `409`
on another. This lane adds no dedup, cap, retry or timeout of its own; see
[318-backfill.md](../internal/decisions/admin-mutations/318-backfill.md).

## Auth compute flag: library auth wiring

`ESHU_API_AUTH_COMPUTE` (`1` or `true`, any case) also makes the boot
build core's auth wiring from the pinned library (coreserve v0.6.2;
wired by `eshu-hq/eshu-api#508` at v0.2.0). With both library pools set it also serves the
three auth-G2 reads, with the admin read pool set too the nine auth-G3
admin reads, and with the session write pool set the seven auth-G4
session and token lifecycle routes (see the G2, G3 and G4 sections
below); otherwise no route moves
and the build is a startup check only.
It reads the same variables core-api reads, unfiltered, and refuses the
boot whenever core-api would:

- **Flag off (the default):** none of the variables below is read.
- **`ESHU_AUTH_SECRET_ENC_KEY` or `ESHU_AUTH_SECRET_ENC_KEY_FILE`:**
  standard base64 of exactly 32 bytes (use the same key core-api uses).
  Under `go/coreserve v0.9.18` (since `eshu#12273`), leaving both unset with the
  flag on starts degraded (logged at `WARN` with
  `auth_keyring=nil_degraded`): provider-config secret writes, TOTP
  enrollment/verification, and DB-backed OIDC/GitHub/SAML login fail
  closed at request time until a DEK is configured, while env-file
  providers keep working. A malformed or short key still refuses the boot
  with `configure provider secret keyring`, naming the flag.
- **`ESHU_AUTH_COOKIE_SECURE`:** empty means `auto`. A value the library
  does not recognize refuses the boot.
- **Provider login (`ESHU_AUTH_OIDC_*`, `ESHU_AUTH_GITHUB_*`,
  `ESHU_SAML_PROVIDERS_JSON`):** these need Postgres, and the boot's
  startup check builds the wiring with no database, even when the G2
  pools are set. Turning any of them on (an `_ENABLED=true`, a
  `_CONFIG_FILE`, or a non-empty providers JSON) with the flag on
  refuses the boot. Do not copy core-api's provider-login settings onto
  eshu-api yet. Two exceptions: since auth-G7a
  (`eshu-hq/eshu-api#606`), with `ESHU_API_AUTH_SAML_LOGIN_DSN` set, the
  startup check does not see `ESHU_SAML_PROVIDERS_JSON` or
  `ESHU_AUTH_SAML_ENABLED`; and since
  auth-G7b (`eshu-hq/eshu-api#609`), with
  `ESHU_API_AUTH_OAUTH_LOGIN_DSN` set, it does not see the four
  `ESHU_AUTH_OIDC_*` / `ESHU_AUTH_GITHUB_*` activation variables. Either
  way the wave wirings, which have a database, parse them instead (the
  G7a and G7b sections below).
- **`ESHU_GOVERNANCE_*`:** loaded for the hosted-governance posture, the
  way core-api loads it.
- **`ESHU_DEFAULT_TENANT_ID`:** the tenant pre-auth provider discovery
  (`GET /api/v0/auth/providers`) lists when a request names no
  `tenant_id`, the same variable core reads (core #12774, since
  coreserve v0.9.22). Trimmed; blank means `default`, the tenant the
  first-admin bootstrap creates. Read once at boot. Since
  `eshu-hq/eshu-api#857`, the providers lane passes `authread.Store` as
  `coreserve.SignInPolicyReadStore` behind a fail-closed decorator so
  `require_sso=true` returns `200` with `local_login_offered: false` and
  the active providers (never `503`), while policy read errors or missing
  stores still close to `503`.
- **`ESHU_SETUP_TOKEN` or `ESHU_SETUP_TOKEN_FILE`:** the optional
  pre-shared first-run setup token (core #12776, since coreserve
  v0.9.22). The file variable wins when its trimmed path is non-empty.
  A configured token must trim to at least 32 characters, and an
  unreadable file, an empty value, or a short one refuses the boot, as
  core-api's does; errors never carry the value. A valid token makes
  `GET /api/v0/auth/setup-state` answer `claim_mode=setup_token` while
  setup is open, and the library's setup steps accept it as proof. It
  has no effect once `setup_completed_at` is sealed. Use the same value
  core-api uses.

On success the boot logs one info line, `library auth wiring built; no
library route is mounted` (or `library auth wiring built; <waves> routes
are mounted`, naming the mounted waves in order, such as `auth-G2,
auth-G3, auth-G4`), with `auth_g2_mounted`, `auth_g3_mounted`, and
`auth_g4_mounted`. The auth-G5a and auth-G5b leaves add `auth_g5a_mounted` and
`auth_g5b_mounted` and name `auth-G5a` and `auth-G5b` among the mounted waves
(`eshu-hq/eshu-api#581` and `#582`). The auth-G6a leaf adds
`auth_g6a_mounted` and names `auth-G6a` among the mounted waves
(`eshu-hq/eshu-api#594`). The auth-G6b leaf adds
`auth_g6b_mounted` and names `auth-G6b` (`eshu-hq/eshu-api#597`). The auth-G6c leaf adds
`auth_g6c_mounted` and names `auth-G6c` (`eshu-hq/eshu-api#600`). The
auth-G6d leaf adds `auth_g6d_mounted` and names `auth-G6d`
(`eshu-hq/eshu-api#603`). The
auth-G7a leaf adds `auth_g7a_mounted` and `auth_g7a_saml_env` and names
`auth-G7a` (`eshu-hq/eshu-api#606`). The auth-G7b leaf adds
`auth_g7b_mounted` and `auth_g7b_egress_guard` and names `auth-G7b`
among the mounted waves when it mounts (`eshu-hq/eshu-api#609`).
The line also carries `auth_providers_login_kinds`, the stored provider
kinds the pre-auth providers listing (`GET /api/v0/auth/providers`) may
return (`eshu-hq/eshu-api#860`): `external_oidc` always, `external_saml`
only when auth-G7a is mounted and the SAML environment activates SAML,
and `external_github` only when auth-G7b is mounted and
`ESHU_AUTH_GITHUB_ENABLED` (when set) or `ESHU_AUTH_GITHUB_CONFIG_FILE`
activates GitHub login. Rows of any other kind are filtered in SQL, so
pagination stays exact. No new grant is needed for `eshu_api_auth_read`.

## Auth compute flag: library session, audit, admin, identity, provider, and login pools

With `ESHU_API_AUTH_COMPUTE` on, the boot also loads up to twelve Postgres
pools for the auth library: session and audit (`eshu-hq/eshu-api#512`),
admin read (`eshu-hq/eshu-api#556`), session write
(`eshu-hq/eshu-api#568`), identity login and identity write
(`eshu-hq/eshu-api#579`), and admin write, provider write, provider
read, provider probe, SAML login, and OAuth login
(`eshu-hq/eshu-api#592`). With session and audit both
set, the auth-G2 reads run on them (next section); with one or none,
nothing uses them. With all three set, the auth-G3 admin reads run on the
admin read pool (`eshu-hq/eshu-api#557`, the G3 section below). With
session, audit and session write set, the auth-G4 session and token
lifecycle routes run on the session write pool (`eshu-hq/eshu-api#569`,
the G4 section below). With session, audit and identity login set, the
auth-G5a self-service credential routes run on the identity login pool
(`eshu-hq/eshu-api#581`, the G5a section below). With session, audit and
identity write set, the eleven auth-G5b operator and first-run routes run on
the identity write pool (`eshu-hq/eshu-api#582`, the G5b section below).
With session, audit and admin write set, the six auth-G6a admin identity
and sign-in-policy write routes run on the admin write pool
(`eshu-hq/eshu-api#594`, the G6a section below).
With session, audit and provider write set, the four auth-G6b
provider-config writes run on the provider write pool
(`eshu-hq/eshu-api#597`, the G6b section below).
With session, audit and provider read set, the three auth-G6c
provider-config reads run on the provider read pool
(`eshu-hq/eshu-api#600`, the G6c section below).
With session, audit and provider probe set, the two auth-G6d
provider-config enable and test-connection routes run on the provider
probe pool (`eshu-hq/eshu-api#603`, the G6d section below).
With session, audit and SAML login set, the three auth-G7a SAML routes
run on the SAML login pool (`eshu-hq/eshu-api#606`, the G7a section
below).
With session, audit and OAuth login set, the four auth-G7b OIDC and
GitHub login routes run on the OAuth login pool
(`eshu-hq/eshu-api#609`, the G7b section below).
Every pool
connects lazily, so the boot never dials, and every pool
pins the primary. A connection to a standby, a read-only primary, or a
superuser login is refused. The superuser check needs the server to
report `is_superuser`, so it can miss behind a connection pooler. Every
pool starts every session with `search_path=public`; a `search_path` in
the DSN, in its `options`, or on the role does not change it. The
override ignores key case, so `SEARCH_PATH` or `Search_Path` in the DSN
is dropped too. A differently cased `options` key (`Options`, `OPTIONS`)
is an unknown setting to the server, so the connect fails.

| Setting | Default | What it does |
| --- | --- | --- |
| `ESHU_API_AUTH_SESSION_DSN` (env) | empty | Session pool DSN, role `eshu_api_authlib_session`. Unset leaves the pool absent |
| `ESHU_API_AUTH_SESSION_MAX_CONNS` (env) | `4` | Per-replica session pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_AUDIT_DSN` (env) | empty | Governance-audit pool DSN, role `eshu_api_authlib_audit`. Unset leaves the pool absent |
| `ESHU_API_AUTH_AUDIT_MAX_CONNS` (env) | `2` | Per-replica audit pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_ADMIN_READ_DSN` (env) | empty | Admin read pool DSN, role `eshu_api_authlib_admin_read` (SELECT-only). Unset leaves the pool absent |
| `ESHU_API_AUTH_ADMIN_READ_MAX_CONNS` (env) | `2` | Per-replica admin read pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_SESSION_WRITE_DSN` (env) | empty | Session write pool DSN, role `eshu_api_authlib_session_write` (column-level grants, no `DELETE`). Unset leaves the pool absent |
| `ESHU_API_AUTH_SESSION_WRITE_MAX_CONNS` (env) | `2` | Per-replica session write pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_IDENTITY_LOGIN_DSN` (env) | empty | Identity login pool DSN, role `eshu_api_authlib_identity_login` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_IDENTITY_LOGIN_MAX_CONNS` (env) | `2` | Per-replica identity login pool ceiling. Minimum `2`. Login is bound by bcrypt CPU, not connections |
| `ESHU_API_AUTH_IDENTITY_WRITE_DSN` (env) | empty | Identity write pool DSN, role `eshu_api_authlib_identity_write` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_IDENTITY_WRITE_MAX_CONNS` (env) | `2` | Per-replica identity write pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_ADMIN_WRITE_DSN` (env) | empty | Admin write pool DSN, role `eshu_api_authlib_admin_write` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_ADMIN_WRITE_MAX_CONNS` (env) | `2` | Per-replica admin write pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_PROVIDER_WRITE_DSN` (env) | empty | Provider write pool DSN, role `eshu_api_authlib_provider_write` (column-level grants, no `SELECT` on `sealed_secret`). Unset leaves the pool absent |
| `ESHU_API_AUTH_PROVIDER_WRITE_MAX_CONNS` (env) | `2` | Per-replica provider write pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_PROVIDER_READ_DSN` (env) | empty | Provider read pool DSN, role `eshu_api_authlib_provider_read` (SELECT-only). Unset leaves the pool absent |
| `ESHU_API_AUTH_PROVIDER_READ_MAX_CONNS` (env) | `2` | Per-replica provider read pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_PROVIDER_PROBE_DSN` (env) | empty | Provider probe pool DSN, role `eshu_api_authlib_provider_probe` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_PROVIDER_PROBE_MAX_CONNS` (env) | `2` | Per-replica provider probe pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_SAML_LOGIN_DSN` (env) | empty | SAML login pool DSN, role `eshu_api_authlib_saml_login` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_SAML_LOGIN_MAX_CONNS` (env) | `2` | Per-replica SAML login pool ceiling. Minimum `2` |
| `ESHU_API_AUTH_OAUTH_LOGIN_DSN` (env) | empty | OAuth login pool DSN, role `eshu_api_authlib_oauth_login` (column-level grants). Unset leaves the pool absent |
| `ESHU_API_AUTH_OAUTH_LOGIN_MAX_CONNS` (env) | `2` | Per-replica OAuth login pool ceiling. Minimum `2` |

- **Flag off (the default):** none of these variables is read.
- **Flag on, a DSN unset:** that pool is absent. The boot does not refuse.
- **Refuses the boot:** a `_MAX_CONNS` without its DSN; a `_MAX_CONNS`
  that is not a whole number from `2` to `1000`; a DSN that does not
  parse; any two DSNs on the same login (user plus `role`); a budget
  overflow. Errors name the variable, never its value.
- **Credentials:** use a dedicated role for each pool. Never use the G1
  reader role or the owner login.
- **Budget:** the pools are sized on the primary line together with
  the admin writer pools. Only configured pools count. With all twelve
  set at the defaults they take `4 + 11 x 2 = 26` connections per
  replica (14 before the six G6/G7 pools, 10 before the identity pools,
  8 before the session write pool, 6 before the admin read pool):
  `26 x (1 replica + 1 surge) = 52`.
  The line is `max_connections 1000`, minus a worst case of 692 for the
  rest of the ops-qa fleet (2026-12-05 re-census in
  `internal/poolbudget/primary.go`, replacing the stale pre-cap 873),
  minus 10 reserved and a 50-connection floor. That leaves 248
  connections, so the combined per-replica ceiling can be at most
  `248 / 2 = 124`. The admin mutation lanes open their own pools and
  check them jointly with these (see below). These inputs are ops-qa
  census numbers; ops-prod is uncensused. Run a fresh census before you
  set any of these DSNs on another live primary.
- **Room left:** the admin mutation lanes open their pools in
  `cmd/eshu-api/admin_mutation_pools.go` and are checked jointly with
  these. One enabled lane reserves 4 per replica at the defaults (a writer
  pool of 2 plus the shared audit pool of 2), so `26 + 4 = 30` of the 124
  with all twelve pools set; each further enabled lane adds its own
  `MAX_CONNS` (default 2) and the audit pool counts once. Next to these
  twelve pools at the defaults the joint check admits at most 98 admin
  mutation connections per replica (`26 + 98 = 124`; `26 + 99` refuses).
  A second steady replica (2 replicas + 1 surge) cuts the share to
  `248 / 3 = 82`, which still fits all twenty-three primary-line consumers at
  their defaults (73 of 82; 971 of 1000 server connections; 898 of 1000 on 1+1 replicas).
- **Next census:** re-census the primary before enabling pools on another
  cluster or after changing standing-fleet pool maxima; capture the live
  `max_connections` and configured-maxima standing fleet, the backends
  per role, the auth audit pool wait, and login p99 together with pod CPU
  throttling at 10 logins/s.

The boot logs one info line, `auth library pools configured`, with the
configured and absent pools, the per-replica demand, and the
primary-line total. It never logs a DSN. Whether the G2, G3, G4, G5a,
G5b, G6a, G6b, G6c, G6d and G7a routes mount is reported by the library wiring line (`auth_g2_mounted`,
`auth_g3_mounted`, `auth_g4_mounted`, `auth_g5a_mounted`,
`auth_g5b_mounted`, `auth_g6a_mounted`, `auth_g6b_mounted`,
`auth_g6c_mounted`, `auth_g6d_mounted`, and `auth_g7a_mounted`).

## Auth compute flag: G2 session and self reads

`GET /api/v0/auth/browser-session`, `GET /api/v0/auth/sessions`, and
`GET /api/v0/auth/profile`, plus their trailing-slash spellings, switch on
`ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#514`). Merging this change
enables nothing; the live flip is its own change.

- **Flag off (the default):** the routes answer exactly as before (the
  D8 gate, failing closed locally with `503 backend_unavailable` / `401` without `ESHU_API_UNIFIED_AUTH=1`).
- **Flag on with both `ESHU_API_AUTH_SESSION_DSN` and
  `ESHU_API_AUTH_AUDIT_DSN`:** the pinned core library answers these
  routes itself, from the session pool, and appends its denial audit
  rows through the audit pool. It judges every credential (the shared
  key, scoped tokens, session cookies) and nothing reaches core. The
  answers are the library's bytes, unchanged.
- **Flag on with either DSN unset (or both):** these routes answer a
  permanent local `503` (`backend_unavailable`, `auth compute store is
  not configured`), the same answer the providers route gives without
  its store. The boot logs one WARN, `auth-G2 routes are not mounted`,
  naming every missing variable.
- **Flag on with an empty `ESHU_API_KEY` and no scoped-token file:** the
  library would have no enforcement source and would open its reads, so
  the routes stay unmounted and answer the same local `503`. The boot
  logs that WARN naming `ESHU_API_KEY`.
- **`ESHU_AUTH_RESOURCE_URI` with both DSNs set:** refuses the boot. OIDC
  bearer tokens are not judged on these routes yet; until their own
  change, an OIDC bearer here gets a `401`. The check reads only
  eshu-api's own environment: a value set only on core-api is invisible
  to it, and OIDC bearers on these routes then get silent `401`s.
  Compare both sides before the flip (`eshu-hq/eshu-api#525`).
- **Audit writes:** with the flag on, every credential-less or denied
  request on these routes reaches the library and inserts one
  `governance_audit_events` row through the 2-connection audit pool.
  Flag off, a credential-less request answers `401` with no database
  contact. Size the audit pool and the primary for the denial rate.
- **Grants:** the census (`docs/internal/decisions/auth-g2-census.md`) lists the
  column grants each role needs. The session role also needs
  `UPDATE (revoked_at)` on `browser_sessions`: every cookie check first
  revokes a stale OIDC session.

**Upgrade trap:** with the flag on and no G2 DSNs, an image at or past
this change turns these three routes into
permanent `503`s. Never run the flag on such an image without both G2
DSNs set in the same change.

**Rollback:** unsetting a G2 DSN does not restore service: with the flag
on the routes answer the local `503`. The only rollback to a working
lane is unsetting `ESHU_API_AUTH_COMPUTE`, which also reverts the G1
reads.

## Auth compute flag: G3 admin reads

The nine admin reads `GET /api/v0/auth/admin/api-tokens`,
`/auth/admin/audit/events`, `/auth/admin/audit/summary`,
`/auth/admin/idp-group-mappings`, `/auth/admin/idp-providers`,
`/auth/admin/role-assignments`, `/auth/admin/roles`,
`/auth/admin/sign-in-policy`, and `/auth/local/invitations` (all under
`/api/v0`), plus their trailing-slash spellings, switch on
`ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#557`). Merging this change
enables nothing; the live flip is its own change.

- **Flag off (the default):** the routes answer exactly as before (failing closed locally with `503 backend_unavailable`, or `401` on foreign credentials without `ESHU_API_UNIFIED_AUTH=1`).
- **Flag on with `ESHU_API_AUTH_ADMIN_READ_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers read the admin read pool; it judges every
  credential (the shared key, scoped tokens, session cookies) on the
  same chain as the G2 reads (session pool) and appends its denial audit
  rows through the audit pool. Nothing reaches core. The answers are the
  library's bytes, unchanged.
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G3 routes are not mounted`, naming every missing
  variable, never a value.
- **The three provider-config reads**
  (`GET /api/v0/auth/admin/provider-configs`, `.../{provider_config_id}`,
  `.../{provider_config_id}/revisions`) read sealed secrets. G3 never
  serves them: with the flag on they take the G6c lane (the G6c section
  below), and answer the local `503` while it is unmounted.
- **Grants:** the census (`docs/internal/decisions/auth-g3-census.md`) lists the
  SELECT-only column grants the admin read role needs: no sealed-secret,
  credential-hash, or key column, and no write. The shared-operator audit
  summary reads `governance_audit_events` through the admin read pool, so
  the audit role's grants stay `INSERT` plus `SELECT (event_id)`.

**Upgrade trap:** with the flag on and no admin read DSN, an image at or
past this change turns these nine routes into
permanent `503`s. The admin read role, its secret, and its DSN must be
live before such an image rolls to a flag-on deployment, and the image
bump sets the DSN in the same change.

## Auth compute flag: G4 session and token lifecycle

`POST` and `DELETE /api/v0/auth/browser-session`, `PATCH
/api/v0/auth/browser-session/context`, `GET` and `POST
/api/v0/auth/local/api-tokens`, and `POST
/api/v0/auth/local/api-tokens/{token_id}/revoke` and `.../rotate`, plus
their trailing-slash spellings, switch on `ESHU_API_AUTH_COMPUTE`
(`eshu-hq/eshu-api#569`). Merging this change enables nothing; the live
flip is its own change.

- **Flag off (the default):** the routes answer exactly as before (the
  D8 gate, failing closed locally with `503 backend_unavailable` / `401` without `ESHU_API_UNIFIED_AUTH=1`).
- **Flag on with `ESHU_API_AUTH_SESSION_WRITE_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers write the session write pool; it judges every
  credential (the shared key, scoped tokens, session cookies and their
  CSRF header) on the same chain as the G2 reads (session pool); the
  token routes append their audit rows through the audit pool. Nothing
  reaches core. The answers are the library's bytes, unchanged, except
  after the request budget: a write the library answers with a `2xx`
  after it passes through unchanged, and any other late answer becomes a
  `503` with no `Retry-After` whose message says the outcome is unknown
  (see [telemetry](../telemetry.md)). Check before retrying: the library
  has no idempotency, so a retried create mints a second session or
  token.
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G4 routes are not mounted`, naming every missing
  variable, never a value, and the seven routes.
- **Grants:** the census (`docs/internal/decisions/auth-g4-census.md`) lists the
  203 column-level grants the session write role needs: no `DELETE`, no
  table-level grant, no read of `token_hash`, nothing on the audit
  table. The session and audit roles keep their G2 grants. Since
  coreserve v0.9.22 (core #12783) a GitHub or OIDC session's own token
  create provisions its durable user, membership and role rows on this
  pool; the 57 grants that adds (146 before) must be live before an image
  at or past v0.9.22 rolls out, or those creates answer `500`.
- **Primary pin:** set the session write DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a cookie
  or token minted on one pool resolves on the other at once.

**Upgrade trap:** with the flag on and no session write DSN, an image at
or past this change turns these seven routes
into permanent `503`s: logout, workspace switch, and token management
stop working. The session write role, its secret, and its DSN must be
live before such an image rolls to a flag-on deployment, and the image
bump sets the DSN in the same change. `cmd/eshu-api-l2-preflight` fails a
flag-on render without it.

**Rollback:** unsetting the admin read DSN does not restore service: with
the flag on the routes answer the local `503`. The only rollback to a
working lane is unsetting `ESHU_API_AUTH_COMPUTE`, which also reverts the
G1 and G2 reads.

## Auth compute flag: G5a self-service credentials

`POST /api/v0/auth/local/login`, `POST /api/v0/auth/local/password/rotate`,
`POST /api/v0/auth/local/break-glass/session`, and `POST
/api/v0/auth/local/mfa/totp/begin` and `.../confirm` switch on
`ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#581`). The three public routes
switch on their exact paths only (unregistered slash spellings hit the
gated `/api/` fallback); the two TOTP routes switch their trailing-slash spellings
too. Merging this change enables nothing; the live flip is its own
change.

- **Flag off (the default):** the routes fail closed locally with
  `503 backend_unavailable` (zero outbound core relay).
- **Flag on with `ESHU_API_AUTH_IDENTITY_LOGIN_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers read and write the identity login pool (password
  hashes, the lockout counter, recovery codes, TOTP factors, break-glass
  windows, the bootstrap envelope destroy, and the new session row); the
  TOTP pair judges the session cookie and its CSRF header on the same
  chain as the G2 reads (session pool); every route appends its audit row
  through the audit pool. Nothing reaches core. The answers are the
  library's bytes, unchanged, except after the request budget: a `2xx`
  (a login's `Set-Cookie`, a TOTP begin's one-time secret) passes through
  unchanged, and any other late answer becomes the `503` with no
  `Retry-After` whose message says the outcome is unknown (see
  [telemetry](../telemetry.md)). The TOTP secrets are sealed with
  `ESHU_AUTH_SECRET_ENC_KEY`, so it must be the key core-api uses.
- **No eshu-api throttle:** the only limit on password guesses is the
  library's per-user lockout (5 failures, then 15 minutes, held in
  Postgres across replicas). eshu-api adds no rate limiter, and
  bcrypt (cost 10) runs on the eshu-api pod's CPU. The lockout is not
  atomic in the library: a concurrent burst of wrong passwords gets more
  than five guesses, and a stale failure in the burst can clear a lock
  another one set (the census records it; the fix is upstream).
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G5a routes are not mounted`, naming every missing
  variable, never a value, and the five routes.
- **Grants:** the census (`docs/internal/decisions/auth-g5a-census.md`) lists the
  205 column-level grants the identity login role needs and its one
  table-level grant, `DELETE` on `identity_local_auth_attempts`: no read
  of the bootstrap envelope or its key id, no write on users, roles,
  memberships or invitations, nothing on tokens, provider config, or the
  audit table.
- **Primary pin:** set the identity login DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a cookie
  minted on one pool resolves on the other at once.

**Upgrade trap:** with the flag on and no identity login DSN, an image at
or past this change turns these five routes
into permanent `503`s: local login stops working for everyone. The
identity login role, its secret, and its DSN must be live before such an
image rolls to a flag-on deployment, and the image bump sets the DSN in
the same change. `cmd/eshu-api-l2-preflight` fails a flag-on render
without it.

## Auth compute flag: G5b operator and first-run routes

`POST /api/v0/auth/local/bootstrap`, `.../local/break-glass`,
`.../local/invitations`, `.../local/invitations/accept`,
`.../local/users/{user_id}/password`, `.../mfa-reset` and `.../disable`,
and `POST /api/v0/auth/setup/claim`, `.../setup/admin` and
`.../setup/mfa` switch on `ESHU_API_AUTH_COMPUTE`
(`eshu-hq/eshu-api#582`). Every slash twin rides the same switch except
the invitation pair (`.../invitations/` hits the gated `/api/` fallback, and
invitation accept is exact-path only). Merging this change enables
nothing; the live flip is its own change.

- **Flag off (the default):** the routes fail closed locally with
  `503 backend_unavailable` (zero outbound core relay).
- **Flag on with `ESHU_API_AUTH_IDENTITY_WRITE_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers write the identity write pool; it judges every
  credential on the same chain as the G2 reads (session pool); the routes
  that audit append through the audit pool. The setup steps open the
  sealed bootstrap credential with `ESHU_AUTH_SECRET_ENC_KEY` (optional
  with the flag on under `v0.9.18` (since `#12273`); unset starts degraded with
  `auth_keyring=nil_degraded` and secret-backed setup steps fail closed
  until configured — see the DEK bullet above). Nothing reaches core. The answers are the
  library's bytes, unchanged, under the same write budget as the G4
  routes: a late `2xx` passes through unchanged (an invitation or
  break-glass code, the setup recovery codes and session are shown only
  once), and any other late answer is the outcome-unknown `503`.
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G5b routes are not mounted`, naming every missing
  variable, never a value, and the eleven routes.
- **Grants:** the census (`docs/internal/decisions/auth-g5b-census.md`) lists the
  357 column-level grants and the one table-level `DELETE` (on
  `identity_local_auth_attempts`) the identity write role needs (332
  before coreserve v0.9.22; the new ones cover the setup seal, the setup
  step 2 owner rename, and the bootstrap authorization catalog, and must
  be granted before an image at or past v0.9.22 rolls out). It
  writes password hashes and MFA handles but can read none of them, and
  holds nothing on the audit table or the token table.
- **Primary pin:** set the identity write DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a session
  the setup wizard mints, or a user it disables, is seen by the chain at
  once.

**Upgrade trap:** with the flag on and no identity write DSN, an image at
or past this change turns these eleven routes
into permanent `503`s: first-run setup, invitations, and the admin
password reset, MFA reset and disable stop working. The identity write
role, its secret, and its DSN must be live before such an image rolls to
a flag-on deployment, and the image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without it.

## Auth compute flag: G6a admin identity and sign-in-policy writes

`POST /api/v0/auth/local/invitations/{invite_id}/revoke`,
`POST /api/v0/auth/admin/role-assignments`, `.../role-assignments/revoke`,
`POST /api/v0/auth/admin/idp-group-mappings`,
`DELETE /api/v0/auth/admin/idp-group-mappings/{mapping_ref}`, and
`PATCH /api/v0/auth/admin/sign-in-policy` switch on
`ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#594`), each with its slash
twin. Merging this change enables nothing; the live flip is its own
change.

- **Flag off (the default):** the routes answer exactly as before.
- **Flag on with `ESHU_API_AUTH_ADMIN_WRITE_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers write the admin write pool; it judges every
  credential on the same chain as the G2 reads (session pool); the audit
  rows append through the audit pool. Nothing reaches core. The answers
  are the library's bytes, unchanged, under the same write budget as the
  G4 routes: a late `2xx` passes through unchanged and any other late
  answer is the outcome-unknown `503`. A `PATCH` that sets
  `require_sso` revokes every local-user browser session of the tenant in
  the same transaction, the caller's own included.
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G6a routes are not mounted`, naming every missing
  variable, never a value, and the six routes.
- **Grants:** the census (`docs/internal/decisions/auth-g6a-census.md`) lists the
  117 column-level grants the admin write role needs, `SELECT (xmax)` on
  the two upsert tables included. No table-level grant, no `DELETE`, and
  nothing on the audit, credential, MFA, token or provider secret
  columns.
- **Primary pin:** set the admin write DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a grant,
  a revoke, or a `require_sso` session revoke is seen by the chain at
  once.

**Upgrade trap:** with the flag on and no admin write DSN, an image at or
past this change turns these six routes into
permanent `503`s: invitation revoke, role grants and revokes, IdP group
mappings and the sign-in policy stop working. The admin write role, its
secret, and its DSN must be live before such an image rolls to a flag-on
deployment, and the image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without it.

## Auth compute flag: G6b provider-config writes

`POST /api/v0/auth/admin/provider-configs` (create),
`.../provider-configs/{provider_config_id}` (update), `.../revert` and
`.../disable` switch on `ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#597`).
Every slash twin rides the same switch. Enable and test-connection on the
same path keep their current lane until the auth-G6d leaf, and the three
GET reads belong to auth-G6c. Merging this change enables nothing; the live flip is its
own change.

- **Flag off (the default):** the routes answer exactly as before.
- **Flag on with `ESHU_API_AUTH_PROVIDER_WRITE_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers write the provider write pool; it judges every
  credential on the same chain as the G2 reads (session pool); every
  route appends its audit row through the audit pool. Create and update
  seal the client secret or SP signing material with
  `ESHU_AUTH_SECRET_ENC_KEY` (optional with the flag on under
  `v0.9.18` (since `#12273`); unset starts degraded with `auth_keyring=nil_degraded`
  and provider-secret writes fail closed until configured — see the DEK
  bullet above), so a secret sealed here opens on core with the same key. Nothing reaches
  core. The answers are the library's bytes, unchanged, under the same
  write budget as the G4 routes: a late `2xx` passes through unchanged,
  and any other late answer is the outcome-unknown `503`.
- **Flag on with any of those unset (or no enforcement source):** these
  routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G6b routes are not mounted`, naming every missing
  variable, never a value, and the four routes.
- **Grants:** the census (`docs/internal/decisions/auth-g6b-census.md`) lists the
  43 column-level grants the provider write role needs. It writes a
  revision's `sealed_secret` and `configuration` but can read neither,
  and holds nothing on the audit table.
- **Primary pin:** set the provider write DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a config
  created by one request is updated, reverted or disabled by the next.
- **Known answer:** a create that names a `provider_config_id` that
  already exists under another identity key answers `500`, as core does.

**Upgrade trap:** with the flag on and no provider write DSN, an image at
or past this change turns these four routes
into permanent `503`s: an admin can no longer create, update, revert or
disable an IdP configuration. The provider write role, its secret, and
its DSN must be live before such an image rolls to a flag-on deployment,
and the image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without it.

## Auth compute flag: G6c provider-config reads

`GET /api/v0/auth/admin/provider-configs`, `.../{provider_config_id}`,
and `.../{provider_config_id}/revisions`, plus their trailing-slash
spellings, switch on `ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#600`).
Merging this change enables nothing; the live flip is its own change.

- **Flag off (the default):** the routes answer exactly as before (failing closed locally with `503 backend_unavailable`, or `401` on foreign credentials without `ESHU_API_UNIFIED_AUTH=1`).
- **Flag on with `ESHU_API_AUTH_PROVIDER_READ_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these reads
  itself. Its handlers read the provider read pool; it judges every
  credential on the same chain as the G2 reads (session pool) and appends
  its denial audit rows through the audit pool. Nothing reaches core. The
  answers are the library's bytes, unchanged, under the read budget of the
  G3 reads.
- **Flag on with any of those unset (or no enforcement source):** these
  reads answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G6c routes are not mounted`, naming every missing
  variable, never a value, and the three routes.
- **Grants:** the census (`docs/internal/decisions/auth-g6c-census.md`) lists the
  SELECT-only column grants the provider read role needs, the
  `sealed_secret` ciphertext column included (the library derives
  `has_secret`, `secret_fingerprint`, and `key_id` from it and never
  opens or returns it), and `tenants` for the env-only SAML entries. No
  write anywhere, nothing on the audit table.
- **Primary pin:** set the provider read DSN on the primary
  (`target_session_attrs=read-write`), so a provider config core writes
  is read back at once.

**Upgrade trap:** with the flag on and no provider read DSN, an image at
or past this change turns these three reads
into permanent `503`s. The provider read role, its secret, and its DSN
must be live before such an image rolls to a flag-on deployment, and the
image bump sets the DSN in the same change. `cmd/eshu-api-l2-preflight`
fails a flag-on render without it.

## Auth compute flag: G6d provider-config enable and test-connection

`POST /api/v0/auth/admin/provider-configs/{provider_config_id}/enable` and
`.../test-connection` switch on `ESHU_API_AUTH_COMPUTE`
(`eshu-hq/eshu-api#603`). Every slash twin rides the same switch. Create,
update, revert and disable on the same path belong to auth-G6b, and the
three GET reads to auth-G6c. Merging this change enables nothing; the
live flip is its own change, and it waits on the egress policy below.

- **Flag off (the default):** the routes answer exactly as before.
- **Flag on with `ESHU_API_AUTH_PROVIDER_PROBE_DSN`, both G2 DSNs, and an
  enforcement source:**
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers read the provider probe pool, open the active
  revision's sealed secret with `ESHU_AUTH_SECRET_ENC_KEY`, and call the
  IdP: OIDC discovery at the configured issuer, a SAML `metadata_url`
  GET, or the GitHub API root. Enable re-runs that test before it marks
  the config active. Every route appends its audit row through the audit
  pool. Nothing reaches core. The answers are the library's bytes,
  unchanged, under the same write budget as the G4 routes: the 4s
  deadline also bounds each IdP call, a late `2xx` passes through
  unchanged, and any other late answer is the outcome-unknown `503`.
- **Flag on with any of those unset (or no enforcement source, or the
  probe client unbuildable):** these routes answer the permanent local
  `503` (`backend_unavailable`, `auth compute store is not configured`),
  never the relay. The boot logs one WARN, `auth-G6d routes are not
  mounted`, naming every missing variable (and the probe client when the
  guard is what is missing), never a value, and the two routes.
- **Grants:** the census (`docs/internal/decisions/auth-g6d-census.md`) lists the
  14 column-level grants the provider probe role needs. It reads a
  revision's `sealed_secret` and `configuration`, may update only a
  config's `status` and `updated_at`, and holds nothing on the audit
  table.
- **Egress:** the decided G6d exception to ruling N1 is a fail-closed
  two-layer SSRF guard (census Egress and SSRF). Layer one is built: the
  upstream injectable probe client (`eshu-hq/eshu#11862`, pinned
  `go/coreserve v0.6.2`) fed by the strict `internal/idpegress` guarded
  client (https only, every resolved address validated, pinned-IP dial,
  no proxy, 5 redirects max); layer two is enforced egress from merged
  `eshu-hq/eshu-api#619`. The pinned core library also refuses non-https
  server-fetched URLs at create and update time. Do not set the DSN on a
  deployment until an egress policy limits the pod to DNS, Postgres and
  the named IdP hosts (`eshu-hq/eshu-api#484`).
- **Primary pin:** set the provider probe DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so a config
  created or updated by one request is tested and enabled by the next.
- **Known answer:** an enable whose tested revision was replaced by a
  concurrent update answers `409`, as core does.

**Upgrade trap:** with the flag on and no provider probe DSN, an image at
or past this change turns these two routes
into permanent `503`s: an admin can no longer test or enable an IdP
configuration. The provider probe role, its secret, its DSN and the
egress policy must be live before such an image rolls to a flag-on
deployment, and the image bump sets the DSN in the same change.
`cmd/eshu-api-l2-preflight` fails a flag-on render without it.
## Auth compute flag: G7a SAML login

`GET /api/v0/auth/saml/providers/{provider_id}/metadata`, `GET
.../login` and `POST .../acs` switch on `ESHU_API_AUTH_COMPUTE`
(`eshu-hq/eshu-api#606`). The SAML loop registers exact paths only, so
unregistered slash spellings hit the gated `/api/` fallback. Merging
this change enables nothing; the live flip is its own change.

- **Flag off (the default):** the routes fail closed locally with
  `503 backend_unavailable` (zero outbound core relay).
- **Flag on with `ESHU_API_AUTH_SAML_LOGIN_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself. Its handlers read and write the SAML login pool: login writes
  one AuthnRequest row (5 minute lifetime) and answers the `302` to the
  IdP; the ACS consumes that row once, verifies the signed assertion
  against the metadata, reserves the replay key, resolves the subject,
  mints the browser session on the same pool, and answers the `303` to
  the stored `return_to` (or the `201` JSON session) with the session and
  CSRF cookies; every ACS outcome past the form check appends its audit
  row through the audit pool. All flow state is in Postgres, so a login
  started on one replica completes on another. No route makes an
  outbound call. Nothing reaches core. The answers are the library's
  bytes, unchanged, under the G7 lane: a late `2xx` or `3xx` passes
  through unchanged, and any other late answer is the outcome-unknown
  `503`; metadata keeps the retryable `503`.
- **SAML environment:** the library serves SAML when
  `ESHU_AUTH_SAML_ENABLED` is `true` (parsed as a Go bool, trimmed), even
  with no `ESHU_SAML_PROVIDERS_JSON`: database-only SAML
  (`eshu-hq/eshu-api#857`). `false` turns SAML off even with the JSON set.
  A value that is not a bool refuses the boot without echoing it. Unset,
  the library serves SAML only when `ESHU_SAML_PROVIDERS_JSON` is set
  with at least one provider, even for providers stored in the
  database. A live switch without `ESHU_API_AUTH_SAML_LOGIN_DSN` refuses
  the boot. With neither, the mounted routes answer the
  library's own `503` (`saml provider store is not configured`, or `saml
  login is not configured` on the ACS), and the wiring line says
  `auth_g7a_saml_env=false`. Set the same `ESHU_SAML_PROVIDERS_JSON` and
  every metadata variable it names on eshu-api as on core-api, or the two
  binaries disagree on which providers exist. Every wave's wiring parses
  it, so a malformed value refuses the whole flag-on boot (the error
  names the auth-G2 wiring), and without the SAML login DSN a set value
  still refuses the boot.
- **Flag on with any of those DSNs unset (or no enforcement source):**
  these routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot logs
  one WARN, `auth-G7a routes are not mounted`, naming every missing
  variable, never a value, and the three routes.
- **Grants:** the census (`docs/internal/decisions/auth-g7a-census.md`) lists the
  171 column-level grants the SAML login role needs. It writes the two
  SAML ledgers and `browser_sessions`, reads every identity table
  SELECT-only, and holds nothing on the audit table.
- **Primary pin:** set the SAML login DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so the ACS
  finds the AuthnRequest the login start wrote and the next request
  resolves the session the ACS minted.
- **Known limit:** one non-admin SAML login (a session with the permission
  catalog enforced) holds two SAML login connections at once inside the
  library, so a burst of them on the default 2-connection pool waits on
  itself until the request budget, and each answers the outcome-unknown
  `503`. Admin logins hold one. The fix is upstream; eshu-api adds no
  limiter.

**Upgrade trap:** with the flag on and no SAML login DSN, an image at or
past this change turns these three routes, which terminate on core
today, into permanent `503`s: no one can sign in with SAML. The SAML
login role, its secret, and its DSN must be live before such an image
rolls to a flag-on deployment, and the image bump sets the DSN in the
same change. `cmd/eshu-api-l2-preflight` fails a flag-on render without
it.

## Auth compute flag: G7b OIDC and GitHub login

`GET /api/v0/auth/oidc/login`, `GET .../oidc/callback`, `GET
.../github/login` and `GET .../github/callback` switch on
`ESHU_API_AUTH_COMPUTE` (`eshu-hq/eshu-api#609`). Merging this change
enables nothing; the live flip is its own change
(`eshu-hq/eshu-api#611`).

- **Flag off (the default):** the routes answer exactly as before.
- **Flag on with `ESHU_API_AUTH_OAUTH_LOGIN_DSN`, both G2 DSNs, and an
  enforcement source:** the pinned core library answers these routes
  itself, mounted regardless of IdP environment. A login start upserts
  the provider-config row and writes the state row on the OAuth login
  pool, then answers the `302` to the IdP; the callback consumes the
  state once and completes the exchange. All flow state is in Postgres,
  so a login started on one replica completes on another. Nothing
  reaches core. The answers are the library's bytes, unchanged, under
  the G7 lane: a late `2xx` or `3xx` passes through unchanged, and any
  other late answer is the outcome-unknown `503`.
- **IdP environment:** the library serves a login family only when its
  `ESHU_AUTH_OIDC_*` or `ESHU_AUTH_GITHUB_*` activation variables are
  set. Unset, the mounted routes answer the library's own `503`. Set
  the same IdP environment on eshu-api as on core-api, or the two
  binaries disagree on which providers exist. Every wave's wiring
  parses them, so an unreadable or malformed config file refuses the
  whole flag-on boot (the error names the auth-G2 wiring).
- **Flag on with any of those DSNs unset (or no enforcement source):**
  these routes answer the permanent local `503` (`backend_unavailable`,
  `auth compute store is not configured`), never the relay. The boot
  logs one WARN, `auth-G7b routes are not mounted`, naming every missing
  variable, never a value, and the four routes. With an IdP family live
  in that state the boot refuses instead, naming the flag, the live
  variables, and every absent variable.
- **Egress:** login is unauthenticated, so anyone can trigger pod egress
  to the stored issuer and GitHub endpoints. The guard is fail-closed
  in two layers (census SSRF section): the pinned login-path injectable
  client seam (`go/coreserve v0.6.2`) fed by the strict
  `internal/idpegress` guarded login client (https only, every resolved
  address validated, pinned-IP dial, no proxy, 5 redirects max), and
  enforced egress from merged `eshu-hq/eshu-api#619`. Do not set the
  DSN on a deployment until an egress policy limits the pod to DNS,
  Postgres and the named IdP hosts (`eshu-hq/eshu-api#484`). The wiring
  line reports `auth_g7b_egress_guard=strict` on the mounted boot.
- **Grants:** the census (`docs/internal/decisions/auth-g7b-census.md`) lists the
  216 column-level grants (62 INSERT, 37 UPDATE, 117 SELECT) the OAuth
  login role needs. It upserts the provider-config row, writes the two
  login-state tables, `browser_sessions`, and the sticky SSO-admin
  verification columns on `identity_sign_in_policies`, reads the active
  provider-config revision, grant-resolution, permission-grant, and
  sign-in policy columns SELECT-only, and holds nothing on
  `governance_audit_events`, `identity_external_subjects`,
  `identity_users`, or the local credential, MFA, bootstrap, and token
  tables.
- **Primary pin:** set the OAuth login DSN on the primary
  (`target_session_attrs=read-write`), like the session DSN, so the
  callback finds the state the login start wrote.

**Upgrade trap:** with the flag on and no OAuth login DSN, an image at
or past this change turns these four routes, which terminate on core
today, into permanent `503`s — and with a live IdP environment in that
state, into a refused boot: no one can sign in with OIDC or GitHub. The
OAuth login role, its secret, and its DSN must be live before such an
image rolls to a flag-on deployment, and the image bump sets the DSN in
the same change. `cmd/eshu-api-l2-preflight` fails a flag-on render
without it.

## OpenTelemetry providers (compute flag on)

With `ESHU_API_AUTH_COMPUTE` on — or any other active local compute lane
that builds or reuses `otelsdk` telemetry (including storeless local
compute `ESHU_API_SURFACE_INVENTORY_COMPUTE` / `ESHU_API_VISUALIZATIONS_COMPUTE` /
`ESHU_API_COLLECTOR_EXTRACTION_READINESS_COMPUTE` /
`ESHU_API_SERVICE_REPORT_COMPUTE` / `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` /
`ESHU_API_SERVICE_INTELLIGENCE_REPORT_COMPUTE`
when `ESHU_API_KEY` is non-empty, as well as the reader/writer lanes) —
the boot builds (or reuses) the OTEL providers (`eshu-hq/eshu-api#513`).
With every compute flag off
(the default), no `OTEL_*` variable is read, no provider exists, and
the otel globals stay untouched. The providers never dial at boot, so
a collector that is down does not delay or refuse the boot.

- **Metrics:** need no configuration. They are served on the existing
  `GET /metrics`, after the hand-rolled series (see
  [telemetry](../telemetry.md)). There is no OTLP metric export.
- **`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT` or
  `OTEL_EXPORTER_OTLP_ENDPOINT`:** either one switches on trace export
  through the OTLP gRPC exporter and makes it the otel global tracer.
  With both unset, no span is exported. The exporter reads the other
  standard variables itself (`OTEL_EXPORTER_OTLP_[TRACES_]HEADERS`,
  `_INSECURE`, `_TIMEOUT`, `_COMPRESSION`, `_CERTIFICATE`).
- **`OTEL_EXPORTER_OTLP_TRACES_PROTOCOL` or
  `OTEL_EXPORTER_OTLP_PROTOCOL`:** the exporter speaks gRPC only and
  never reads these. With an endpoint set, a value other than `grpc`
  (the traces variable wins over the generic one) refuses the boot,
  naming the compute flag and the variable. Without an endpoint they
  are ignored.
- **Resource:** fixed to `service.name=eshu-api` and
  `service.namespace=eshu`. `OTEL_RESOURCE_ATTRIBUTES` and
  `OTEL_SERVICE_NAME` are not read.

The `library auth wiring built` info line carries `trace_export`
(`true` when spans are exported). On drain the providers flush first,
within a 2 s bound inside the 5 s pool-close bound.

## Delta-union completeness lane (R2b)

`ESHU_API_DELTA_UNION_COMPUTE` is the only consent for this route: a
mounted graph credential never moves it, and rollback is unsetting that
one flag. Flag off (the default), `cmd/eshu-api` reads no other variable
for this lane and the route fails closed locally with `503
backend_unavailable` (`details.reason = "unconfigured"`, zero outbound
core relay) (the shared graph source itself may still open under
`ESHU_API_IMPACT_COMPUTE`; with both flags off `internal/graphread` is
never loaded or opened). Flag on:

- A graph config error (backend not `neo4j`, a partial credential set,
  the `system` database, an oversized pool) refuses the boot, as does
  a dedicated-reader config error or a primary-line overflow.
- The graph opt-in unset, or `ESHU_API_DELTA_UNION_READ_DSN` unset,
  leaves the lane unconfigured: the route answers the core-shaped
  `{"status":"unavailable"}` 503, and the boot logs one
  error line naming the missing halves.
- With both present, the boot opens the dedicated reader pool lazily
  (no dial: a primary outage never blocks the API) and the graph driver
  lazily (no dial: a graph outage never blocks the API), and refuses
  when `ESHU_API_DELTA_UNION_READ_MAX_CONNS` is not larger than the
  admission (2).
- The lane reads Postgres on the primary only, from its own pool: it
  never reads `ESHU_API_ADMIN_READ_DSN`. On a hot standby it answers
  the unconfigured 503. Enabling it needs a DSN on the primary, the
  primary-line budget re-size, and the `deltaunionread.ReadGrants`
  manifest (see `docs/internal/decisions/admin-p0-census.md`, #169).
  Every physical connection refuses a superuser login, a standby, and
  a read-only primary, and starts with `search_path=public`; the
  per-request probe refuses what a repointed pooled connection the
  pin missed. `target_session_attrs` in the DSN is optional
  defense-in-depth, not the pin.

The graph adapter's loader rules still hold:

- The lane reads only the five `ESHU_API_GRAPH_READ_*` names plus the
  backend input. The legacy `NEO4J_*` variables never count as consent.
- When the URI is set, the graph backend (passed to the loader from
  `ESHU_GRAPH_BACKEND`) must be `neo4j`, or the loader refuses.
- Setting any of the five without the URI is refused, not ignored.
- On Neo4j Enterprise or Aura, a read-only role provisioned for the
  username is the security boundary. Neo4j Community Edition has no roles
  (`CREATE ROLE` is rejected), so any credential can write there. The
  adapter opens every session in read mode, accepts only the one
  allowlisted delta-union statement on this lane (the impact runner's
  scanner gate is described under [Impact lane](#impact-lane-415-pilot)),
  and confines the driver import to one
  file by CI guard, but read mode alone is not a guarantee that a write is
  rejected, and these in-process controls do not contain a compromised
  pod. The owner sign-off on `eshu-hq/eshu-api#169` allows the shared
  credential for this one route on ops-qa only; ops-prod needs a separate
  Community user first.

## Impact lane (#415 pilot)

`ESHU_API_IMPACT_COMPUTE` is the only consent for the flipped impact
routes, and rollback is unsetting that one flag (no data migrates).
Flag off (the default), the boot reads no other variable for this lane
and all 13 impact POSTs plus the four Wave 2A/2B graph-only reads
(`GET /api/v0/security/toxic-combinations` and
`POST /api/v0/impact/host-blast-radius`, `go/coreserve v0.9.12`, plus
`GET /api/v0/security/findings`, `go/coreserve v0.9.13`, plus
`GET /api/v0/security/findings/summary`, `go/coreserve v0.9.14`) fail
closed locally with `503 backend_unavailable`
(zero outbound core relay). Flag on:

- The lane reuses the five `ESHU_API_GRAPH_READ_*` names and the one
  shared graph source: the first on lane (delta-union or impact) loads
  the config and opens the driver lazily, an invalid config refuses the
  boot under that lane's flag, and one `graph_read` closer drains it.
  No impact-specific graph names exist, so both lanes always read the
  same graph.
- The graph opt-in unset leaves the flipped route on the local 503,
  failing closed locally, with one error line naming the missing piece.
- The mux carries the probed supply-chain reader pool only when that
  lane already built one in the same boot; otherwise no Postgres
  handle. The pilot route is graph-only, and no new pool-budget term
  joins until the first Postgres-legged leaf (`internal/impactread`,
  census L5 head).
- The adapter's second runner (`graphread.QueryRunner`) serves the
  pinned handlers' library-controlled statements behind a runtime
  write-token scanner: write clauses, procedure calls, and
  `apoc.`/`dbms.` namespaces are refused before any session opens. On
  Community that scanner is the only in-process write barrier for this
  runner. The #169 sign-off covers the delta-union route only:
  reusing the shared credential for impact needs a recorded owner
  sign-off extending it before any flag-on live claim (dark merge
  needs none).

## Repositories lane (L0 foundation)

`ESHU_API_REPOSITORIES_COMPUTE` is the consent and rollback for the 10
D4 `/api/v0/repositories/*` GETs plus
`GET /api/v0/repositories/{repo_id}/story`,
`GET /api/v0/repositories/{repo_id}/deployed-infrastructure`, and
`POST /api/v0/deployment-config/query` (no data migrates).
`GET /api/v0/catalog` (#198) shares this lane's mux, graph source, and
probed reader pool, but flips independently behind
`ESHU_API_CATALOG_COMPUTE`, so `ESHU_API_REPOSITORIES_COMPUTE` is
neither its consent nor its rollback. With both flags off (the
default), the boot reads no other variable for this lane and all
repositories and catalog routes fail closed locally with `503
backend_unavailable` (zero outbound core relay). L1–L6 flip
the repositories routes behind `ESHU_API_REPOSITORIES_COMPUTE`, while
Catalog (#198) flips `GET /api/v0/catalog` behind
`ESHU_API_CATALOG_COMPUTE`. With either flag on:

- The lane reuses the five `ESHU_API_GRAPH_READ_*` names and the one
  shared graph source: the first on lane loads the config and opens the
  driver lazily, an invalid config refuses the boot under that lane's
  flag, and one `graph_read` closer drains it. No
  repositories-specific graph names exist, so all lanes always read the
  same graph.
- The graph opt-in unset leaves every flipped route on the local 503,
  failing closed locally, with one error line naming the missing piece.
- The mux carries the probed repositories reader pool
  (`ESHU_API_REPOSITORIES_READ_DSN`, role
  `eshu_api_repositories_read`) when the lane built one in this boot;
  otherwise no Postgres handle. L0 builds the reader and joins the
  eleventh of twenty-two primary-line terms (share 124 per replica under
  the 2026-12-05 ops-qa re-census; the findings reader is the twelfth,
  the package-registry reader the thirteenth, the content reader the
  fourteenth, the semantic search reader the fifteenth, the work-item
  evidence reader the sixteenth, the service-catalog reader the
  seventeenth, Wave 2's manifest reader the eighteenth via
  `reservePrimaryLinePool`, Wave 2's correlations reader the nineteenth
  via `reservePrimaryLinePool`, Wave 2's incident reader the twentieth
  via `reservePrimaryLinePool`, the codeowners reader the twenty-first,
  and the compare reader the twenty-second and final; full defaults 71,
  spare 53; only configured pools count). Graph-only flipped routes
  serve without the reader; Postgres-legged flipped routes answer the
  not-configured 503 until its probe passes.
- The pooled role holds the L0+L2+L6 census grants
  (`internal/repositoriesread.Grants`, `public` only), including
  indexed source text and fact payloads — provision exactly that set,
  grant before deploy, and re-grant before restarting on a census
  that grew (L2 adds `repository_refs` for the branches ref
  stream; L6 adds `resolved_relationships` and
  `relationship_generations` for the story summary dependency count
  and deployment-evidence read model; a role missing any required
  table probes incompatible and keeps every Postgres-legged
  repositories route on the local 503).
- L1 flips `GET /api/v0/repositories` (#257) and
  `GET /api/v0/repositories/{repo_id}/freshness` (#264) behind
  `ESHU_API_REPOSITORIES_COMPUTE`: both are Postgres-legged, so each
  needs the graph opt-in and the probed reader pool, and either missing
  answers the local 503. `GET /api/v0/catalog` (#198)
  flips independently behind `ESHU_API_CATALOG_COMPUTE`, so rollback for
  the repositories routes stays unsetting `ESHU_API_REPOSITORIES_COMPUTE`
  and rollback for catalog is unsetting `ESHU_API_CATALOG_COMPUTE`.
- L2 flips `GET /api/v0/repositories/{repo_id}/branches`
  (#260) behind the same flag: it is graph-AND-Postgres-legged
  (graph selector/ref legs plus the content refs and fallback
  legs), so it needs the graph opt-in and the probed reader
  pool, and either missing answers the local 503 (never an outbound
  relay).
- L3 flips `GET /api/v0/repositories/by-language` (#258),
  `GET /api/v0/repositories/language-inventory` (#259), and
  `GET /api/v0/repositories/{repo_id}/tree` (#267) behind the
  same flag: all three are content-store reads needing the
  graph opt-in and the probed reader pool, and either missing
  answers the local 503. L3 joins no new
  grant.
- L4 flips `GET /api/v0/repositories/{repo_id}/content`
  (#261), `GET /api/v0/repositories/{repo_id}/coverage`
  (#263), and `GET /api/v0/repositories/{repo_id}/stats`
  (#265) behind the same flag: content is the indexed file
  bytes (UTF-8 with base64+truncation, 409 on unindexed
  ref), coverage is content-store-first with a graph
  fallback only when the store is absent, and stats is the
  bounded identity plus content coverage (null counts with
  missing evidence on a failed read, never whole-graph
  fallback). All three need the graph opt-in and the probed
  reader pool, and either missing answers the local 503,
  failing closed locally. L4 joins no new grant.
- L5 flips `GET /api/v0/repositories/{repo_id}/context` (#262)
  behind the same flag: it is graph-AND-Postgres-legged, so it
  needs the graph opt-in and the probed reader pool, and either
  missing answers the local 503.
- L6 flips `GET /api/v0/repositories/{repo_id}/story` (#266)
  behind the same flag and mux (through its own `storyReadGate`,
  outside the D4 picker): it is graph-AND-Postgres-legged, so it
  needs both the graph opt-in and the probed reader pool (either
  missing answers a permanent local 503 without `Retry-After`,
  failing closed locally; request-budget expiry answers a retryable 503
  with `Retry-After`). L6 extends the reader census with
  `resolved_relationships` and `relationship_generations`
  (`internal/repositoriesread.Grants`); grant before deploy so
  the boot probe passes.
- Catalog (`#198`) flips `GET /api/v0/catalog` behind its own
  independent `ESHU_API_CATALOG_COMPUTE` flag (default off, read once
  at boot alongside `ESHU_API_REPOSITORIES_COMPUTE`), reusing the same
  mux, shared `graphread` runner, and probed `internal/repositoriesread`
  reader pool with zero new Postgres grants and zero new `poolbudget`
  terms. Both the graph source and the probed reader pool are required
  (`needsDB=true`): either missing answers the local not-configured 503
  before the library is touched, so a nil-DB mux can never silently omit
  workload identities or drop service-catalog correlation enrichment.
  Rollback is unsetting `ESHU_API_CATALOG_COMPUTE`.

## Findings lanes (PR1)

One coreserve library mux and one reader pool serve the documentation,
secrets/IAM, IaC, Terraform config-vs-state drift, and AWS runtime-drift
read families (censuses `docs/internal/decisions/secrets-iam-census.md`,
`docs/internal/decisions/documentation-census.md`, `docs/internal/decisions/iac-census.md`,
`docs/internal/decisions/terraform-drift-census.md`, and
`docs/internal/decisions/aws-runtime-drift-census.md`). Six flags gate them:
`ESHU_API_DOCUMENTATION_COMPUTE`, `ESHU_API_SECRETS_IAM_COMPUTE`,
`ESHU_API_IAC_COMPUTE`, `ESHU_API_IAC_DEAD_COMPUTE`,
`ESHU_API_TERRAFORM_DRIFT_COMPUTE`, and
`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE`. Rollback for a family is unsetting
its flag (no data migrates). With all six off (the default)
`applyFindingsLanes` reads no DSN and opens no pool — constructing only the
strictly lazy `b.findingsReader` runtime so Wave 2 semantic compute lanes
(`ESHU_API_SEMANTIC_CODE_HINTS_COMPUTE` and
`ESHU_API_SEMANTIC_DOCUMENTATION_OBSERVATIONS_COMPUTE`,
`docs/internal/decisions/semantic-census.md`) can lazily reuse
`b.findingsReader.source()` (`+0` grants, `+0` `poolbudget` terms) when
enabled with `ESHU_API_KEY` set — and every findings route fails closed
locally with `503 backend_unavailable` (zero outbound core relay). When
both findings and semantic flags are off, zero DSN
reads and zero pool opens occur.

With any flag on:

- A flipped route runs locally over the probed pool and fails closed
  `503` (`reason: "unconfigured"`, no `Retry-After`) when unconfigured.
- The boot builds the shared scoped-token chain first; with no shared
  key and no scoped-token file the lane stays unmounted and every
  flipped route answers the local 503.
- The mux carries the probed findings reader pool
  (`ESHU_API_FINDINGS_READ_DSN`, role `eshu_api_findings_read`) when its
  probe passes; otherwise it has no Postgres handle and every
  Postgres-legged flipped route answers the not-configured 503,
  failing closed locally and never returning the library's own 500.
- The mux mirrors no environment variable (the secrets/IAM and
  documentation censuses name none) and appends no read-authz audit
  rows. Governance comes
  from the `ESHU_GOVERNANCE_*` keys, as on the sibling muxes.
- Only `ESHU_API_SECRETS_IAM_COMPUTE` and `ESHU_API_IAC_COMPUTE` read
  the `ESHU_API_GRAPH_READ_*` names (for `posture-summary`,
  `eshu-hq/eshu-api#271`, and `GET /api/v0/iac/resources`, `#230`); the
  documentation, dead, Terraform drift, and AWS runtime-drift (`#369`)
  flags never touch the graph. The lanes reuse
  the boot's one shared graph source, so their statements share the
  per-replica graph statement cap with the impact and repositories
  lanes and with the delta-union runner (and the status runner derived
  from it). Absent graph config leaves `posture-summary` and IaC
  resources on the not-configured 503 while the other flipped routes
  serve; an invalid one refuses the boot. The shared graph credential
  is extended to `posture-summary` by owner consent recorded at
  https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7398694517,
  which also covers IaC resources, for the QA environment only, not
  production.
- A caller deadline (the 30 s budget, or a library's own bound on its
  graph statements) that expires inside the graph leg answers the
  library's fixed 500, as core does; 504 means only the runner's own
  statement budget or a server-side timeout
  (`docs/internal/decisions/secrets-iam-graph-errors.md`).
- Each local call runs under a 30 s budget. A stalled PostgreSQL leg
  answers the library's fixed 500 when the budget cancels it; the seam
  writes its own 503 with `Retry-After: 1` only when the library
  returned without writing anything.

`ESHU_API_SECRETS_IAM_COMPUTE` flips all five secrets/IAM GETs: PR1 the
four Postgres-only ones, the posture-summary leaf (`#271`) the fifth.
`ESHU_API_DOCUMENTATION_COMPUTE` flips the six Postgres-only
documentation GETs (they keep their D4 wave gate and router
registration; the documentation case of `d4FamilyTerminal` hands them
to the lane).
`ESHU_API_IAC_COMPUTE` flips seven IaC/Terraform routes (census
`docs/internal/decisions/iac-census.md`): resources, the four management
POSTs, plus `GET /api/v0/terraform/providers` and `GET /api/v0/terraform/modules`
at `go/coreserve v0.9.11`. They stay inside the shared-key gate, so the flag changes nothing
for any other credential (401, no relay). The IaC grants widen the
findings role (`grants_iac.go`: `infra_resource_entities`, the two
read-model fence tables, `iac_reachability_rows`, bounded `content_files`
`{content, relative_path, repo_id}`, `ingestion_scopes.scope_kind`, the
drift and inventory columns of `fact_records`, `ingestion_scopes`,
and `scope_generations`, plus `relationship_generations`,
`resolved_relationships`, `terraform_module_declarations`, and
`terraform_provider_declarations` — 83 IaC columns / 87 union columns across 12
tables); grant them before deploying this build, or the probe answers
incompatible and every findings route stays on the local 503.
`ESHU_API_IAC_DEAD_COMPUTE` independently flips `POST /api/v0/iac/dead`
(`#410`, PG-only, zero Neo4j contact; G1–G8 passed at `go/coreserve v0.9.3`
/ `17d640193f8d` with `ESHU_API_FINDINGS_READ_MAX_CONNS >= 4`, which
`cmd/eshu-api` enforces at boot whenever `ESHU_API_IAC_DEAD_COMPUTE`
is on and `ESHU_API_FINDINGS_READ_DSN` is set).
`ESHU_API_TERRAFORM_DRIFT_COMPUTE` flips `POST
/api/v0/terraform/config-state-drift/findings` (`#444`, census
`docs/internal/decisions/terraform-drift-census.md`) behind the shared `findingsread`
pool with `+0` connections and `+0` grants (a strict subset of
`iacGrants`), enforcing local 401/403 denials across all credential
classes (zero outbound core relay).
`ESHU_API_AWS_RUNTIME_DRIFT_COMPUTE` flips `POST
/api/v0/aws/runtime-drift/findings` (`#369`) alone behind the untouched
W8a wave gate (`w8aReadGate`) over the same findings reader pool with
zero PG grant delta and zero graph dependency.
