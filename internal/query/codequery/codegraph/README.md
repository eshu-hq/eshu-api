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
  nodes, caps traversal depth to `1 <= max_depth <= 6`, bounds upstream callers
  per target via Neo4j 5.23+ scoped `CALL (target)` subqueries so high-fan-in
  targets cannot starve siblings, and probes `limit + 1` rows on every bounded
  read so scan-cap truncation honestly sets `truth.level = "partial"` and
  `truth.truncated = true`.
- **Hosted-only input validation.** `detect-changes` fails closed (`400`) on
  local-git-only inputs (`commit_range`, `include_untracked`, or `base_ref` /
  `staged` without `changed_files`), and skips affected-service queries on an
  empty diff.
- **Fail-closed tenant and repository scope enforcement.** An empty grant or an
  ungranted repository short-circuits before any Neo4j query runs (emitting
  validated `truth.level = "fallback"`, `truth.freshness.state = "unavailable"`);
  scoped callers bind grant predicates across every hop of upstream `CALLS`
  traversals and affected-service lookups.
- **Strict `<= max_bytes` (`<= 6000`) envelope budget for `repo-map`.** Lowest-ranked
  hubs and clusters are dropped deterministically until the wire-encoded
  `wirecontract.ResponseEnvelope` (matching `httpwire.WriteJSON` with
  `SetEscapeHTML(false)` + trailing `\n`, honoring optional `req.Fields`) fits
  within `max_bytes`, setting `truth.truncated = true`, `truth.level = "partial"`,
  and `truth.omissions` (`detail: "response_byte_budget"`).
- **Operator observability.** Emits OTel metrics (`eshu_dp_codegraph_*`),
  span attributes (`eshu.query.codegraph.*`), and structured `slog` logs.

## Verification

```bash
go test -race -cover ./internal/query/codequery/codegraph/...
```
