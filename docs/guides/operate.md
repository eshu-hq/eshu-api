# Operate eshu-api

Two ways to run this: the container image, or the binary on its own.
Releases publish `ghcr.io/eshu-hq/eshu-api`. The `Dockerfile` compiles
with Go 1.26.11 and drops the binary onto a distroless base with no
shell, exposes port `8080`, and starts `/eshu-api`.

## Step 1: run it

Image:

```bash
docker build -t eshu-api:dev .
docker run --rm -p 8080:8080 -e ESHU_API_KEY='change-me' \
  eshu-api:dev --core-base-url http://host.docker.internal:8443
```

Binary: build `./cmd/eshu-api`, set `ESHU_API_KEY`, pass
`--core-base-url` — the exact steps are in
[Getting started](../getting-started/README.md). If you want the full
stack (core plus every service), don't assemble it by hand. Use
[eshu-deploy](https://github.com/eshu-hq/eshu-deploy). This repo alone
doesn't deploy the core.

## Step 2: check it's healthy

All three probes are public, so you can curl them without a token:

- `GET /health` returns `200` with the service name, one version key
  per contract family, and the core origin you configured. Good for
  "is the process up, and what does it think it's talking to?"
- `GET /readyz` returns `200` with
  `{"service":"eshu-api","probe":"readyz","status":"ok"}` when the
  relay can reach its core origin, and `503` with `status
  "unavailable"` plus a closed `details.reason` when it cannot (no
  origin configured, or the core unreachable). This is the gate to
  point the Kubernetes readiness probe at — not `/health`, which
  stays `200` either way. Each verdict also files
  `eshu_api_readiness_total{result,reason}` on `/metrics`.
- `GET /metrics` returns Prometheus text with per-family request and
  dispatch counts. [Telemetry](../telemetry.md) explains each series
  and how to split "core is slow" from "we are slow".

## Step 3: read the logs

Logs are JSON lines on stdout. Each dispatch logs one `api request`
line with the method, family, status, and a correlation ID. At
startup, look for the `eshu-api serving` line with the contract
versions and listen address. If boot fails, the process exits with
code `1` and logs `eshu-api exited` with the error.

## Shutdown and drain

The binary drains on the first SIGTERM or SIGINT, in four bounded
phases:

1. `/readyz` turns `503` with reason `draining` at once, and the
   process keeps serving every request for
   `ESHU_API_DRAIN_READINESS_DELAY` (default `5s`). Kubernetes removes
   the pod from its endpoints at the same time it sends SIGTERM, so
   proxies can still route here for a moment. `/health` stays `200`.
2. The listener closes and in-flight requests get
   `ESHU_API_DRAIN_BUDGET` (default `60s`, floor `57s`) to finish.
   A clean drain logs `eshu-api drain complete` and exits `0`.
3. When the budget runs out, or a second signal arrives, every
   request still running has its context cancelled and its connection
   closed; handlers get 5 s to return. The process logs
   `eshu-api drain forced` with the counts and exits `1`.
4. With `ESHU_API_AUTH_COMPUTE` on, the OTEL providers flush first,
   within 2 s. Then every opened backing pool (graph reader,
   delta-union reader, collector-failure reader, admin mutation
   writers, auth reader, admin reader, auth library pools) closes,
   all within 5 s in total.

The worst case with the defaults is 5 s readiness delay + 60 s budget
+ 5 s forced settle + 5 s pool close = 75 s. Set the pod's
`terminationGracePeriodSeconds` to at least `preStop` sleep + readiness
delay + budget + 10 s + 15 s margin, which is `90` with the defaults
(75 s worst case plus 15 s for signal delivery and process exit). The
Kubernetes default of 30 s kills the pod mid-drain.

The [eshu-deploy](https://github.com/eshu-hq/eshu-deploy) chart sets
this up from chart `0.0.3-pre-release-38`
([eshu-hq/eshu-deploy#60](https://github.com/eshu-hq/eshu-deploy/pull/60),
which resolved eshu-hq/eshu-deploy#58), when `extractedApi.enabled` is
true:

- `extractedApi.drain.readinessDelaySeconds` (default `5`) and
  `extractedApi.drain.budgetSeconds` (default `60`) render the two
  variables. Setting either variable through `env`,
  `extractedApi.env`, or `extractedApi.extraEnv` fails the render.
- The grace period is derived as readiness delay + budget + 25, which
  is `90` with the defaults.
  `extractedApi.terminationGracePeriodSeconds` overrides it, and a
  value below the derived one fails the render.
- A PodDisruptionBudget with `maxUnavailable: 1`
  (`extractedApi.podDisruptionBudget.maxUnavailable`).

The chart adds no `preStop` sleep: the readiness delay covers that
window. In a manifest of your own with a native `preStop` sleep, set
the readiness delay to `0s` and add the sleep to the grace period
instead. The image is distroless, so an exec `preStop` that runs
`sleep` is not available.

The drain needs an image built after eshu-hq/eshu-api#507. Every tag
up to `v0.6.0` predates it: those images do not drain and ignore both
variables. At chart `0.0.3-pre-release-38` the default
`extractedApi.image.tag` is `0.2.0`, one of them.

Every SIGTERM or SIGINT now waits at least the readiness delay before
the process exits, even when no request is in flight: an idle pod
takes 5 s to stop with the defaults, where it used to exit at once. A
second Ctrl-C during a local run skips the rest of the drain and exits
`1`; `ESHU_API_DRAIN_READINESS_DELAY=0s` removes the wait.

The boot refuses a readiness delay above `60s` or a budget above `10m`,
and names the variable. Both ceilings catch unit slips (`60m` for
`60s`), not tuning: a value above them holds a terminating pod well
past any sensible grace period.

Drain does not cover an OOM kill, node loss, or SIGKILL: those still
end the process without it.

## Releases

Pushes to `main` and `v*` tags publish the image for
`linux/amd64,linux/arm64` with SLSA provenance and an SPDX SBOM, and
Trivy blocks the release on any `HIGH` or `CRITICAL` CVE. A tag also
cuts a GitHub Release carrying the SBOM. [Release](../release.md) has
the tag rules and the digest checks to run before you deploy anything.
Nothing in this repo deploys for you.

Something not starting, or answering `401`/`503`? Head to
[Troubleshoot](troubleshoot.md).
