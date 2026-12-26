# Diagrams: eshu-api

Every diagram for this repo lives on this page, each with a caption and
a text version so the story survives even where Mermaid doesn't render.
Other pages link here instead of carrying their own copies. The repo
[README](../../README.md) keeps the first one as its single picture.

## Where eshu-api sits

*You, `eshu-api`, and the backing Postgres and Neo4j stores.*

```mermaid
flowchart LR
    U[Browser, CLI, or your app] -->|HTTP| A[eshu-api<br/>routing, auth, native compute]
    A -->|least-privilege reads/writes| G[(Graph)]
    A -->|least-privilege pools| D[(Postgres)]
```

Text version: a caller (browser, CLI, or your app) sends HTTP to
`eshu-api`. `eshu-api` authenticates callers locally and executes the
configured native compute lanes against Postgres and Neo4j (zero
dependency on `github.com/eshu-hq/eshu/go` and zero core HTTP relay).

See also: [Boundaries](../concepts/boundaries.md) and
[Architecture](../architecture/README.md).

## What happens to one request

*Version tidy-up, token check, then local compute.*

```mermaid
sequenceDiagram
    participant U as You
    participant A as eshu-api
    participant S as Backing stores
    U->>A: GET /api/v1/repositories with Bearer token
    A->>A: rewrite /api/v1/ to /api/v0/, check token
    alt token missing or wrong, and route is gated
        A-->>U: 401
    else compute lane configured
        A->>S: bounded store query
        S-->>A: rows / graph facts
        A-->>U: versioned reply
    else compute lane off or unconfigured
        A-->>U: 503 backend_unavailable (reason: unconfigured)
    end
```

Text version:

1. You call `GET /api/v1/repositories` with a Bearer token.
2. We rewrite `/api/v1/` to `/api/v0/` and check the token when the
   route asks for one.
3. Missing or wrong token on a gated route: you get a local `401`.
4. Allowed through with the local compute lane configured: `eshu-api`
   executes the lane locally and returns the versioned response.
5. If that compute lane is off or unconfigured, you instead get a local
   `503 backend_unavailable` (`details.reason = "unconfigured"`) with no
   `Retry-After` header.

See also: [Request story](../concepts/request-story.md).
