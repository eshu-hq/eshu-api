# Hosted Codegraph Engine (`internal/query/codequery/codegraph`)

Hosted Neo4j + Postgres implementation of:

- `POST /api/v0/code/detect-changes` (`codegraph.detect_changes`)
- `POST /api/v0/code/repo-map` (`codegraph.get_repo_map`)

Both endpoints emit canonical `github.com/eshu-hq/eshu-sdk/wirecontract/codegraph`
DTOs and hosted `TruthEnvelope` metadata (`store: "neo4j"`, `backend: "neo4j"`,
`basis: "authoritative_graph"`).

## Contracts

- **Parameterized, bounded Cypher only.** Every query anchors on indexed
  `:Repository {id: $repo_id}` or `:Function|Class|Struct|Interface|TypeAlias {uid: ...}`
  nodes, caps traversal depth to `1 <= max_depth <= 6`, and bounds scan row counts.
- **Fail-closed tenant and repository scope enforcement.** An empty grant or an
  ungranted repository short-circuits before any Neo4j query runs; scoped callers
  bind grant predicates across every hop of upstream `CALLS` traversals and
  affected-service lookups.
- **Strict `<= max_bytes` (`<= 6000`) envelope budget for `repo-map`.** Lowest-ranked
  hubs and clusters are dropped deterministically until the marshaled
  `wirecontract.ResponseEnvelope` fits within `max_bytes`, setting
  `truth.truncated = true`, `truth.level = "partial"`, and
  `truth.omissions` (`detail: "response_byte_budget"`).
- **Operator observability.** Emits OTel metrics (`eshu_dp_codegraph_*`),
  span attributes (`eshu.query.codegraph.*`), and structured `slog` logs.

## Verification

```bash
go test -race -cover ./internal/query/codequery/codegraph/...
```
