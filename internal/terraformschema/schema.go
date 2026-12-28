// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terraformschema

import (
	"io/fs"
	"strings"

	sdk "github.com/eshu-hq/eshu-sdk/terraformschema"
)

// AttributeSchema aliases the SDK attribute schema representation.
type AttributeSchema = sdk.AttributeSchema

// ProviderSchemaInfo aliases the SDK normalized provider schema representation.
type ProviderSchemaInfo = sdk.ProviderSchemaInfo

// LoadProviderSchema delegates to the shared SDK provider schema loader.
func LoadProviderSchema(schemaPath string) (*ProviderSchemaInfo, error) {
	return sdk.LoadProviderSchema(schemaPath)
}

// InferIdentityKeys delegates to the shared SDK identity key inference helper.
func InferIdentityKeys(attributes map[string]AttributeSchema) []string {
	return sdk.InferIdentityKeys(attributes)
}

// DefaultSchemaDir delegates to the shared SDK schema directory resolver.
func DefaultSchemaDir() string {
	return sdk.DefaultSchemaDir()
}

// EmbeddedSchemasFS delegates to the shared SDK embedded provider-schema bundle.
func EmbeddedSchemasFS() fs.FS {
	return sdk.EmbeddedSchemasFS()
}

// ClassifyResourceCategory returns a broad infrastructure category for a
// Terraform provider resource or data-source type.
func ClassifyResourceCategory(resourceType string) string {
	normalized := strings.ToLower(strings.TrimSpace(resourceType))
	if classification, ok := resourceClassifications[normalized]; ok {
		return classification.category
	}

	servicePart := terraformResourceServicePart(normalized)
	if servicePart == "" {
		return "infrastructure"
	}

	if service := ClassifyResourceService(normalized); service != "" {
		if category, ok := serviceCategories[service]; ok {
			return category
		}
	}
	return "infrastructure"
}

// ClassifyResourceService returns the provider service family for a Terraform
// resource type, using the longest known category prefix when one exists.
func ClassifyResourceService(resourceType string) string {
	normalized := strings.ToLower(strings.TrimSpace(resourceType))
	if classification, ok := resourceClassifications[normalized]; ok {
		return classification.service
	}

	servicePart := terraformResourceServicePart(normalized)
	if servicePart == "" {
		return ""
	}
	tokens := strings.Split(servicePart, "_")
	for length := len(tokens); length > 0; length-- {
		prefix := strings.Join(tokens[:length], "_")
		if _, ok := serviceCategories[prefix]; ok {
			return prefix
		}
	}
	return tokens[0]
}

// terraformResourceServicePart strips the provider prefix from a Terraform type
// such as aws_rds_cluster so service-prefix matching can stay provider-neutral.
func terraformResourceServicePart(resourceType string) string {
	_, servicePart, ok := strings.Cut(strings.TrimSpace(resourceType), "_")
	if !ok || servicePart == "" {
		return ""
	}
	return servicePart
}
