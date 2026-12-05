# internal/searchread

`internal/searchread` owns the primary-pinned reader pool, 10-table least-privilege grant manifest (`Grants`), `pg_catalog` schema/privilege probe (`Probe`), and upstream digest pin for `POST /api/v0/search/semantic` (`eshu-hq/eshu-api#441`).

- Suggested role: `eshu_api_search_read`
- Pool label: `search_read`
- Environment variables: `ESHU_API_SEARCH_READ_DSN`, `ESHU_API_SEARCH_READ_MAX_CONNS` (`DefaultMaxConns = 2`, `MinMaxConns = 2`)
- Design record: [`docs/decisions/semantic-search-census.md`](../../docs/decisions/semantic-search-census.md)
- Contract: [`contracts/semantic-search-compute.md`](../../contracts/semantic-search-compute.md)
