// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package sqlpredicates

import (
	"strings"
	"testing"
)

func TestSQLPredicateBuilders(t *testing.T) {
	t.Parallel()

	for name, got := range map[string]string{
		"CloudTFStateRawAttrSQL":                  CloudTFStateRawAttrSQL("f"),
		"CloudTFStateNormalizedGCPSQL":            CloudTFStateNormalizedGCPSQL("f"),
		"CloudTFStateIdentitySQL":                 CloudTFStateIdentitySQL("f"),
		"CloudTFStateScanKeySQL":                  CloudTFStateScanKeySQL("f"),
		"CloudTFStateMultiCloudPredicateSQL":      CloudTFStateMultiCloudPredicateSQL("f"),
		"CloudTFStateConfigRepoSQL":               CloudTFStateConfigRepoSQL("f."),
		"CloudResourceOwnerSearchTextSQL":         CloudResourceOwnerSearchTextSQL("owner."),
		"CloudResourceOwnerSearchPartialWhereSQL": CloudResourceOwnerSearchPartialWhereSQL("owner."),
		"CloudResourceOwnerAttrsTextSQL":          CloudResourceOwnerAttrsTextSQL("owner."),
		"CloudResourceOwnerAttrsPartialWhereSQL":  CloudResourceOwnerAttrsPartialWhereSQL("owner."),
		"CloudResourceOwnerRawIdentitySQL":        CloudResourceOwnerRawIdentitySQL("owner."),
		"CloudResourceIdentityRawIdentitySQL":     CloudResourceIdentityRawIdentitySQL("f."),
		"ContentFilesSourceOnlyPredicateSQL":      ContentFilesSourceOnlyPredicateSQL("content_files."),
		"ContentEntitiesNonLockfilePredicateSQL":  ContentEntitiesNonLockfilePredicateSQL("content_entities."),
	} {
		if strings.TrimSpace(got) == "" {
			t.Errorf("%s returned empty SQL", name)
		}
	}
	if PackageManifestConsumptionKeyBackfillMarker == "" || NotCentralVersionDeclarationSQL == "" {
		t.Fatal("consumption key constants must be non-empty")
	}
}
