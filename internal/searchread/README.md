# internal/searchread

`internal/searchread` owns the primary-pinned reader pool, 10-table least-privilege grant manifest (`Grants`), `pg_catalog` schema/privilege probe (`Probe`), and upstream digest pin for `POST /api/v0/search/semantic` (`eshu-hq/eshu-api#441`).

- Suggested role: `eshu_api_search_read`
- Pool label: `search_read`
- Environment variables: `ESHU_API_SEARCH_READ_DSN`, `ESHU_API_SEARCH_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`)
- Design record: [`docs/internal/decisions/semantic-search-census.md`](../../docs/internal/decisions/semantic-search-census.md)
- Contract: [`contracts/semantic-search-compute.md`](../../contracts/semantic-search-compute.md)
- Excess privilege (`eshu-hq/eshu-api#709`): `Probe` also files incompatible naming `excess ...` for census-table INSERT/UPDATE/DELETE/TRUNCATE/MAINTAIN (table-level; INSERT and UPDATE also by column), census-table owner membership, schema CREATE, elevated role attributes, and membership in `pg_write_all_data`, `pg_read_all_data`, `pg_write_server_files`, or `pg_execute_server_program`, judged held directly or through any role the session role is a member of, inherited or not; SELECT beyond the census stays unjudged.
