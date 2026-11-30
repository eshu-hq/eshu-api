# Auth-G2 L2 preflight

`eshu-api-l2-preflight` checks a rendered manifest set before the auth-G2
L2 enablement flips `ESHU_API_AUTH_COMPUTE` on (gate B4,
`eshu-hq/eshu-api#525`, epic #69). It reads the environment of one core-api
container and one eshu-api container the way the kubelet would build it,
and answers the B4 matrix. The checks live in `internal/l2preflight`. The
binary links only the standard library.

It replaces nothing at boot. The eshu-api boot refusals still run. The
preflight covers what the boot cannot see: the core-api side, and a change
that sets the flag without its DSNs.

## Run it

Render the exact change, convert it to JSON, and name both workloads and
containers:

```bash
helm template ... \
  | kubectl apply --dry-run=client -o json -f - \
  | go run ./cmd/eshu-api-l2-preflight \
      -core Deployment/<core-api workload> -core-container <container> \
      -dest Deployment/<eshu-api workload> -dest-container <container>
```

`yq -o=json` works in place of `kubectl` (a stream of JSON documents).
`-f <file>` reads a file instead of stdin. `-core-namespace` and
`-dest-namespace` narrow a name that the render has in more than one
namespace. A Pod, a CronJob, and any kind with `spec.template` (Deployment,
StatefulSet, DaemonSet, Job, Rollout) resolve.

Exit status: `0` when every row passes, `1` on any `FAIL` or `UNKNOWN`,
`2` on a usage or input error.

## What it checks

| Check | Rule | Fails when |
| --- | --- | --- |
| `resource_uri` | `ESHU_AUTH_RESOURCE_URI` absent on both sides | either container defines it, even empty. The eshu-api boot refusal sees only its own environment, so a value on the core side alone means silent 401s on OIDC bearers. |
| `scoped_tokens_file` | `ESHU_SCOPED_TOKENS_FILE` parity | one side sets it and the other does not, the paths differ, or the secret, configMap or projected volume source behind the path differs (mount `subPath` and the path inside the mount included) |
| `api_key` | `ESHU_API_KEY` on dest | it is absent, an empty literal, or comes from anything other than a literal or a `secretKeyRef` |
| `flag_dsns` | a truthy flag (`1` or `true`, trimmed, any case) needs `ESHU_API_AUTH_READ_DSN`, `ESHU_API_AUTH_SESSION_DSN`, `ESHU_API_AUTH_AUDIT_DSN`, `ESHU_API_AUTH_ADMIN_READ_DSN` (auth-G3), `ESHU_API_AUTH_SESSION_WRITE_DSN` (auth-G4), `ESHU_API_AUTH_IDENTITY_LOGIN_DSN` (auth-G5a), `ESHU_API_AUTH_IDENTITY_WRITE_DSN` (auth-G5b), `ESHU_API_AUTH_ADMIN_WRITE_DSN` (auth-G6a), `ESHU_API_AUTH_PROVIDER_WRITE_DSN` (auth-G6b), `ESHU_API_AUTH_PROVIDER_READ_DSN` (auth-G6c) and `ESHU_API_AUTH_SAML_LOGIN_DSN` (auth-G7a) | the flag is on and a DSN is absent or an empty literal (the upgrade trap in [the G2 census](decisions/auth-g2-census.md#upgrade-trap), and the same trap for each later wave: [G3](decisions/auth-g3-census.md#upgrade-trap), [G4](decisions/auth-g4-census.md#upgrade-trap), [G5a](decisions/auth-g5a-census.md#upgrade-trap), [G5b](decisions/auth-g5b-census.md#upgrade-trap), [G6a](decisions/auth-g6a-census.md#upgrade-trap), [G6b](decisions/auth-g6b-census.md#upgrade-trap), [G6c](decisions/auth-g6c-census.md#upgrade-trap), [G7a](decisions/auth-g7a-census.md#upgrade-trap)). The tool checks presence only; it never reads a DSN, so the primary pin (`target_session_attrs=read-write`) the admin_read, session_write, identity_login, identity_write, admin_write, provider_write, provider_read and saml_login DSNs need is enforced by the boot's pool pin on connect, not here. |
| `local_auth` | `ESHU_LOCAL_AUTH` not on beside a G2 DSN | local auth is on and a session or audit DSN is set. The boot refuses this pair only with the flag on; the preflight refuses it either way. |
| `env_from` | every `envFrom` source resolves from the render | never fails: an unresolved source is always `UNKNOWN` |
| `egress_policy` | a set `ESHU_API_AUTH_PROVIDER_PROBE_DSN` (auth-G6d) or `ESHU_API_AUTH_OAUTH_LOGIN_DSN` (auth-G7b) needs a restrictive egress `NetworkPolicy` selecting the dest workload in its own namespace | no egress-governing policy selects the dest workload, or a selecting policy reaches a protected range (an empty rule, an empty `to`, or an `ipBlock` whose cidr-minus-except coverage overlaps a protected range). Policies are additive-allow, so one permissive policy fails even beside restrictive or undecided ones, and an undecided policy holds the row at `UNKNOWN` only when none is permissive |

`UNKNOWN` means the render cannot decide, and it never counts as a pass.
The causes:

- an `envFrom` `secretRef`, or a `configMapRef` whose ConfigMap is not in
  the render in the workload's namespace. Any variable it could set is
  `UNKNOWN` too, unless an `env` entry sets the variable (env wins) or the
  source's prefix cannot match the name.
- an optional `secretKeyRef`, or a `configMapKeyRef` (required or
  optional) whose ConfigMap is not in the render, or is in it twice in the
  namespace. A DSN set that way is `UNKNOWN`, never `PASS`: the tool has
  not seen the value. When the ConfigMap is in the render and
  lacks the key, the kubelet skips the entry. An earlier `env` entry or an
  `envFrom` source then sets the variable, as it would in the pod.
- a literal holding a `$(NAME)` reference. The kubelet expands it at start
  and the preflight does not. A flag, `ESHU_LOCAL_AUTH`, or a scoped-token
  path written that way is `UNKNOWN`. A DSN or key is set only when the
  text outside its references is not blank. `$$(NAME)` is an escape, not a
  reference.
- a flag value that comes from a secret.
- a scoped-token path behind a secret, a relative path, a path on the
  image filesystem or on an `emptyDir`, hostPath, claim or CSI volume, a
  `subPathExpr` mount, or two workloads in different namespaces.
- an egress verdict the render cannot decide: a `podSelector` with
  `matchExpressions`, pod labels the render does not carry, a malformed
  CIDR, or an unrecognized peer shape. The row is `UNKNOWN`, never `PASS`.

Resolve an `UNKNOWN` by changing the render so the preflight can see the
answer, or record why it holds in the L2 issue. Do not treat it as a pass.

An `ipBlock` reads restrictive only when its cidr-minus-except coverage
stays clear of every protected range: `10.0.0.0/8`, `172.16.0.0/12`,
`192.168.0.0/16`, `127.0.0.0/8`, `100.64.0.0/10` and `169.254.0.0/16`
(plus `fe80::/10`, `fc00::/7` and `::1/128` for v6 allows). Only
protected ranges the cidr overlaps need carving out: a `0.0.0.0/1` allow
carves the three protected ranges inside it, not the whole set. Breadth
alone never fails: a public range such as `8.0.0.0/8` reads restrictive.
A private pin such as `10.0.0.5/32` reads permissive: keep in-cluster
destinations behind pod or namespaceSelector peers. A cluster running pod
or service CIDRs outside this set must narrow the allow instead of relying
on the carve-out: the gate cannot see the cluster's live ranges.

## What the output carries

Each row holds the check, the variable name, the side (`core` or `dest`),
the source kind (`absent`, `literal`, `secretKeyRef`, `configMapKeyRef`,
`envFrom`, `fieldRef`, `resourceFieldRef`, `valueFrom`), the result, and a
reason from a fixed list. A row never carries a value, namespace, object
name, image or host. Errors follow the same rule: a workload that is not
found is reported without its name, and a JSON error gives only a byte
offset. `TestPreflightOutputCarriesNoValuesOrObjectNames` plants sentinel
strings in every field and checks that none reaches the report or an error.
You can paste the output into the L2 issue as it is.

## Sample run (synthetic fixture)

```text
CHECK               VARIABLE                          SIDE  SOURCE        RESULT   REASON
resource_uri        ESHU_AUTH_RESOURCE_URI            core  absent        PASS     absent
resource_uri        ESHU_AUTH_RESOURCE_URI            dest  envFrom       UNKNOWN  presence_unknown
scoped_tokens_file  ESHU_SCOPED_TOKENS_FILE           core  literal       PASS     same_path_same_source
scoped_tokens_file  ESHU_SCOPED_TOKENS_FILE           dest  literal       PASS     same_path_same_source
api_key             ESHU_API_KEY                      dest  secretKeyRef  PASS     secret
flag_dsns           ESHU_API_AUTH_COMPUTE             dest  literal       PASS     on
flag_dsns           ESHU_API_AUTH_READ_DSN            dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_SESSION_DSN         dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_AUDIT_DSN           dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_ADMIN_READ_DSN      dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_SESSION_WRITE_DSN   dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_IDENTITY_LOGIN_DSN  dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_IDENTITY_WRITE_DSN  dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_ADMIN_WRITE_DSN     dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_PROVIDER_WRITE_DSN  dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_PROVIDER_READ_DSN   dest  secretKeyRef  PASS     set
flag_dsns           ESHU_API_AUTH_SAML_LOGIN_DSN      dest  secretKeyRef  PASS     set
local_auth          ESHU_LOCAL_AUTH                   dest  envFrom       UNKNOWN  undecided
egress_policy       ESHU_API_AUTH_PROVIDER_PROBE_DSN  dest  envFrom       UNKNOWN  presence_unknown
egress_policy       ESHU_API_AUTH_OAUTH_LOGIN_DSN     dest  envFrom       UNKNOWN  presence_unknown
env_from            -                                 dest  envFrom       UNKNOWN  secret_ref
verdict: UNKNOWN
```

This dest container also loads an `envFrom` `secretRef`. The preflight
cannot rule out `ESHU_AUTH_RESOURCE_URI`, `ESHU_LOCAL_AUTH`, or either
outbound DSN coming from it, so the run exits `1`.

## What it does not cover

The preflight reads the render only. It does not check live traffic,
secret contents, or the running pods.

The SAML environment is outside its matrix (auth-G7a,
[census](decisions/auth-g7a-census.md#saml-environment)). Check these by
hand before a roll that sets `ESHU_API_AUTH_SAML_LOGIN_DSN`:

- The satellite must carry the same SAML environment as core:
  `ESHU_SAML_PROVIDERS_JSON` and every metadata variable it names. With it
  unset the SAML routes answer the library's own 503; with a different
  value the two binaries disagree on which providers exist, and the
  provider-config "managed by environment" answers diverge.
- Every wave's library wiring parses `ESHU_SAML_PROVIDERS_JSON`, so a
  malformed value refuses the whole flag-on boot, not only auth-G7a. Build
  the wiring from the rendered environment before the roll.
- Without the saml_login DSN a set SAML environment still refuses the
  flag-on boot, as before auth-G7a. Checks that need the live cluster
belong to `eshu-hq/eshu-api#528`: no OIDC bearer traffic on the three
routes, the audit-pool capacity against the live denial rate, and the
owner sign-off.
