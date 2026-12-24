# `internal/query`

Root HTTP read surface and read models for `eshu-api` (`package query`).

## Responsibilities

- Assembles `APIRouter` (`BuildCoreRouter`, `NewCoreServeMux`, `MountCoreMux`, `WrapCoreAuth`) over local `internal/pgstore/*`, `internal/graphread`, `internal/authhttp`, and `internal/query/*` subpackages.
- Serves the canonical OpenAPI spec directly from `github.com/eshu-hq/eshu-api/openapi`.
- Provides `ContentReader` (`NewContentReaderWithReadStore`, `NewCodeContentReader`), `Neo4jReader`, and lazy `CodeGraph` (`OpenCodeGraph`) delegating Neo4j driver ownership to `internal/graphread`.
- Provides standalone route mount helpers (`MountServiceIntelligenceReport`, `NewCodeHybridRankerFromEnv`, `NewCodeContentRelationshipBuilder`) for `cmd/eshu-api/` and `api/`.
