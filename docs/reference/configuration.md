# Reference: configuring eshu-api

There's not much to set, and that's intentional. Two flags, two env
vars, and you're done. The one you'll trip over if you forget it is
`--core-base-url`: without it the process refuses to start. For a
walkthrough, see [Auth setup](../guides/auth-setup.md) and
[Getting started](../getting-started/README.md).

| Setting | Required | Default | What it does |
| --- | --- | --- | --- |
| `--addr` | No | `:8080` | Address and port to listen on |
| `--core-base-url` | Yes | none | Core read-API origin, for example `https://core:8443` |
| `ESHU_API_KEY` (env) | Yes, in practice | empty | Shared Bearer token checked on gated `/api/*` routes |
| `ESHU_API_ADMIN_READ_DSN` (env) | No | empty | Reader-role PG DSN for the work-items, dead-letters, decisions, input-invalid-facts, poisoned-links, and replay-events query lanes (one pool serves all seven); unset keeps the unconfigured lane (local 503, never a forward), set-but-bad refuses the boot |
| `ESHU_API_ADMIN_READ_MAX_CONNS` (env) | No | `5` | Per-replica reader-pool ceiling; must stay inside the census reader budget |
| `ESHU_API_GRAPH_READ_URI` (env) | No | empty | Reserved, not yet wired (R2a, `eshu-hq/eshu-api#169`): Bolt URI for the read-only graph adapter in `internal/graphread`. No route reads it yet; setting it changes nothing at runtime. Credentials must not be embedded in the URI |
| `ESHU_API_GRAPH_READ_USERNAME` (env) | No | empty | Reserved, not yet wired (R2a): graph user for the adapter above. On Neo4j Enterprise or Aura, provision it with a read-only role: that role is the security boundary. Community Edition has no roles, so any user can write |
| `ESHU_API_GRAPH_READ_PASSWORD` (env) | No | empty | Reserved, not yet wired (R2a): password for that user; env only, never printed in an error, span, or `fmt` rendering |
| `ESHU_API_GRAPH_READ_DATABASE` (env) | No | empty | Reserved, not yet wired (R2a): the database every session is pinned to. Required once the URI is set; `system` is refused |
| `ESHU_API_GRAPH_READ_MAX_CONNS` (env) | No | `4` | Reserved, not yet wired (R2a): pool size and the in-flight statement cap together; may only lower the default (budget `4 x (1 replica + 1 surge) = 8`) |
| `ESHU_API_V0_SUNSET_DATE` (env) | No | `Thu, 01 Jul 2027 00:00:00 GMT` | Date sent in the `Sunset` header on `/api/v0/*` replies |

A quick example:

```bash
ESHU_API_KEY='change-me' /tmp/eshu-api \
  --addr :8080 \
  --core-base-url http://localhost:8443
```

`ESHU_API_V0_SUNSET_DATE` has to be an RFC 1123 date. If it doesn't
parse, we quietly fall back to the default above rather than failing
the boot over a header.

## About the API key

The key travels by env only. There's no flag for it, and that's on
purpose: flags show up in process listings, env values don't. Callers
send the same value back as `Authorization: Bearer <key>`.

If you leave `ESHU_API_KEY` unset, the service still starts, but every
gated `/api/*` call gets a `401`. Empty means fail closed, never fail
open.

## Which routes need a token, and which don't

Here's the part people get wrong, so let's be precise. This page is
the home of the public-route carve-outs — other pages summarise and
link here.

Most `/api/*` routes need a valid Bearer token, and a missing or wrong
token gets a `401`. But not all of them do. Twenty `/api/*` routes
register outside the auth gate in `api/router.go` and
`api/router_auth.go`, because they run
before a caller can have a credential: first-run setup, signing in,
and the pages that help you sign in. They are:

- Setup wizard (4): `GET /api/v0/auth/setup-state`,
  `POST /api/v0/auth/setup/claim`, `POST /api/v0/auth/setup/admin`,
  `POST /api/v0/auth/setup/mfa`
- Local session, pre-auth (4): `POST /api/v0/auth/local/login`,
  `POST /api/v0/auth/local/invitations/accept`,
  `POST /api/v0/auth/local/break-glass/session`,
  `POST /api/v0/auth/local/password/rotate`
- OIDC sign-in (2): `GET /api/v0/auth/oidc/login`,
  `GET /api/v0/auth/oidc/callback`
- GitHub sign-in (2): `GET /api/v0/auth/github/login`,
  `GET /api/v0/auth/github/callback`
- SAML sign-in (3):
  `GET /api/v0/auth/saml/providers/{provider_id}/metadata`,
  `GET /api/v0/auth/saml/providers/{provider_id}/login`,
  `POST /api/v0/auth/saml/providers/{provider_id}/acs`
- Docs and login picker (4): `GET /api/v0/docs`, `GET /api/v0/redoc`,
  `GET /api/v0/auth/providers`, `GET /api/v0/auth/sign-in-policy`
- Spec (1): `GET /api/v0/openapi.json` (exact path only — the
  trailing-slash twin stays on the gated relay, like the login-picker
  twins)

Public here means "no shared-key check at this layer", not "no checks
at all". Credential bodies and query values cross to the core as
opaque bytes, the shared key is never injected on these routes, and
the core still decides who gets in (including sealing setup with a
`410` once an identity exists). Method matters too: a non-GET spelling
of a public GET keeps the usual `401`, and trailing-slash spellings
mostly stay on the gated relay. If you're auditing the surface, read
the registration comments in `api/router.go` and `api/router_auth.go`
alongside this list.
They're the source of truth.

Everything else under `/api/*` sits behind the gate. Like the core,
we serve `GET /api/v0/openapi.json` publicly (exact path only), so it
is listed above instead of here.

Outside `/api/*`, `GET /health`, `GET /readyz`, and `GET /metrics` are
public and answered locally. They never disclose the key. `/health`
does disclose the configured core origin, so keep that in mind if you
expose probes more widely than your cluster.

`GET /health` always answers `200`: it reports what this process
thinks, not whether the core is reachable. `GET /readyz` is the
readiness gate: it dials the configured core origin (TCP connect,
2 s bound, no TLS, no credential, no core route) and answers `200`
with `{"service":"eshu-api","probe":"readyz","status":"ok"}` only when
the connection opens. With no origin configured, or when the dial
fails, it answers `503` with `status "unavailable"` and the closed
failure reason in `details.reason` (`unconfigured`,
`connection_refused`, `timeout`, `other` — the same vocabulary the
relay lane reports). Every verdict also files
`eshu_api_readiness_total{result,reason}`, so a failing probe is
visible on `/metrics` without reading the probe body. Point the
Kubernetes readiness probe at `/readyz`, never `/health`.

## Server timeouts

The production server bounds every connection, so no slow client can
hold a worker indefinitely:

| Bound | Value | Why |
| --- | --- | --- |
| `ReadHeaderTimeout` | 5 s | First bound a slow client meets |
| `ReadTimeout` | 10 s | Bounds the full request read, body included |
| `WriteTimeout` | 45 s | Clears the 30 s relay bound with room for the body copy, so it never cuts a relay that is still within its own budget |
| `IdleTimeout` | 60 s | Recycles idle keep-alive connections |

Foreign credential classes (a scoped token, an OIDC bearer, a session
cookie) get a middle path on several native read lanes: instead of
being judged here, they're relayed so the core can judge them, while
credential-less callers still get the standing `401`. You don't need to
configure any of that. It follows from the credential you present.

## Reserved: graph-read adapter (R2a)

The `ESHU_API_GRAPH_READ_*` variables above belong to the read-only Neo4j
adapter in `internal/graphread`, landed for `eshu-hq/eshu-api#169` ahead
of any route that uses it. Nothing in `cmd/eshu-api` constructs it, so no
route changed and the variables have no effect yet. The rules the
adapter's loader already enforces, so the later wiring cannot loosen them:

- The lane reads only these five names. The legacy `NEO4J_*` variables and
  `ESHU_GRAPH_BACKEND` never count as consent to enable it.
- When the URI is set, the graph backend (passed to the loader, not read
  from the environment inside it) must be `neo4j`, or the loader refuses.
- Setting any of the five without the URI is refused, not ignored.
- On Neo4j Enterprise or Aura, a read-only role provisioned for the
  username is the security boundary. Neo4j Community Edition has no roles
  (`CREATE ROLE` is rejected), so any credential can write there. The
  adapter opens every session in read mode, accepts only the one
  allowlisted delta-union statement, and confines the driver import to one
  file by CI guard, but read mode alone is not a guarantee that a write is
  rejected, and these in-process controls do not contain a compromised
  pod. No route may use the adapter until the owner sign-off on
  `eshu-hq/eshu-api#169` is recorded.
