# Content census — design record for `POST /api/v0/content/*` (#400-#406)

**Status** — design and census only. Nothing in this record is built, granted, enabled or proven
live. It records the binding design ruling ([eshu-api#69 comment
7397169629](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7397169629)) and the read
surface the later PRs must match. All seven routes still relay to core. A lane that moves must diff
against these tables and update them in the same change.

**Pins** (`go.mod`) — `github.com/eshu-hq/eshu/go/coreserve v0.8.0` and `github.com/eshu-hq/eshu/go`
`v0.0.0-20261202222436-ee2db95fe2ec`. Source paths below are relative to the second module; `Q/`
means `internal/query/`.

## Design ruling (binding)

1. **Seam.** Mount the seven exact `POST` paths through the pinned `coreserve.NewCoreServeMux`, the
   construction `core-api` runs. No eshu-hq/eshu PR or tag: `Q/serve_router.go` builds the content
   reader and `ContentHandler`, whose `Mount` registers all seven paths
   (`Q/contentread/content_handler.go`), so v0.8.0 suffices. Built only when a content flag is on:
   `DB` = content pool, `Graph` nil, `GovernanceAudit` nil, profile `production`, `Governance` from
   `GovernanceStatusConfigFromEnv` over the unfiltered getenv. A test proves no other path reaches
   the content library handler.
2. **Pool and role.** New package `internal/contentread`, pool `content_read`, role
   `eshu_api_content_read`, `ESHU_API_CONTENT_READ_DSN`, `ESHU_API_CONTENT_READ_MAX_CONNS` (default
   2, minimum 2), primary-pinned via `adminwrite.OpenPinnedWith`, `search_path=public`. The
   code-content pool is not reused: it is graph-coupled and over-granted.
3. **Flags.** One per operation; any one on opens the shared pool and mux. `1`/`true` parsing,
   canonical list pinned by test. A flag whose leaf has not merged keeps the forward.
4. **Env.** See "Env mirroring".
5. **PRs.** PR-0 this census. PR-1 pool, grants, probe, flags, boot, mount seam (no route flipped),
   `live-postgres-content` CI job, budget arithmetic. Then in parallel: PR-2 point reads (#404,
   #403, #401), PR-3a files and entities search (#405, #402), PR-3b dockerfile-installs and
   php-config (#400, #406). Per-issue comments after each merge.
6. **Live PostgreSQL proof is required for dark merge** in a new fail-on-skip job
   `live-postgres-content`.

### Panic containment (binding arbiter ruling, added after the census)

#403 ships with generic panic containment in the shared content local-serve function, covering all
seven ops: recover; if nothing was written, answer a fixed local 500 in the standard envelope, else
abort the connection. Emit one log, span error and counter, none carrying the panic value text. No
dest-side range check and no pin bump. Other lanes' missing recovery is `eshu-hq/eshu-api#702`.

### Dependency the ruling does not list

The library mux wraps its own auth. With `APIKey` empty it answers 401 to the shared-key bearer. The
boot must also set `APIKey` and `AuthEnforcementConfigured`, as `cmd/eshu-api/impact_boot.go` does.
`ScopedTokenResolver` and `BrowserSessionResolver` stay nil.

## Classification (common to all seven)

- **Store** — PostgreSQL only. No graph read with `Graph` nil.
- **Read or mutation** — read. No SQL on these paths writes. The unscoped search runs `SAVEPOINT`,
  `set_config`, `SET LOCAL enable_indexscan` and `RESET`: session settings, no data.
- **Credential classes** — today's gates (`api/content_terminate.go`,
  `api/content_search_terminate.go`): shared key terminates; any other bearer (scoped token, OIDC)
  or a session cookie relays to core; no credential or a junk cookie gets the local 401. Only the
  shared-key leg moves.
- **Audit** — core appends **no** audit row for a successful shared-key content read.
  `authMiddlewareWithRoutePolicy` (`Q/auth.go`) records denials only on this path (its allowed-read
  appender is nil for this constructor and applies to scoped bearers only), and `Q/contentread` has
  no audit call. So `GovernanceAudit` nil loses nothing for this credential class.
- **Consistency** — primary only. Replica routing is deferred.
- **Read-only enforcement** — `OpenPinnedWith` does **not** force read-only sessions. The pin
  refuses a superuser, a standby and a read-only server (`internal/adminwrite/pin.go`) and sets
  `search_path`; it sets no `default_transaction_read_only`. Write refusal rests on the grants
  alone.
- **Pool** — `content_read` for every op. A failed store read answers a fixed 500; missing
  substring-index readiness (SQLSTATE 55000) answers 503 on the search paths that check it.

## Repository selector resolution

Used by every op that takes `repo_id`/`repo_ids` (not `entities/read`; `php-config` takes `repo_id`
only). A canonical id (`repo://`, `repo-`, `repository:` prefix) runs no SQL. Anything else runs one
statement per selector, `ContentReader.MatchRepositories`
(`Q/content_reader_repository_catalog.go`):

- table `ingestion_scopes`, columns `scope_id`, `scope_kind`, `payload` (JSON keys `repo_id`, `id`,
  `name`, `repo_name`, `repo_slug`, `path`, `local_path`, `remote_url`).

The graph fallback is skipped (`Graph` nil, and the content handler passes nil explicitly). A
`remote_url` selector therefore does not match: the SQL `WHERE` omits it. Core's content handler
behaves the same. No match is 404, more than one is 409, a failed lookup is 500.

## Per-operation read surface

Column lists include columns used only in `WHERE`, `ORDER BY` or a function argument. Each op also
has the selector read above unless stated.

### #404 `POST /api/v0/content/files/read`

- SQL: `GetFileStatement` (`internal/content/artifacts/statements.go`).
- `content_files(repo_id, relative_path, commit_sha, content, content_hash, line_count, language, artifact_type)`.
- Functions: none. Transaction: one autocommit statement. Timeout: no `statement_timeout`; the
  request context is the only bound the library sets. Role or DSN level timeouts on a deployment are
  unverified.
- Limits: none. The whole file is returned, so response size and eshu-api memory follow file size.
  No paging, cursor or truncation. Missing file 404.

### #403 `POST /api/v0/content/files/lines`

- Same statement, columns, transaction and timeout as #404. The slice happens in Go
  (`ContentReader.GetFileLines`).
- Limits: `start_line < 1` becomes 1; `end_line < 1` or past the end becomes the last line;
  `start_line` past the end returns empty content with `line_count` 0.
- **Defect in the pinned library** (`eshu-hq/eshu#12041`): `GetFileLines` panics when
  `1 <= end_line <= start_line - 2` with `start_line <= line count`. `end_line == start_line - 1`
  returns empty content and does not panic, and `start_line` past the file takes the empty branch.
  Reproduced on v0.8.0 through `NewCoreServeMux` with `start_line` 5, `end_line` 2. Today the relay
  answers eshu-api's 503 "core is unavailable" (`api/dispatch.go`, from the code; not run live).
- Parity claim the lane must prove (not yet proven):

> files/lines has differential parity on every matrix row except one declared carve-out. For `1 <= end_line <= start_line - 2` with `start_line` within the file, the pinned library panics. The relay answers eshu-api's 503 "core is unavailable"; the local lane answers a fixed 500. Neither is a served result. The carve-out ends when the pin carries the upstream fix.

### #401 `POST /api/v0/content/entities/read`

- SQL: `ContentReader.GetEntityContent` (`Q/content_reader_entity.go`). The repository-filtered
  variant is for scoped callers, which relay.
- `content_entities(entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, language, source_cache, metadata)`.
- No selector read. One autocommit statement, no `statement_timeout`. No paging. Missing entity 404.

### #405 `POST /api/v0/content/files/search`

With a repository filter (`Q/content_reader_search_page.go`, `Q/content_reader_search_snippets.go`):

- `content_files(repo_id, relative_path, commit_sha, content_hash, line_count, language, artifact_type, content, content_lower)`.
  `content` is read by `ILIKE` and by the snippet `substring`; `content_lower` locates the match.
- One autocommit statement. No readiness function and no `statement_timeout`.

Without a repository filter (`Q/search/unscoped/`):

- one `REPEATABLE READ READ ONLY` transaction: `eshu_require_content_substring_indexes_ready()`,
  then `eshu_require_content_lower_trgm_index_ready()`, then windowed and trigram-tail statements
  over the same `content_files` columns except `content`; a partial page also counts rows by
  `(repo_id, relative_path)`.
- then a second read-only repeatable-read transaction for snippets:
  `content_files(repo_id, relative_path, content_hash, content, content_lower)`.
- Timeouts: budget 2000 ms by default, `budget_ms` 100-10000 per request; `statement_timeout` is set
  per statement inside each transaction; the snippet re-read is capped at 1 s and degrades to no
  snippet.

Limits: `limit` default 50, max 200; `offset` max 10000, negative becomes 0; truncation by a
`limit+1` probe. `cursor` (`repo_id`, `relative_path`) and `budget_ms` are unscoped only; naming
entity fields in the cursor is 400. `rank_cursor` is rejected as unsupported for files. Unscoped
partial answers are 200 with `partial`, `truncated` and `documents_not_searched`. Rerank (embedder
on, single repository) is in-process, 2 s cap, no extra SQL.

### #402 `POST /api/v0/content/entities/search`

- With a repository filter (`Q/content_reader_entity_search_page.go`): one autocommit statement, no
  readiness function.
- Without one: one read-only repeatable-read transaction that calls
  `eshu_require_content_substring_indexes_ready()` only (not the lower index function), then the
  windowed and tail statements. Budget 2000 ms (`budget_ms` is refused).
- Both:
  `content_entities(entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, language, source_cache, metadata)`.
- Limits and offset as #405. `cursor` (`repo_id`, `relative_path`, `start_line`, `entity_id`) is
  unscoped only and needs `entity_id`. `rank_cursor` needs exactly one repository, no offset, no
  `cursor` and an enabled ranker; it reads the first 200 lexical rows (plus one probe) with the same
  statement and answers 409 when the window changes. Long docstrings are clipped in Go.

### #400 `POST /api/v0/content/dockerfile-installs/search`

- SQL: `Q/content_reader_dockerfile_install.go`.
- `content_entities(entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, metadata)`.
- One autocommit statement, no `statement_timeout`.
- Limits: `package` required, at most 256 bytes, no spaces or controls; `limit` 0-50, default 10;
  `repo_id` or `repo_ids`, not both. Keyset `cursor` carries a hash of package and repository scope,
  and a mismatch answers 400. `truncated` by `limit+1`, with `next_cursor`.

### #406 `POST /api/v0/content/php-config/search`

- SQL: `Q/content_reader_php_config.go`.
- `content_entities(entity_id, repo_id, relative_path, entity_type, entity_name, start_line, end_line, language, metadata)`.
  `source_cache` is selected as a literal `''` and is not read.
- One autocommit statement, no `statement_timeout`.
- Limits: exactly one of `directive` or `mode` (`mod_php`, `php-fpm`); `limit` 1-200, default 50;
  opaque base64 `cursor`, at most 2048 bytes, bound to the query. `truncated` by `limit+1`, with
  `next_cursor`.

## Grant manifest (role `eshu_api_content_read`)

Dest-authored and digest-pinned in `internal/contentread`. This is the union of the surfaces above.

```sql
GRANT USAGE ON SCHEMA public TO eshu_api_content_read;
GRANT SELECT (repo_id, relative_path, commit_sha, content, content_hash,
              line_count, language, artifact_type, content_lower)
  ON content_files TO eshu_api_content_read;
GRANT SELECT (entity_id, repo_id, relative_path, entity_type, entity_name,
              start_line, end_line, language, source_cache, metadata)
  ON content_entities TO eshu_api_content_read;
GRANT SELECT (scope_id, scope_kind, payload)
  ON ingestion_scopes TO eshu_api_content_read;
GRANT SELECT (singleton, state)
  ON content_substring_index_state TO eshu_api_content_read;
GRANT EXECUTE ON FUNCTION eshu_require_content_substring_indexes_ready()
  TO eshu_api_content_read;
GRANT EXECUTE ON FUNCTION eshu_content_substring_indexes_valid()
  TO eshu_api_content_read;
GRANT EXECUTE ON FUNCTION eshu_require_content_lower_trgm_index_ready()
  TO eshu_api_content_read;
```

Function reads (all three are invoker-rights; none is `SECURITY DEFINER`):

| Function | Latest definition | Reads |
| --- | --- | --- |
| `eshu_require_content_substring_indexes_ready` | migration 057 | `content_substring_index_state(singleton, state)`; calls the `_valid` function |
| `eshu_content_substring_indexes_valid` | migration 135 | `pg_catalog` only (`pg_index`, `pg_class`, `pg_am`, `pg_attribute`, `pg_opclass`) |
| `eshu_require_content_lower_trgm_index_ready` | migration 176 | `pg_catalog` only, same five |

Tables come from migrations 001, 004 and 057; `content_lower` is the generated column of 176. No
row-level security or policy on them was found. Against `coreserve.CodeContentReadGrants`
(`code_content.go`), this drops `indexed_at`, `active_generation_id`, `source_key` and eleven other
tables, and adds the lower-index function.

**`EXECUTE` caveat.** PostgreSQL grants function `EXECUTE` to `PUBLIC` by default, and no `REVOKE`
on these three was found in the migrations. The grants above state intent; the "revoked EXECUTE"
proof must revoke from `PUBLIC` in its throwaway database, or it proves nothing. A missing grant
gives a local 503 through the boot probe. A 42501 raised at request time (probe bypassed, or a revoke
after boot) maps to the library's fixed 500, not 503. Whether any deployment revokes `PUBLIC` is
unverified.

## Pool budget block

- **Ceilings** — default 2, minimum 2, primary line. Design values, not measured.
- **Arithmetic** (`internal/poolbudget/primary.go`) — share is `(1000 - 873 - 60) / (1 + 1) = 33`
  per replica. Full-default demand is 49 today across eleven consumers. Content adds the twelfth
  term: `49 + 2 = 51` of 33, eighteen over. Enabling everything at once is refused at boot.
- PR-1 adds the term to `primary.go`, re-pins `budget_test.go`, and adds content demand to the joint
  `SaturatingAdd` boot check, including the checks of lanes that boot after it.
  `internal/poolbudget/doc.go` and `budget_test.go` still stop at ten consumers and 47 (code-content
  is missing); fix both in the same change.
- **Live enablement is blocked** on the read-only re-census (`SHOW max_connections`,
  `pg_stat_activity` fleet counts at peak; see `code-flow-census.md`). 1000 and 873 are stale QA
  numbers.

## Flags

| Issue | Flag |
| --- | --- |
| #404 | `ESHU_API_CONTENT_FILES_READ_COMPUTE` |
| #403 | `ESHU_API_CONTENT_FILES_LINES_COMPUTE` |
| #401 | `ESHU_API_CONTENT_ENTITIES_READ_COMPUTE` |
| #405 | `ESHU_API_CONTENT_FILES_SEARCH_COMPUTE` |
| #402 | `ESHU_API_CONTENT_ENTITIES_SEARCH_COMPUTE` |
| #400 | `ESHU_API_CONTENT_DOCKERFILE_INSTALLS_SEARCH_COMPUTE` |
| #406 | `ESHU_API_CONTENT_PHP_CONFIG_SEARCH_COMPUTE` |

All default off; `1` or `true` turns one on. With a flag on, an unset DSN, a superuser or standby
session, or a missing grant (found by the boot probe) answers a local 503, never a forward.

## Env mirroring

- The mux's getenv serves only `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER` for this path. Accepted
  (`internal/searchembedruntime/config.go`; surrounding space trimmed, case-sensitive): unset,
  `hash`, `local_hash`, `auto_hash`. With no profiles passed, unset leaves the embedder off and the
  other three select the local hash embedder. Any other value, `auto` included, is a constructor
  error; with a content flag on it refuses boot.
- Non-empty `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON`: files and entities search answer local 503 with
  one error log; never passed to the mux. (Stricter than core, which selects an explicit
  `hash`/`local_hash` embedder before reading profiles.)
- `ESHU_CONTENT_SEARCH_BUDGET_MS` is not wired; `core-api` does not apply it either (only
  `eshu-local-api` does), so both run 2000 ms (`eshu-hq/eshu#12043`).
- Rerank and `rank_cursor` parity need matching embedder values on both deployments. Core must run
  the `production` profile.
- `core-api` adds Deprecation and Sunset headers in outer middleware, not in the library mux.
  eshu-api has its own (`api/deprecation.go`); the differential must confirm they match.

## Lane file hygiene and rollback

- `scripts/check-parity.sh` forbids store symbols and body parsing in the four
  `api/content*_{wave,terminate}.go` files. Local compute goes in new files, and any gate change is
  explicit.
- Rollback inverse: flag off forwards again byte for byte. No data migrates and no other family
  moves. With all seven off, no pool opens and no mux is built. Code rollback removes the mount seam
  and the twelfth budget term.

## Proof checklist (required, none claimed yet)

- [ ] Flags off: existing suites green; pool source and mux builder never called.
- [ ] Flag on, shared key: zero core hits with core unreachable; store-query spans present.
- [ ] Scoped token, OIDC bearer, session cookie still relay; no credential and junk cookie keep the
      local 401.
- [ ] No other path reaches the content library handler.
- [ ] Live differential on status, headers, body: success, 400, 404, selector errors, denials, line
      clamps, empty ranges, limit, offset, cursor, truncated, budget partials, rerank on and off,
      `rank_cursor` start, resume, 409 and unsupported, trailing slash. Normalize only `elapsed_ms`,
      `overrun_ms`, `Server-Timing` values.
- [ ] Grants sufficient; no write privilege. The necessity sweep, per column and function, asserts
      the probe verdict naming the missing object and, with the probe bypassed, a request-time 500
      (42501).
- [ ] Local 503, never a forward: unset DSN, superuser, standby, and (via the boot probe) missing
      grant and revoked `EXECUTE`.
- [ ] Panic carve-out: a test pins that the reference mux panics, so a fixed pin fails it; the local
      lane answers the fixed 500 with zero core hits; flag off answers the relay's 503.
- [ ] `end_line == start_line - 1` and `start_line` past the line count are in the parity matrix.
- [ ] A recovered panic emits one log, span error and counter with no panic value text; a panic after
      the first write aborts the connection.
- [ ] Per-op p50/p95 local against relay; pool waits at 2 and 4 connections.
- [ ] Spans, metrics, logs, with a canary proving no body values leak.
- [ ] Governance-audit row count unchanged.
- [ ] Flag off restores the forward byte for byte.
- [ ] `live-postgres-content` runs and fails on skip.

An offline probe of v0.8.0 (recording SQL driver, `Graph` nil), run while writing this census and
not part of the repository, confirmed the statement order per route, the 401 without `APIKey` and
the line-range panic. It proves no grant, plan or live behavior.

## Known limits and deferred

- A CI differential compares the pinned library with itself, so live enablement needs the deployed
  core at the same pin.
- At 2 connections, unscoped searches (up to 10 s with `budget_ms`) can queue point reads.
- File bodies are built in the eshu-api process. The `rank_cursor` window cache is per process.
- Deferred: scoped-token, OIDC-bearer and browser-session resolution (excluded; those classes keep
  relaying); any live-environment proof, deployment or flag enablement; the primary re-census and
  replica routing; apilib extraction and any eshu-hq/eshu change.

## Refs

Epic `eshu-hq/eshu-api#69`; ops `#400`-`#406`; design ruling in the Status link. Follow-ups:
`eshu-hq/eshu#12041` (line-range panic), `eshu-hq/eshu#12043` (budget env), `eshu-hq/eshu-api#702`
(lane panic recovery). Format precedent: `code-flow-census.md`. This record changes no behavior.
