# Reference: eshu-api

Exact values, no narrative. If you want the why, start in
[Concepts](../concepts/README.md); come here for the what.

| Page | Covers |
| --- | --- |
| [Configuration](configuration.md) | Every flag and env var, the API key, and which routes need a token |
| [Postgres roles](postgres-roles.md) | The three cohesive roles (plus optional audit role), connection budget, and the exact `GRANT` SQL to provision them |
| [Telemetry](telemetry.md) | Probe endpoints (`/health`, `/healthz`, `/readyz`, `/metrics`), canonical JSON log fields, W3C trace propagation and `otelhttp` server spans, and the flag-conditional OTEL tail, linking the detailed signal pages ([Destination telemetry](../telemetry.md), [OTEL tail, pools, and traces](../telemetry-otel-tail.md), [Auth compute lanes and budgets](../telemetry-auth-lanes.md), and [Structured logs and store spans](../telemetry-logs.md)) |
| [Core read contracts](../../contracts/core-read-contracts.md) | The versioned read contracts dispatch relies on |

Route classification source of truth: the registration comments in
`api/router.go` and `api/router_auth.go`, summarised in [Configuration](configuration.md).
