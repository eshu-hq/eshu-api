# Terraformschema

## Purpose

`terraformschema` adapts `github.com/eshu-hq/eshu-sdk/terraformschema` for
`eshu-api` and owns the API-specific classification tables that map raw
Terraform resource types onto service family and broad infrastructure category
labels.

Provider schema bundles, gzip/JSON loading, metadata attribute merging, and
identity-key inference are owned by the shared SDK module. This package never
touches the graph, queue, or reducer directly.

## Flow

```mermaid
flowchart LR
  A["eshu-sdk/terraformschema"] --> B["LoadProviderSchema / EmbeddedSchemasFS"]
  B --> C["ProviderSchemaInfo"]
  C --> D["InferIdentityKeys"]
  C --> E["ClassifyResourceService"]
  E --> F["ClassifyResourceCategory"]
```

## Lifecycle / workflow

`LoadProviderSchema`, `InferIdentityKeys`, `DefaultSchemaDir`, and
`EmbeddedSchemasFS` delegate directly to
`github.com/eshu-hq/eshu-sdk/terraformschema`. Missing schema files or
documents with no provider schemas return `(nil, nil)`; malformed JSON or I/O
errors return a wrapped error.

`ClassifyResourceService` first checks exact resource classifications for
provider-specific resources whose suffix would collide with generic families
(for example `pagerduty_service`). Without an exact override, it strips the
provider prefix from a resource type (for example `aws_rds_cluster` to
`rds_cluster`) then performs a longest-prefix match in the `serviceCategories`
table in `categories.go`. `ClassifyResourceCategory` follows the same
exact-override then service-category lookup path to return the broad category
string (`compute`, `storage`, `data`, `networking`, `messaging`, `security`,
`cicd`, `monitoring`, `governance`, or `"infrastructure"` fallback).

`DefaultSchemaDir` resolves the SDK's packaged `schemas/` directory and honors
an explicit `ESHU_TERRAFORM_SCHEMA_DIR` override for focused tests.

## Exported surface

- `AttributeSchema` — alias for `eshu-sdk/terraformschema.AttributeSchema`
- `ProviderSchemaInfo` — alias for `eshu-sdk/terraformschema.ProviderSchemaInfo`
- `LoadProviderSchema(schemaPath string)` — delegates to SDK schema loader
- `InferIdentityKeys(attributes)` — delegates to SDK identity-key inference
- `DefaultSchemaDir` — delegates to SDK schema directory resolver
- `EmbeddedSchemasFS` — delegates to SDK embedded schema bundle
- `ClassifyResourceCategory(resourceType string)` — return the broad
  infrastructure category for a resource type (`schema.go`)
- `ClassifyResourceService(resourceType string)` — return the provider service
  family for a resource type using longest known category prefix (`schema.go`)

## Dependencies

- `github.com/eshu-hq/eshu-sdk/terraformschema` — embedded provider schema
  bundles, loader, and identity-key inference.
- Standard library: `io/fs`, `strings`.

## Telemetry

None. Schema classification is a pure in-memory lookup; callers own any
call-site instrumentation.

## Extension points

- **Add or update provider schemas** — publish updates in
  `github.com/eshu-hq/eshu-sdk/terraformschema` and bump the version in
  `go.mod`.
- **Add a new service category mapping** — add entries to `serviceCategories`
  in `categories.go`. Use the longest unambiguous prefix for the resource type
  service part. If a provider-specific resource would collide with a generic
  suffix such as `service`, add an exact entry to `resourceClassifications`
  instead. Run `go test./internal/terraformschema -count=1`.

## Gotchas / invariants

- `ClassifyResourceService` checks exact classifications before stripping the
  provider prefix. Resource types without an exact match and without an
  underscore return an empty service string, and `ClassifyResourceCategory`
  falls back to `"infrastructure"`.
- `EmbeddedSchemasFS` should be preferred over `DefaultSchemaDir` inside
  containerized binaries that do not carry the Go module cache on disk.
