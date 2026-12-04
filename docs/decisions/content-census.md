# Content census — design record for `POST /api/v0/content/*` (#400-#406)

**Status** — design and census record. PR-1 built the pool, grants, probe and mount seam; PR-2
flipped the three point reads dark (see "Point reads proof (PR-2)"); PR-3a flipped files and
entities search dark (see `contracts/content-search-files-entities-compute.md`); PR-3b flipped
`dockerfile-installs/search` and `php-config/search` dark (see
`contracts/content-search-dockerfile-php-compute.md`). No flag is enabled on any deployment. It
records the binding design ruling ([eshu-api#69 comment
7397169629](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7397169629)) and the read
surface the later PRs must match. A later [ruling
amendment](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7397641178) is recorded
verbatim in the sections it changes. All seven routes serve locally only with their flag on; with it
off a route relays to core. A lane that moves must diff against these tables and update them in the
same change.

Correction (append-only, dated 2026-12-04): PR-1 has since built the pool, probe, flags, boot and
mount seam, so "nothing in this record is built" no longer holds for those. No route is flipped,
all seven still relay to core, and live enablement is still blocked. Where this record says a route
answers a local 503, that holds only for a flipped ON route; an unflipped route keeps the forward.
With no shared key every content route answers 401 at the wave gate, flipped or not.

Correction (append-only, dated 2026-12-04, PR-2): the three point reads are now flipped, so "No
route is flipped, all seven still relay to core" above no longer holds for `files/read`,
`files/lines` and `entities/read`. With its flag on, each answers a shared-key request locally (or
the local 503 for a missing piece) and never forwards it. The four searches still relay to core.
Live enablement is still blocked.

Correction (append-only, dated 2026-12-04, PR-3a): `files/search` and `entities/search` are now
flipped too, so "The four searches still relay to core" above no longer holds for those two. With
its flag on, each answers a shared-key request locally (or the local 503 for a missing piece) and
never forwards it. `dockerfile-installs/search` and `php-config/search` still relay to core. Live
enablement is still blocked.

Correction (append-only, dated 2026-12-04, PR-3b): `dockerfile-installs/search` and
`php-config/search` are now flipped too, so "`dockerfile-installs/search` and `php-config/search`
still relay to core" above no longer holds. All seven routes are flipped: with its flag on, each
answers a shared-key request locally (or the local 503 for a missing piece) and never forwards it.
Live enablement is still blocked.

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
3. **Flags.** One per operation; the lane has one shared pool and mux. With any one on, a valid embedder,
   a blank or `production` query profile, a shared key and a set DSN open the pool, and the mux is
   built only after a compatible probe. `1`/`true` parsing, canonical list pinned by test. A flag
   whose leaf has not merged keeps the forward.
4. **Env.** Replaced by the amendment; see "Env mirroring".
5. **PRs.** PR-0 this census. PR-1 pool, grants, probe, flags, boot, mount seam (no route flipped),
   `live-postgres-content` CI job, budget arithmetic. Then in parallel: PR-2 point reads (#404,
   #403, #401), PR-3a files and entities search (#405, #402), PR-3b dockerfile-installs and
   php-config (#400, #406). Per-issue comments after each merge.
6. **Live PostgreSQL proof is required for dark merge** in a new fail-on-skip job
   `live-postgres-content`.

### Panic containment (binding arbiter ruling, added after the census)

Recorded on `eshu-hq/eshu-api#403`:
[comment 7397397770](https://github.com/eshu-hq/eshu-api/issues/403#issuecomment-7397397770) and
[comment 7397558548](https://github.com/eshu-hq/eshu-api/issues/403#issuecomment-7397558548).

#403 ships with generic panic containment in the shared content local-serve function, covering all
seven ops: recover; if nothing was written, answer a fixed local 500 in the standard envelope, else
abort the connection. The fixed message names no store, input or panic text. Emit one error log,
one span error and one counter increment labelled by route only; the log carries the panic's Go
type and stack frames, not the panic value text. The `internal/otelsdk` tracer provider records no
SDK panic exception event on any span, so a library span ending under a panic carries no
SDK-recorded panic value. No dest-side range check and no pin bump. Other lanes' missing recovery
is `eshu-hq/eshu-api#702`.

### Shared-key identity lookup (binding ruling amendment)

**Shared-key identity lookup (carve-out).** core-api runs its scoped-token chain before the shared-key compare, so a shared-key request to core performs a PostgreSQL identity-token lookup. The local content lane judges only the shared key and performs no identity lookup. Three behaviours therefore differ, by design: (1) while the identity store is unavailable, core answers 503 and appends a `DecisionUnavailable` governance row, and the local lane answers from the content pool and appends no row; (2) on any other identity-store error, core answers 401 and appends a denial row, and the local lane answers normally; (3) if the shared key's value is also an issued scoped token (identity table, OIDC, or file registry), core serves the request as that scoped principal and the local lane serves it as the shared principal. Parity claims for the content lane exclude these three cases. The local lane appends no governance-audit rows in any case.

The content mux keeps no scoped-token resolver and nil audit. Dark merge needs the text above in the census and each content PR body, plus the tests below.

**Before any content flag is turned on live**, record on this issue (`eshu-hq/eshu-api#69`): owner acceptance of the carve-out; a read-only check that the shared key's token hash is absent from the identity token table and the key is absent from `ESHU_SCOPED_TOKENS_FILE` on the target deployment; and whether operators alert on `DecisionUnavailable` rows or `eshu_dp_auth_identity_store_unavailable_total` for content traffic.
Also record that core-api runs the production profile (`ESHU_QUERY_PROFILE` unset or `production`); see "Env mirroring".

Latency and pool condition: before any content flag goes on live, record on #69 the chosen `ESHU_API_CONTENT_READ_MAX_CONNS` with pool-budget arithmetic showing it fits after the read-only re-census, and a harness run at that ceiling, at expected peak concurrent content callers per replica, on a representative corpus, giving local and relay p50/p95 and reader `WaitCount`/`WaitDuration` per operation ([ruling](https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563)).

"The tests below" are listed in "Proof checklist". At the pin, `Q/auth.go` runs the resolver before
the shared-key compare. Sibling lanes that skip the lookup without declaring it are
`eshu-hq/eshu-api#704`.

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
- **Audit** — core appends **no** audit row for a successful shared-key content read. On this path
  `authMiddlewareWithRoutePolicy` (`Q/auth.go`) records denial rows and, when the identity store is
  unavailable, a `DecisionUnavailable` row; its allowed-read appender is nil for this constructor
  and applies to scoped bearers only, and `Q/contentread` has no audit call. So `GovernanceAudit`
  nil loses nothing on a successful read. The rows core appends on identity-store errors are not
  appended locally (see "Shared-key identity lookup").
- **Consistency** — primary only. Replica routing is deferred.
- **Read-only enforcement** — `OpenPinnedWith` does **not** force read-only sessions. The pin
  refuses a superuser, a standby and a read-only server (`internal/adminwrite/pin.go`) and sets
  `search_path`; it sets no `default_transaction_read_only`. Write refusal rests on the grants
  alone. **Do not set `default_transaction_read_only=on`** on the role or the DSN to compensate:
  the pin's read-write check (`ValidateConnectTargetSessionAttrsReadWrite`, pgx v5.13.0
  `pgconn/config.go`) runs `show transaction_read_only` on every physical connection and refuses
  `on`, so the pool would never get a connection.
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
- **Split count** (the library's "line count", and what "within the file" means below):
  `len(strings.Split(content, "\n"))`. When content ends in a newline it is the stored
  `line_count + 1`.
- Limits: `start_line < 1` becomes 1; `end_line < 1` or greater than the split count becomes the
  split count; `start_line >= split count + 1` returns empty content with response `line_count` 0.
- **Defect in the pinned library** (`eshu-hq/eshu#12041`): `GetFileLines` panics when
  `1 <= end_line <= start_line - 2` with `start_line <= split count`. So on a newline-terminated
  file `start_line = line_count + 1` is **inside** the panic set. `end_line == start_line - 1`
  returns empty content and does not panic, and `start_line >= split count + 1` takes the empty
  branch.
  Reproduced on v0.8.0 through `NewCoreServeMux` with `start_line` 5, `end_line` 2. Live, the relay
  answers eshu-api's 503 "core is unavailable": core's `net/http` aborts the connection
  (`TestContentFilesLinesPanicLive`).
- Parity claim (proven for the PR-2 matrix; see "Point reads proof (PR-2)"):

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

**Best-effort exception.** The unscoped files search re-reads snippets best-effort
(`Q/content_reader_search_snippets.go`, lines 128-180). On this path, `content` is the only column
that re-read needs. Without its `SELECT` (probe bypassed, or a revoke after boot), that request
answers 200 with snippets omitted, a `search snippet enrichment degraded to omission` warn log and
a span error, not 500.

## Pool budget block

- **Ceilings** — default 2, minimum 2, primary line. Design values, not measured.
- **Arithmetic** (`internal/poolbudget/primary.go`) — share is `(1000 - 873 - 60) / (1 + 1) = 33`
  per replica. Full-default demand before content is 53 across thirteen consumers (51 across twelve
  until the package-registry reader, `eshu-hq/eshu-api#705`, opened before content; 49 across eleven
  until the findings reader, `eshu-hq/eshu-api#708`). Content is the fourteenth term:
  `53 + 2 = 55` of 33, twenty-two over. Enabling everything at once is refused at boot.
- PR-1 added the term to `primary.go`, re-pinned `budget_test.go`, and added content demand to the
  joint `SaturatingAdd` boot check (`cmd/eshu-api/content_reader_boot.go`). Content opens last,
  after the package-registry reader, so only its own check sums all fourteen terms. The census
  found `internal/poolbudget/doc.go` and `budget_test.go` stopped at ten consumers and 47
  (code-content was missing); they now cover every primary-line consumer and pin fourteen and 55.
- Correction (append-only, dated 2026-12-04): this block is a design-time record. Code-content landed
  as the eighth term, not the twelfth. The primary line now records 53 at the thirteen defaults
  (26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2) against a share of 33, spare -20; the twelfth
  term is the findings reader and the thirteenth the package-registry reader. The "49 across eleven
  consumers" and "`49 + 2 = 51`" figures above no longer describe the current line.
- Correction (append-only, dated 2026-12-04): the content reader then joined as the fourteenth and
  last term, after the package-registry reader. The line records 55 at the fourteen defaults
  (26 + 4 + 3 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2 + 2) against a share of 33, spare -22, and the
  package-registry check is a thirteen-term prefix.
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

**Env mirroring (replaces item 4).** The mux reads only `ESHU_SEMANTIC_SEARCH_LOCAL_EMBEDDER`. `ESHU_SEMANTIC_PROVIDER_PROFILES_JSON` is never passed to the mux. Files and entities search answer local 503, with one error log at boot, only when the registry is non-empty and the embedder value is unset or blank after trimming. With `hash`, `local_hash`, or `auto_hash`, both searches are served locally whatever the registry holds. An invalid embedder value with a content flag on refuses boot. `ESHU_CONTENT_SEARCH_BUDGET_MS` is not wired. Rerank and `rank_cursor` parity requires equal rerank enablement on both deployments, not equal values: both values in `{hash, local_hash, auto_hash}` in any mix, or both unset with no provider profile selected on core. Operator remedy for the blocked case: set `auto_hash` on both deployments. Core must run the production profile: `ESHU_QUERY_PROFILE` unset or `production` on core-api. The content mux is built with profile `production` and never reads that variable. With core on any other profile, every enveloped content answer differs from core's in `truth.profile`. eshu-api cannot see core's environment, so this is an enablement condition and not a runtime check. One case is checked: with any content flag on, an `ESHU_QUERY_PROFILE` in eshu-api's own environment that is neither blank nor `production` refuses boot.

Source facts at the pin:

- `ConfigFromEnv` (`internal/searchembedruntime/config.go`) trims the embedder value and is
  case-sensitive. Any value other than unset, `hash`, `local_hash` or `auto_hash` (`auto` included)
  is a constructor error.
- `newCoreContentHybridRanker` (`Q/serve_adapters_data.go`) reads only whether the config is
  enabled and then builds the same local hash ranker. That is why content rerank parity needs equal
  enablement, not equal values.
- `core-api` does not apply `ESHU_CONTENT_SEARCH_BUDGET_MS` either (only `eshu-local-api` does), so
  both run 2000 ms (`eshu-hq/eshu#12043`).
- `core-api` adds Deprecation and Sunset headers in outer middleware, not in the library mux
  (`go/cmd/core-api/main_wiring.go`, `wrapCoreAPIMiddleware`). eshu-api has its own (`api/deprecation.go`). The live
  harness's core origin runs a copy of that chain (`coreAPIChain`), and the forward relays core's headers over
  eshu-api's. **Declared delta:** on `/api/v0/`, flag on equals the forward byte for byte, `Deprecation: true` and
  `Sunset` included (framing excepted: see "Declared framing delta" in `contracts/content-point-reads-wave.md`), only
  when `ESHU_API_V0_SUNSET_DATE` is identical on core-api and eshu-api or unset on both, with no surrounding whitespace
  (core-api trims the value, eshu-api does not). Otherwise the forward carries core's `Sunset` and the local lane
  eshu-api's. On `/api/v1/`, status and body match, but the forward relays core-api's `Deprecation: true` and `Sunset`
  (stamped on the rewritten `/api/v0/` request) and the local lane carries neither, so `/api/v1/` callers lose both
  headers when a flag goes on. Proofs: `TestContentFlippedRoutesLive` subtests `v1 alias differs only by the declared
  Deprecation and Sunset delta` and `sunset skew: the forward relays core's Sunset, the lane answers dest's`, plus the
  per-row `Deprecation`/`Sunset` assertions in its flag-on/flag-off subtest. Enablement condition: equal
  `ESHU_API_V0_SUNSET_DATE` on both, as above. Follow-up: `eshu-hq/eshu-api#715`.

## Lane file hygiene and rollback

- `scripts/check-parity.sh` forbids store symbols and body parsing in the four
  `api/content*_{wave,terminate}.go` files. Local compute goes in new files, and any gate change is
  explicit.
- Rollback inverse: flag off forwards again byte for byte. No data migrates and no other family
  moves. With all seven off, no pool opens and no mux is built. Code rollback removes the mount seam
  and the fourteenth budget term.

## Proof checklist (required; ticked by the last content PR)

Boxes are ticked when the last content PR merges. This PR (shared boot) proves the fail-on-skip `live-postgres-content` job, the live differential harness over the shared-boot corpus, grant necessity, the panic signals and flag-off.

Each leaf claims the rows for its own routes in its own proof section. The point reads claim theirs
in "Point reads proof (PR-2)" below. Files and entities search claim theirs in
`contracts/content-search-files-entities-compute.md`, dockerfile-installs and php-config search in
`contracts/content-search-dockerfile-php-compute.md`. The boxes stay open until every leaf has claimed them.

- [ ] Flags off: existing suites green; pool source and mux builder never called.
- [ ] Flag on, shared key: zero core hits with core unreachable; store-query spans present.
- [ ] Scoped token, OIDC bearer, session cookie still relay; no credential and junk cookie keep the
      local 401.
- [ ] No other path reaches the content library handler.
- [ ] Live differential on status, headers, body: success, 400, 404, selector errors, denials, line
      clamps, empty ranges, limit, offset, cursor, truncated, budget partials, rerank on and off,
      `rank_cursor` start, resume, 409 and unsupported, trailing slash. Normalize only `elapsed_ms`,
      `overrun_ms`, `Server-Timing` values. The three shared-key identity-lookup cases are excluded.
- [ ] Grants sufficient; no write privilege. The necessity sweep, per column and function, asserts
      the probe verdict naming the missing object and, with the probe bypassed, a request-time 500
      (42501). Exception: `content` on the unscoped files search answers 200 with snippets omitted
      and the warn log.
- [ ] Local 503, never a forward: unset DSN, superuser, standby, and (via the boot probe) missing
      grant and revoked `EXECUTE`.
- [ ] Panic carve-out: a test pins that the reference mux panics, so a fixed pin fails it; the local
      lane answers the fixed 500 with zero core hits; flag off answers the relay's 503.
- [ ] `end_line == start_line - 1` and `start_line >= split count + 1` are in the parity matrix.
- [ ] On a newline-terminated file, `start_line = line_count + 1` with
      `1 <= end_line <= start_line - 2` is tested as a panic carve-out case.
- [ ] A recovered panic emits one log, span error and counter with no panic value text; a panic after
      the first write aborts the connection.
- [ ] Per-op p50/p95 local against relay; pool waits at 2 and 4 connections.
- [ ] Spans, metrics, logs, with a canary proving no body values leak.
- [ ] The local lane appends no governance-audit row.
- [ ] Flag off restores the forward byte for byte.
- [ ] `live-postgres-content` runs and fails on skip.

### Point reads proof (PR-2: #404, #403, #401)

Live tests in `cmd/eshu-api`, run by `live-postgres-content`. Each per-operation corpus is
`content_corpus_<op>_test.go`, and every row names its expected status.

- Flags off: `TestContentFlippedRoutesLive` sets each flag to `false`. Each row forwards once,
  matches a server with no content wiring byte for byte, and builds no library.
- Flag on with core unreachable: the same test shows every row comes from the library, with zero
  core contact and the same status, headers and body as the forward, `Deprecation: true` and
  `Sunset` asserted on both (framing excepted: see "Declared framing delta" in
  `contracts/content-point-reads-wave.md`). Rollback is the exact inverse of the flag for `/api/v0/`
  with equal `ESHU_API_V0_SUNSET_DATE` only; see the declared delta under "Env mirroring".
- Subtree spellings: the wave registers each twin as a subtree pattern, so `POST <route>/x` and
  `<route>/x/y` reach the local lane. It answers core's standard `404 page not found` (net/http's
  `text/plain` body and `X-Content-Type-Options: nosniff`) without reaching the library, byte for
  byte what the forward relays (framing excepted: see "Declared framing delta" in
  `contracts/content-point-reads-wave.md`) (`TestContentFlippedRoutesLive` subtree subtest,
  `TestContentDifferentialLive` every-flag-on subtest, `TestContentLocalSubtreeAnswersCoreNotFound`
  for every route in the table, search routes included).
- Credentials: scoped token, OIDC bearer and session cookie relay once with core's bytes. No
  credential and a junk cookie get the dest 401 with no core or library contact.
- Unset DSN: the route answers the local 503 with no `Retry-After` and no forward.
- No governance-audit row on the local lane: the guarantee is
  `TestContentMuxDepsCarryNoResolverOrAudit` (the dest mux is built with no audit appender). The
  live counts in `TestContentFlippedRoutesLive` and `TestContentDifferentialLive` are observations
  only: the manifest role holds no `INSERT`, so a wired appender would pass them too.
- Library differential: `TestContentDifferentialLive` covers success, 400 (malformed, empty,
  wrong type, missing field), 404, selector forms (id, padded id, name, slug, the `repo_name`,
  `path` and `local_path` payload keys, the `repository:` and `repo://` canonical prefixes, which
  run no lookup), a `remote_url` selector that does not match (404), a failed selector lookup
  (500, a NUL byte PostgreSQL refuses), 409 ambiguous selector and line ranges. Its shared-key
  subtest checks the library 401 parity on every route. Line ranges cover clamps on both ends, `end_line ==
  start_line - 1`, `start_line >= split count + 1`, `start_line = line_count + 1` inside a
  newline-terminated file, the empty file, the unterminated file and the trailing-slash twin. The
  pinned library mux does not register the twin, so both sides answer it 404. The point reads' 500
  rows are NUL bytes PostgreSQL refuses.
- Envelope negotiation: every corpus row runs twice in the library differential and the flipped
  route proof, plain and with `Accept: application/eshu.envelope+json`. At the pin, 200 and the
  ambiguous-selector 409 answer the envelope; the library's 400, 404 and 500 stay plain whatever
  `Accept` says (the files/lines panic 500 is eshu-api's own writer, which does negotiate). The
  `/api/v1/` alias runs one enveloped row per status.
- Concurrency: `TestContentFlippedRoutesLive` replays every flipped route's rows, plain and
  enveloped, from 16 concurrent callers on the default reader pool under `-race`, matching each
  answer to the forward's.
- Panic carve-out: `TestContentFilesLinesPanicLive` pins that the reference panics on five rows,
  including `start_line = line_count + 1` on the newline-terminated file. On those rows the local
  lane answers the fixed 500 with zero core contact, one counter row, one log line and one span
  error each. Flag off answers the relay's 503.
- Signals: `TestContentFlippedTelemetryLive` checks the lane span per call, the library's exported
  `postgres.query` spans, the reader pool's `content read` store spans (`internal/storespans`,
  recorded through the request context) and the native `local_ok` series. No request-body canary
  value reaches logs, metrics or any span exported while the route served.
- Panic signals in exported spans: the pinned library's own `postgres.query` span ends under the
  panic (see "Panic containment" for the tracer provider setting). `TestContentFilesLinesPanicLive`
  fails on any exception event, panic text or request line value in any span exported while the
  local lane served the panic rows.
- Error-path spans: the library calls `span.RecordError` on store errors. Core's bounded connector
  reduces them to the fixed `postgres store statement failed`. The telemetry proof sends NUL-byte
  canary bodies that take that path and scans every exported span.
- Latency and pool waits: `TestContentPointReadsLatencyTable` results are in [`content-census-point-read-latency.md`](content-census-point-read-latency.md).

Added by the ruling amendment:

**Added proof:** the content mux gets nil resolver and nil audit and a shared-key request calls no resolver; a characterisation test that `NewCoreServeMux` with an erroring resolver rejects a shared-key request at the pin (or cite `auth.go` if the sentinel is not exported); a table test over embedder value by registry presence; a hermetic rerank-equivalence test across the three enabled values and unset.

`coreserve v0.8.0` exports no identity-store-unavailable sentinel, so for the 503 branch cite
`Q/auth.go`.

An offline probe of v0.8.0 (recording SQL driver, `Graph` nil), run while writing this census and
not part of the repository, confirmed the statement order per route, the 401 without `APIKey` and
the line-range panic. It proves no grant, plan or live behavior.

## Known limits and deferred

- A CI differential compares the pinned library with itself, so live enablement needs the deployed
  core at the same pin.
- At 2 connections, unscoped searches (up to 10 s with `budget_ms`) can queue point reads.
- File bodies are built in the eshu-api process. The `rank_cursor` window cache is per process.
- Unscoped files search that returns hits acquires a reader connection twice per call, in sequence (search, then snippet re-read).
- Latency conditions for live enablement: https://github.com/eshu-hq/eshu-api/issues/69#issuecomment-7406221563 (pool sizing: #720).
- Deferred: scoped-token, OIDC-bearer and browser-session resolution (excluded; those classes keep
  relaying); any live-environment proof, deployment or flag enablement; the primary re-census and
  replica routing; apilib extraction and any eshu-hq/eshu change.

## Refs

Epic `eshu-hq/eshu-api#69`; ops `#400`-`#406`; design ruling in the Status link. Follow-ups:
`eshu-hq/eshu#12041` (line-range panic), `eshu-hq/eshu#12043` (budget env), `eshu-hq/eshu-api#702`
(lane panic recovery), `eshu-hq/eshu-api#704` (sibling lanes skip the identity lookup). Format
precedent: `code-flow-census.md`. This record changes no behavior.
