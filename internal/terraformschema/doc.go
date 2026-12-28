// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package terraformschema wraps github.com/eshu-hq/eshu-sdk/terraformschema
// for provider schema loading, identity-key inference, and embedded bundle
// access, and adds API-specific resource classification helpers.
//
// LoadProviderSchema, InferIdentityKeys, DefaultSchemaDir, and
// EmbeddedSchemasFS delegate directly to the shared SDK module.
// ClassifyResourceCategory and ClassifyResourceService map raw Terraform
// resource types onto exact resource classifications and the curated category
// and service tables in categories.go.
package terraformschema
