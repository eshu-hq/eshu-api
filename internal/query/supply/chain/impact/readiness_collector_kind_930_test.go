// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"strings"
	"testing"
)

// TestReadinessActiveCTEsNarrowCollectorKinds930 pins eshu-hq/eshu-api#930:
// sbom_document_active, sbom_warning_active, and
// package_consumption_correlation_active must narrow scope.collector_kind to
// their producing collectors so readiness explain queries never loop over 11k+
// vulnerability_intelligence active scopes.
func TestReadinessActiveCTEsNarrowCollectorKinds930(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		cte  string
		want string
	}{
		{
			name: "sbom_document_active",
			cte:  readinessSBOMDocumentActiveCTE,
			want: "scope.collector_kind IN ('sbom_attestation', 'scanner_worker')",
		},
		{
			name: "sbom_warning_active",
			cte:  readinessSBOMWarningActiveCTE,
			want: "scope.collector_kind IN ('sbom_attestation', 'scanner_worker')",
		},
		{
			name: "package_consumption_correlation_active",
			cte:  readinessPackageConsumptionCorrelationActiveCTE,
			want: "scope.collector_kind = 'package_registry'",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if !strings.Contains(tc.cte, tc.want) {
				t.Fatalf("%s missing %q:\n%s", tc.name, tc.want, tc.cte)
			}
		})
	}
}
