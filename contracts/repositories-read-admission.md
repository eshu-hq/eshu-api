# RepositoriesReadAdmission v0 (core pin record)

Refs eshu-hq/eshu#9669. Repositories list/detail core pin, per
the arbiter ruling on eshu-hq/eshu-api#69 (repositories wave
L0). Minted core-side at `d4df251f8d` (merge of
`eshu-hq/eshu#11984`'s train; "repository-reads (11 list/detail
routes; story stays on its own pin)"); the satellite records
this pin here. A satellite PR consuming an unminted pin is
invalid. The mint-diff CONFIRM precedes satellite termination
of the D4 repository legs.

## Shape

Version: `RepositoryReadsReadAdmissionContractVersion = "v0"`
(go/internal/query/repository/reads_read_admission.go).

Ceiling 17 re-declared (never embedded) methods — the two
bounded graph traversals, the nine content reads, the catalog
reads, the freshness read, and the two list annotations —
sealed:

| # | Method | Mirrors | Serves (per pin closure) |
|---|---|---|---|
| 1 | `Run` | `querycontract.GraphQuery` | list count; context traversals; stats base-row fallback |
| 2 | `RunSingle` | `querycontract.GraphQuery` | list count single-row; stats repository base row |
| 3 | `GetFileContent` | `ContentStore` | content single-file hydration |
| 4 | `ListRepoFiles` | `ContentStore` | context file-count/lang window; tree fallback listing; branches one-file probe |
| 5 | `ListRepoFilesByLanguage` | `ContentStore` | tree language-filtered listing |
| 6 | `ListRepoFilesByPath` | `ContentStore` | tree directory listing |
| 7 | `RepoFilePathContext` | `ContentStore` | tree directory-exists + indexed-ref probe |
| 8 | `RepositoryCoverage` | `ContentStore` | coverage primary; stats null-count leg; branches fallback leg |
| 9 | `ResolveRepository` | `ContentStore` | stats selector fallback |
| 10 | `ReadRepositoriesByLanguage` | `ContentStore` | by-language page |
| 11 | `CountRepositoriesByLanguage` | `ContentStore` | by-language count |
| 12 | `RepositoryLanguageInventory` | `ContentStore` | language-inventory aggregates |
| 13 | `ListWorkloadIdentities` | catalog facet | catalog workload handles (serves `GET /api/v0/catalog` behind `ESHU_API_CATALOG_COMPUTE`, #198) |
| 14 | `ListServiceCatalogCorrelations` | `querycontract.ServiceCatalogCorrelationStore` | catalog service correlations (serves `GET /api/v0/catalog` behind `ESHU_API_CATALOG_COMPUTE`, #198) |
| 15 | `ReadRepositoryFreshness` | `FreshnessReader` | freshness composite read |
| 16 | `ReadPageSelectionsBySlug` | `PageSelectionReader` | list page selection annotation |
| 17 | `ReadPageRetirements` | `PageRetirementReader` | list page retirement annotation |

There is deliberately no constructor on this pin: the
repositories seam spans the graph reader, the content reader,
the freshness reader, the selection and retirement readers, and
the service-catalog correlation store, and minting one
constructor would pick a wiring the satellite never runs. The
satellite keeps building its backends the way `cmd/api` wiring
builds them today; the pin freezes only the read shape the
handlers may call through.

Enforcement (all in go/internal/query/repository, plus the
query-level mirror):

- `reads_read_admission_contract_test.go` — frozen method-set
  test plus version pin (`TestRepositoryReadsReadAdmissionContractIsVersioned`
  — exactly 17 methods), the satisfiability witness, the
  wire-shapes seal (`TestRepositoryReadsReadAdmissionWireShapesAreSealed`),
  the seeded re-signed rejection, and the widening-is-caught
  proof.
- `reads_read_admission_wire_shapes_test.go` — the pin-satisfying
  canned store proves a satellite can consume the pin using only
  the pin plus the querycontract, repository-contract,
  selection, and status shapes.
- `w5_repository_reads_read_admission_mirror.go` —
  compile-time proof that the production stores jointly serve
  the pin.

## Census (per route per method, per the pin closure)

In scope — the 10 D4 repositories GETs:

- `GET /api/v0/repositories`
- `GET /api/v0/repositories/by-language`
- `GET /api/v0/repositories/language-inventory`
- `GET /api/v0/repositories/{repo_id}/branches`
- `GET /api/v0/repositories/{repo_id}/content`
- `GET /api/v0/repositories/{repo_id}/context`
- `GET /api/v0/repositories/{repo_id}/coverage`
- `GET /api/v0/repositories/{repo_id}/freshness`
- `GET /api/v0/repositories/{repo_id}/stats`
- `GET /api/v0/repositories/{repo_id}/tree`

The graph pair serves the list count, context, and stats
legs; the nine content reads serve the file, listing,
aggregate, coverage, resolve, and path-context legs; the
catalog reads serve `GET /api/v0/catalog` behind its own
`ESHU_API_CATALOG_COMPUTE` flag (#198,
`docs/internal/decisions/catalog-census.md`); the
freshness read serves the freshness composite; the two list
annotations serve the list page. No other route may cite this
pin as coverage; citing Entity, CodeGraph, IaC, or
CoreReadContractsVersion here is void. The story route rides
the sibling story pin, never this one (see Explicitly OUT).

Wire framing (`eshu-hq/eshu-api#716`, post-P8): the serving record for
these routes lives in `contracts/repositories-termination.md` and
`contracts/repository-story-termination.md`. The invariant is the same:
since ADR-0002 Phase P8 (`#818`) there is no relay leg, so both flag
legs are single buffered writes with no flush (flag-off terminated
503 via `writeError` through `writeJSON`, flag-on local library lane).
The flag-off 503 carries `Content-Length` with no `Transfer-Encoding` for ordinary requests (it echoes the caller's `X-Correlation-ID`, so a very long one pushes it past the buffer into chunked); a flag-on answer carries `Content-Length` at or below 2048 bytes of body as written and `Transfer-Encoding: chunked` above 2048 bytes.

## Explicitly OUT (not widened by this pin)

- The repository story read (`GET
  /api/v0/repositories/{repo_id}/story`) rides the sibling
  `RepositoryStoryReadAdmission` pin in this package, never
  this one: minting a whole-Repositories story here would
  retroactively widen D4, which stays forbidden.
- The CI/CD run-correlation read rides the sibling CICD pin;
  the manifest-dependency section of the context response rides
  the ManifestDependencies pin; a nil store omits the section.
  Those families stand on their own re-declarations.
- `GetEntityContent`, the `Search*` family beyond
  `ReadRepositoriesByLanguage`/`CountRepositoriesByLanguage`,
  `ListRepoEntitiesByKeys`, `ListRepoEntitiesByIDs`,
  `ListRepoEntitiesByPaths`, `ListRepoK8sSelectCandidates`,
  `ListFrameworkRoutes`, `MatchRepositoriesByIDs`,
  `RepositoryFilesLastIndexedAt`,
  `SearchEntitiesByLanguageAndType`, `GetFileLines`: no D4
  repositories path calls them.
- The repositoryartifacts loader internals, the responder and
  writer seams, and the fixed failure messages are handler
  behavior, proven at byte-parity time and never frozen here.
- No suppression leg exists on these routes; the Decision 2
  suppression-state-filtering parity obligation stays on the
  supply-chain packet leg this pin does not touch.

## Satellite consumption

Depend on the shape, not a constructor: serve the repositories
reads through the existing graph reader, content reader,
freshness reader, selection and retirement readers, and
service-catalog correlation store, the same backends `cmd/api`
wiring builds today. A satellite PR consuming this pin for any
other backend pairing is invalid without arbiter review.
Rollback: revert this pin. The seam is unwired — no handler,
route, or caller depends on it yet — so rollback moves no
traffic and changes no data.
