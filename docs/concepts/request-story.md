# One request's story

Here's a single call from doorstep to answer. The drawn version is in
[Diagrams: what happens to one request](../diagrams/README.md).

## The trip

1. You send a request, say `GET /api/v1/repositories` with a Bearer
   token.
2. We tidy up the version: `/api/v1/*` is rewritten to `/api/v0/*`
   before dispatch.
3. We check your token when the route asks for one. Missing or wrong
   on a gated route? You get a local `401` and the trip ends.
4. When the route's local compute lane is configured, `eshu-api` runs it
   natively through its in-repo handler (`internal/query`) against
   PostgreSQL and/or Neo4j and returns the result.
5. If that compute lane is off or unconfigured, you get a local
   `503 backend_unavailable` (`details.reason = "unconfigured"`) with no
   `Retry-After` header; there is no core HTTP fallback.

Details worth knowing:

- Replies for `/api/v0/*` carry `Deprecation` and `Sunset` headers.
  Replies for `/api/v1/*` don't, because the deprecation headers are
  added before the rewrite runs.
- Tokens and session cookies are checked locally (shared key or
  `ESHU_API_UNIFIED_AUTH=1`); credentials never appear in logs or health
  output.
- `GET /api/v0/openapi.json` is served from compiled constants in this
  repo, needs no token, and works with zero external stores.

## What comes in

Three kinds of traffic arrive here:

- **Probes we answer ourselves:** `GET /health`, `GET /readyz`, and
  `GET /metrics`. No token, no store call unless `localReadyCheck` is
  wired under unified auth. `/health` reports `status`, `service`, and
  one version key per contract family. `/metrics` serves Prometheus text;
  [Telemetry](../reference/telemetry.md) lists every series.
- **Gated API calls under `/api/*`:** need a valid Bearer token (or
  verified scoped token / OIDC bearer / browser session when
  `ESHU_API_UNIFIED_AUTH=1`) and execute on their local compute lane, or
  fail closed `503 backend_unavailable` when unconfigured.
- **Public `/api/*` routes:** the first-run setup wizard, local login
  and invitation acceptance, OIDC, GitHub, and SAML sign-in, plus the
  docs pages and login-picker data. They register outside the auth gate
  and run locally when configured (or fail closed `503` unconfigured).
  [Reference: configuration](../reference/configuration.md) names
  each one.

## What goes out

Replies come from the local handlers and configured compute lanes:
probe JSON (`/health` and its `/healthz` alias, `/readyz`, `/metrics`), the compiled OpenAPI
document, the docs and redoc shells, wired compute-lane answers, that
`401`, or the fail-closed local `503`. Errors come back in the shape you
asked for: ask for `application/eshu.envelope+json` and you get the
envelope error section, otherwise the plain `error_code` shape. Either
way you get a correlation ID, and each dispatch writes one `api request`
JSON log line with the method, family, status, and that same ID.

One more thing, because it surprises people: if `ESHU_API_KEY` is
empty, the gated routes don't become open. They fail closed until you
set a key. The public routes above stay public either way — the full
story is in [Auth setup](../guides/auth-setup.md).
