// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package drift

import (
	"github.com/eshu-hq/eshu-sdk/factschema"

	"github.com/eshu-hq/eshu-api/internal/factmeta"
)

const (
	postgresDefaultSchemaMajorVersion         = "1.0.0"
	postgresPersistedVersionlessSchemaVersion = "0.0.0"
)

func postgresFactschemaEnvelope(env factmeta.Envelope) factschema.Envelope {
	schemaVersion := env.SchemaVersion
	if schemaVersion == "" || schemaVersion == postgresPersistedVersionlessSchemaVersion {
		schemaVersion = postgresDefaultSchemaMajorVersion
	}
	return factschema.Envelope{
		FactKind:      env.FactKind,
		SchemaVersion: schemaVersion,
		Payload:       env.Payload,
	}
}
