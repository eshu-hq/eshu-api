# internal/storage/postgres/cloud/dns

Postgres persistence and active-generation read model for materialized
multi-cloud DNS records (`dns_records_current`, migrations `448_dns_records_current.sql` and `460_dns_records_current_scope_keyset_idx.sql`).

## Exported Surface

- `Store` — transaction-safe writer (`ReplaceGenerationRecords`) for atomic per-`(scope_id, generation_id)` DNS record materialization, active phase-gated sibling-resource lookup (`LoadActiveAccountResources`), and sibling readiness status queries (`ListAccountSiblingScopes`).
- `Reader` / `ReadDNSRecords` — bounded, keyset-paginated active-generation reader (`ingestion_scopes` + `scope_generations` join) with strict scoped-grant enforcement and `db.WithQuerySummary` spans.
- `Record`, `Filter`, `Page`, `Cursor`, `AccountResourceFact`, `AccountSiblingScope`, `NormalizeDNSName`, `NormalizeUnfingerprintedTargets` — typed read/write models, validated cursor helpers, and DNS target normalization helpers.
- `ErrInvalidFilter`, `ErrInvalidCursor` — typed validation errors mapped to HTTP 400 by the query handler.

## Invariants

- Empty tenant grants (`!AllScopes` with empty `AllowedScopeIDs` and empty `AllowedRepoIDs`) return an empty `Page` without issuing any SQL query.
- Reads filter via active `ingestion_scopes` (`status = 'active'` and `active_generation_id = r.generation_id`) and `scope_generations` (`status = 'active'`) semi-join so superseded or pending generations never leak onto read surfaces and selective `dns_records_current` indexes anchor reads directly.
- `LoadActiveAccountResources` requires `graph_projection_phase_state` `canonical_nodes_committed` for `<provider>_resource_materialization:<scope_id>` so Postgres never persists a `target_cloud_resource_uid` for an uncommitted Neo4j node.
- Un-fingerprinted hostname targets normalize case and trailing dots consistently while fingerprinted GCP/Azure HMAC payloads remain untouched.
- Only non-empty caller filter predicates are appended to the SQL `WHERE` clause so planner index selection remains sharp; single-scope grants emit scalar `r.scope_id = $1` equality so PostgreSQL scans `dns_records_current_scope_keyset_idx` in keyset order without sorting.
- Provider-filtered reads (eshu-hq/eshu-api#929) first run a density probe bounded by `LIMIT 10001` over the provider-leading prefix (`provider`, `account_id`, `record_type`) (`clouddns.read_dns_records.provider_probe`). At most 10,000 matching rows selects the sparse shape (`provider_sparse`): a `MATERIALIZED` provider subset, then the cursor, active-generation check, `ORDER BY`, and `LIMIT` over it. Otherwise the dense shape (`provider_dense`) keeps the ordered keyset walk. Both shapes inline the provider (closed enum, fixed literal map) and the validated `LIMIT` so plans built for pgx's cached prepared statements see real values (a generic plan otherwise costs `provider = $n` at a third of the table). Both shapes apply identical predicates and ordering, so the probe changes the access path, never the result.
- Reads without a provider filter issue one statement, byte-identical to the pre-#929 shape (`clouddns.read_dns_records`, bound `LIMIT`).
- A provider-leading keyset index (`provider, normalized_record_name, record_type, hosted_zone_id, record_uid`) would let one ordered walk serve every provider; it is a core-schema change tracked outside this repository.

## Verification

```bash
GOTOOLCHAIN=go1.26.12 go -C go test -race -count=1 ./internal/storage/postgres/cloud/dns
```
