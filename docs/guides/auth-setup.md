# Set up auth for eshu-api

One shared key guards most of `/api/*`. This guide sets it up and
explains the routes that stay public on purpose. For the exact,
route-by-route classification, use
[Reference: configuration](../reference/configuration.md) — that's the
page that names every public `/api/*` route.

## Step 1: give the service a key

The key travels by env only. There's no flag for it, and that's on
purpose: flags show up in process listings, env values don't.

```bash
ESHU_API_KEY='change-me' /tmp/eshu-api --addr :8080
```

## Step 2: send the key with each call

```bash
curl -s -H 'Authorization: Bearer change-me' \
  http://localhost:8080/api/v0/capabilities | head -c 200
```

Your token never shows up in logs or probe output. With
`ESHU_API_UNIFIED_AUTH=1` and the cohesive auth pools configured
(`ESHU_API_READ_DSN` and `ESHU_API_AUTH_WRITE_DSN`), `eshu-api` also
verifies scoped tokens, OIDC bearers, and browser session cookies
locally.

## Step 3: know what "no key" means

If you leave `ESHU_API_KEY` unset, the service still starts, but every
gated `/api/*` call gets a `401`. Empty means fail closed, never fail
open. So if everything under `/api/*` says `401`, check the env first.
Nine times out of ten that's it.

## The routes that stay public (and why)

Most `/api/*` routes need a valid Bearer token. A short list runs
outside the auth gate because it has to happen *before* a caller can
have a credential: the first-run setup wizard, local login and
invitation acceptance, OIDC, GitHub, and SAML sign-in, plus the docs
pages and the data behind the login picker.

Public here means "no shared-key or bearer check at the outer HTTP
gate", not "no checks at all". When auth compute is wired, those handlers
still validate every trust boundary locally; when unconfigured they fail
closed with `503 backend_unavailable`. The authoritative list — all
twenty routes, with method and trailing-slash behaviour — lives in
[Reference: configuration](../reference/configuration.md). If you're
auditing the surface, read the registration comments in `api/router.go` and
`api/router_auth.go` alongside it. They're the source of truth.

Everything else under `/api/*` sits behind the gate.

## Probes

Outside `/api/*`, `GET /health`, `GET /readyz`, and `GET /metrics` are
public and answered locally. They never disclose any key or DSN.

Stuck on a `401` that shouldn't be one? See
[Troubleshoot](troubleshoot.md).
