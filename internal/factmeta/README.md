# internal/factmeta

Read-only fact metadata helpers complementing `github.com/eshu-hq/eshu-sdk/factschema v0.1.0`:

- `DomainFamilyForFactKind` and `AllFactKindDomainFamilies` — partition routing map.
- `FactKindRegistry` and `FactKindRegistryEntryFor` — generated fact-kind metadata snapshot.
- `SchemaVersion`, `SupportedSchemaVersions`, `ClassifySchemaVersion`, `ValidateSchemaVersion`, and `IsCanonicalSchemaVersion` — schema-version compatibility checks.
- `ServiceCatalogFactKinds`, `FlowReadFactKinds`, `SourceConfidence*`, `SourceACLState*`, `VulnerabilitySuppression*`, `AWSWarningEffectPostureTruncated`, and `SSMHost*` stream assessment helpers.
