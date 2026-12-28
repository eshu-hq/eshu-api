# Packaged Terraform Provider Schemas

Provider schema bundles are no longer committed in this directory. They are
owned and shipped by [`github.com/eshu-hq/eshu-sdk/terraformschema`](https://github.com/eshu-hq/eshu-sdk/tree/main/terraformschema)
and pinned via `go.mod`.

## How it is loaded

- `terraformschema.DefaultSchemaDir()` resolves to the SDK module's packaged
  `schemas/` directory by default (or honors `ESHU_TERRAFORM_SCHEMA_DIR`).
- `terraformschema.EmbeddedSchemasFS()` exposes the embedded SDK bundle
  directly.
- `LoadProviderSchema` accepts both `.json` and `.json.gz`.

## Updating bundles

Bump `github.com/eshu-hq/eshu-sdk/terraformschema` in `go.mod` and update the
pinned entry list in `../paths_test.go`. Verify with:

```bash
go test ./internal/terraformschema/... -count=1
```
