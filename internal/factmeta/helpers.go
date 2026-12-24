// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package factmeta

import (
	"fmt"
	"slices"

	"github.com/eshu-hq/eshu-sdk/factschema"
	documentationv1 "github.com/eshu-hq/eshu-sdk/factschema/documentation/v1"

	"github.com/eshu-hq/eshu-api/internal/semanticpolicy"
)

// Ref identifies one source fact record referenced by derived read evidence.
type Ref struct {
	SourceSystem   string
	ScopeID        string
	GenerationID   string
	FactKey        string
	SourceURI      string
	SourceRecordID string
}

// Source confidence vocabulary for durable fact records.
const (
	SourceConfidenceObserved = "observed"
	SourceConfidenceReported = "reported"
	SourceConfidenceInferred = "inferred"
	SourceConfidenceDerived  = "derived"
	SourceConfidenceUnknown  = "unknown"
)

// ValidateSourceConfidence validates the durable source_confidence vocabulary.
func ValidateSourceConfidence(value string) error {
	switch value {
	case SourceConfidenceObserved,
		SourceConfidenceReported,
		SourceConfidenceInferred,
		SourceConfidenceDerived,
		SourceConfidenceUnknown:
		return nil
	default:
		return fmt.Errorf("source_confidence %q is unsupported", value)
	}
}

// Service-catalog fact kind constants and schema version.
const (
	ServiceCatalogEntityFactKind              = factschema.FactKindServiceCatalogEntity
	ServiceCatalogOwnershipFactKind           = factschema.FactKindServiceCatalogOwnership
	ServiceCatalogRepositoryLinkFactKind      = factschema.FactKindServiceCatalogRepositoryLink
	ServiceCatalogDependencyFactKind          = "service_catalog.dependency"
	ServiceCatalogAPILinkFactKind             = "service_catalog.api_link"
	ServiceCatalogOperationalLinkFactKind     = factschema.FactKindServiceCatalogOperationalLink
	ServiceCatalogScorecardDefinitionFactKind = "service_catalog.scorecard_definition"
	ServiceCatalogScorecardResultFactKind     = "service_catalog.scorecard_result"
	ServiceCatalogWarningFactKind             = "service_catalog.warning"

	ServiceCatalogSchemaVersionV1 = "1.0.0"
)

var serviceCatalogFactKinds = []string{
	ServiceCatalogEntityFactKind,
	ServiceCatalogOwnershipFactKind,
	ServiceCatalogRepositoryLinkFactKind,
	ServiceCatalogDependencyFactKind,
	ServiceCatalogAPILinkFactKind,
	ServiceCatalogOperationalLinkFactKind,
	ServiceCatalogScorecardDefinitionFactKind,
	ServiceCatalogScorecardResultFactKind,
	ServiceCatalogWarningFactKind,
}

// ServiceCatalogFactKinds returns the accepted service-catalog fact kinds in
// their emission order.
func ServiceCatalogFactKinds() []string {
	return slices.Clone(serviceCatalogFactKinds)
}

// FlowReadFactKinds returns the canonical ordered set of code-flow fact kinds
// queried by the cumulative-active code-flow read and covered by its partial index.
func FlowReadFactKinds() []string {
	return []string{
		factschema.FactKindCodeTaintEvidence,
		factschema.FactKindCodeInterprocEvidence,
		factschema.FactKindCodeDataflowFunction,
	}
}

// Bounded source-ACL-state vocabulary for documentation content/evidence facts.
const (
	SourceACLStateAllowed = semanticpolicy.ACLAllowed
	SourceACLStateDenied  = semanticpolicy.ACLDenied
	SourceACLStatePartial = semanticpolicy.ACLPartial
	SourceACLStateMissing = semanticpolicy.ACLMissing
	SourceACLStateStale   = semanticpolicy.ACLStale
)

// ValidSourceACLState reports whether value is one of the bounded
// source-ACL-state constants.
func ValidSourceACLState(value string) bool {
	switch value {
	case SourceACLStateAllowed,
		SourceACLStateDenied,
		SourceACLStatePartial,
		SourceACLStateMissing,
		SourceACLStateStale:
		return true
	default:
		return false
	}
}

// BoundedSourceACLState returns the bounded source_acl_state carried on
// summary, or empty string when nil or invalid.
func BoundedSourceACLState(summary *documentationv1.ACLSummary) string {
	if summary == nil || summary.SourceACLState == nil {
		return ""
	}
	if !ValidSourceACLState(*summary.SourceACLState) {
		return ""
	}
	return *summary.SourceACLState
}

// AWSWarningEffectPostureTruncated is the aws_warning attributes.effect value
// emitted when a cloud posture read is truncated.
const AWSWarningEffectPostureTruncated = "posture-truncated"

// Vulnerability suppression fact constants.
const (
	VulnerabilitySuppressionFactKind        = factschema.FactKindVulnerabilitySuppression
	VulnerabilitySuppressionSchemaVersionV1 = "1.1.0"

	VulnerabilitySuppressionSourceVEX               = "vex_statement"
	VulnerabilitySuppressionSourcePolicy            = "eshu_policy"
	VulnerabilitySuppressionSourceProviderDismissal = "provider_dismissal"

	VulnerabilitySuppressionJustificationNotAffected       = "not_affected"
	VulnerabilitySuppressionJustificationAcceptedRisk      = "accepted_risk"
	VulnerabilitySuppressionJustificationFalsePositive     = "false_positive"
	VulnerabilitySuppressionJustificationIgnored           = "ignored"
	VulnerabilitySuppressionJustificationProviderDismissed = "provider_dismissed"
)
