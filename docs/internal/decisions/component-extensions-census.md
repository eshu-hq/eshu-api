# Component-extensions read census (epic #69, P0)

P0 record and binding `arbiter-eshu` rulings for
`GET /api/v0/component-extensions` (`eshu-hq/eshu-api#210`) and
`GET /api/v0/component-extensions/{component_id}/diagnostics`
(`eshu-hq/eshu-api#211`), taken against `eshu-api` `HEAD` `bb1affed`. At
that pin both routes forward to the core origin via `compextWave`
(`api/compext_wave.go:100-103`, `Family: "other"`, `Serve: compextServeGated`)
behind `compextReadGate` (`api/compext_terminate.go:117-144`).

Pins (`go.mod`): `github.com/eshu-hq/eshu/go/coreserve` `v0.9.0`,
`github.com/eshu-hq/eshu/go` `v0.0.0-20261205165236-2a7f38a1b7d7`.
Upstream paths below (`pin:`) are under that module unless noted otherwise.

## 1. Classification

Pure read-only local filesystem registry readback (no database or graph store).
Zero PostgreSQL handles, zero Neo4j handles, zero network calls, zero writes,
zero audit appends, zero work-item claims, and zero `poolbudget` impact.

| Issue | Route | Capability | Handler (`pin:`) | Data source (`pin:`) | PG / Graph / Network |
|---|---|---|---|---|---|
| `#210` | `GET /api/v0/component-extensions` | `component_extensions.inventory` | `internal/query/component_extensions.go:156` (`listComponentExtensions`) | `component.NewRegistry(h.ComponentHome).Readback(h.Policy)` reading `<ComponentHome>/registry.json` and `<ComponentHome>/packages/<id>/<version>/manifest.yaml` | 0 PG / 0 Graph / 0 Network |
| `#211` | `GET /api/v0/component-extensions/{component_id}/diagnostics` | `component_extensions.diagnostics` | `internal/query/component_extensions.go:185` (`getComponentExtensionDiagnostics`) | Same `Readback(h.Policy)` filtered by exact `candidate.ID == componentID` | 0 PG / 0 Graph / 0 Network |

Router wiring (`pin: internal/query/serve_router.go:435-439`):

```go
router.ComponentExtensions = &ComponentExtensionsHandler{
    ComponentHome: deps.ComponentHome,
    Policy:        deps.ComponentPolicy,
    Profile:       profile,
}
```

## 2. Upstream `ComponentHome` and `ComponentPolicy` verification

Directly verified in `pin: cmd/core-api/main.go:255,312-313` and
`pin: cmd/core-api/main_wiring.go:28-51`:

1. **`ComponentHome`:** `strings.TrimSpace(getenv("ESHU_COMPONENT_HOME"))`.
   Neither `cmd/core-api` nor `cmd/eshu-local-api` falls back to
   `ESHU_HOME/components`; when `ESHU_COMPONENT_HOME` is unset, `ComponentHome`
   is `""` and both routes answer `503 component_registry_unavailable`.
2. **`ComponentPolicy` (`componentPolicyFromCoreEnv` in `pin: cmd/core-api/main_wiring.go:28-51`):**
   Reads exactly 10 env vars (`ESHU_COMPONENT_TRUST_MODE`,
   `ESHU_COMPONENT_ALLOW_IDS`, `ESHU_COMPONENT_ALLOW_PUBLISHERS`,
   `ESHU_COMPONENT_REVOKE_IDS`, `ESHU_COMPONENT_REVOKE_PUBLISHERS`,
   `ESHU_COMPONENT_CORE_VERSION`,
   `ESHU_COMPONENT_PROVENANCE_CERTIFICATE_IDENTITY`,
   `ESHU_COMPONENT_PROVENANCE_OIDC_ISSUER`,
   `ESHU_COMPONENT_PROVENANCE_PREDICATE_TYPE`,
   `ESHU_COMPONENT_COSIGN_BINARY`). When all 10 are blank/unset,
   `componentPolicyFromCoreEnv` returns the **exact zero value**
   `component.Policy{}` (confirmed directly in `main_wiring.go:28-41`;
   there is NO non-zero default such as `"disabled"` on `cmd/core-api`).
3. **`coreserve v0.9.0` surface & `ops-qa` parity:**
   `CoreServeDeps.ComponentPolicy` has unexported type `component.Policy`
   (`coreserve@v0.9.0/doc.go:333-336`), so `eshu-api` leaves `ComponentPolicy`
   zero. On `ops-qa`, neither `eshu-core` nor `eshu-extracted-api` sets any
   `ESHU_COMPONENT_*` env var (only `ESHU_HOME=/tmp/.eshu`, `HOME=/tmp`,
   `readOnlyRootFilesystem: true`, `/tmp` `emptyDir`), giving **100%
   byte-for-byte parity** with `eshu-core` (both answer `503
   component_registry_unavailable` when `ESHU_COMPONENT_HOME` is unset, and
   identical `200`/`404` readback when `ESHU_COMPONENT_HOME` is set with no
   policy env vars).

## 3. Binding `arbiter-eshu` rulings

1. **Wire `ESHU_COMPONENT_HOME`:** In `cmd/eshu-api/component_extensions_boot.go`,
   pass `ComponentHome: strings.TrimSpace(getenv("ESHU_COMPONENT_HOME"))` into
   `coreserve.CoreServeDeps`, superseding the relay-era note in
   `contracts/component-extension-termination.md:37-39` for local compute
   (`ESHU_API_COMPONENT_EXTENSIONS_COMPUTE=1`). Keep `api/compext_wave.go` and
   `api/compext_terminate.go` completely free of `ESHU_COMPONENT_HOME` and
   other forbidden tokens so `TestCompextTerm_LaneFileHygiene`
   (`api/compext_hygiene_test.go:26-64`) stays green.
2. **Fail-closed boot guard for the 10 `ESHU_COMPONENT_*` policy env vars:**
   Proceed at `coreserve v0.9.0` with zero `ComponentPolicy{}` AND refuse
   boot (return an error) whenever `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE=1`
   and any of the 10 policy/provenance env vars above is non-empty after
   `strings.TrimSpace`. Because `componentPolicyFromCoreEnv` (`main_wiring.go:28-41`)
   was directly verified to return exact zero `component.Policy{}` when all 10
   vars are blank, non-empty `ESHU_COMPONENT_HOME` with all 10 policy vars
   blank preserves exact `core-api` parity and is admitted.
3. **`ESHU_QUERY_PROFILE` & mux deps:** Enforce `ESHU_QUERY_PROFILE` (`""` or
   `"production"`), `DB: nil`, `Graph: nil`, `Getenv: func(string) string { return "" }`,
   `ScopedTokenResolver: nil`, `GovernanceAudit: nil`,
   `Governance: coreserve.GovernanceStatusConfigFromEnv(getenv, apiKey != "")`.

## 4. Wire shapes, auth matrix, and routing seam

- **Flag:** `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE` (default OFF).
- **Routing seam (required Wave 1A/2A change):** Update `api/compext_wave.go:119`
  (currently wrapping `s.serveCompextTerminated`) to dispatch through the new
  `s.compextWaveTerminal(entry)` seam in `api/wave_compute_terminal.go`, which
  routes both frozen `compextWave` paths to `s.serveCompextRouted` in new
  `api/component_extensions_compute.go` (OFF -> `serveCompextTerminated`,
  ON -> `serveCompextLocal`, textually separate for `api/zerocore_census_test.go`).
- **Auth matrix (`compextReadGate`):** Shared-key Bearer -> local compute (ON)
  / native forward (OFF); non-key Bearer or session cookie -> explicit relay
  (`viaRelay`); keyless/junk cookie/empty `apiKey` -> local `401` (zero core contact).
- **Status codes:**
  - `400`: invalid `limit` (outside `1..500`) on `#210`, blank `component_id` on `#211`.
  - `404`: unknown `component_id` on `#211`; trailing-slash or extra segments -> `404 page not found`.
  - `503` (no `Retry-After`): `ComponentHome == ""` or unreadable/corrupt `registry.json` (`component_registry_unavailable`); or dest unconfigured (`s.core == nil` / `library == nil`).
  - `503` (`Retry-After: 1`): `30s` request budget expiry with nothing written.
- **Rollback:** Unset `ESHU_API_COMPONENT_EXTENSIONS_COMPUTE`. Zero DB/poolbudget teardown.
