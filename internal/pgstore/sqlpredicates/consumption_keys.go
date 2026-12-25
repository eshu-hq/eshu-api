// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sqlpredicates

// PackageManifestConsumptionKeyBackfillMarker identifies the completed
// package_manifest_consumption_keys backfill marker row.
const PackageManifestConsumptionKeyBackfillMarker = "package_manifest_consumption_keys_v2"

// NotCentralVersionDeclarationSQL is the SQL form of !IsCentralVersionDeclaration
// over a jsonb column named payload: true unless the fact is a central version pin.
const NotCentralVersionDeclarationSQL = `COALESCE(LOWER(COALESCE(
        NULLIF(BTRIM(payload->>'central_version_declaration', E' \t\n\r\f\v'), ''),
        BTRIM(payload->'entity_metadata'->>'central_version_declaration', E' \t\n\r\f\v'))), '') <> 'true'`
