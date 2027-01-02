# internal/query/rulepack

Read-only HTTP handlers and PostgreSQL snapshot store for registered
`correlation-pack/v1` rule packs and shadow-plan diffing.

## Routes

- `GET /api/v0/rule-packs` — lists rows from `public.rule_pack_registry` with
  optional `source`, `domain`, and `status` filters and bounded `limit`/`offset`
  pagination (`default 100`, `max 500`).
- `GET /api/v0/rule-packs/{name}` — returns one registered pack by name along
  with its `admission_decisions` state counts for the pack's domain (`404` when
  unknown).
- `POST /api/v0/rule-packs/diff` — decodes and validates candidate (and optional
  baseline) `correlation-pack/v1` YAML via `github.com/eshu-hq/eshu-sdk/rulepack`,
  reads active input facts inside a single `READ ONLY ISOLATION LEVEL REPEATABLE READ`
  PostgreSQL transaction (with delta-overlay support and bounded row cap),
  enforces `querycontract.RepositoryAccessFilterFromContext`, evaluates both
  packs via `rulepack/evaluator`, and returns deterministic, bounded added /
  removed / changed intent and decision diffs. Zero PostgreSQL or Neo4j writes
  ever occur.

## Fail-Closed Guarantees

- Unconfigured store (`Store == nil`) returns `503 backend_unavailable`.
- Empty scoped-token grants evaluate against zero facts without reading
  PostgreSQL.
- All response arrays in `/api/v0/rule-packs/diff` are capped at
  `DiffMaxOutputItems` (`500`) with explicit `truncated` flags.
