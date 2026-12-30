# Reference: eshu-api

Exact values, no narrative. If you want the why, start in
[Concepts](../concepts/README.md); come here for the what.

| Page | Covers |
| --- | --- |
| [Configuration](configuration.md) | Every flag and env var, the API key, and which routes need a token |
| [Postgres roles](postgres-roles.md) | The three cohesive roles (plus optional audit role), connection budget, and the exact `GRANT` SQL to provision them |
| [Telemetry](telemetry.md) | Probe endpoints (`/health`, `/healthz`, `/readyz`, `/metrics`), hand-rolled and OTEL tail metrics, cohesive Postgres pools, canonical JSON logs, W3C trace propagation, auth lane budgets, and shutdown drain logs |
| [Core read contracts](../../contracts/core-read-contracts.md) | The versioned read contracts dispatch relies on |

Route classification source of truth: the registration comments in
`api/router.go` and `api/router_auth.go`, summarised in [Configuration](configuration.md).
