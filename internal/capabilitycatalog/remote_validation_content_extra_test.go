// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package capabilitycatalog

import (
	"strings"
	"testing"
)

func TestCheckRemoteValidationArtifactsFailsClosedOnMalformedCatalog(t *testing.T) {
	t.Parallel()

	validEntry := `  - slug: prod-example
    tier: deployed_services
    date: "2026-08-08"
    kind: compose_e2e
    source: scripts/run-remote-e2e-example.sh
    command: "bash scripts/run-remote-e2e-example.sh; echo $?"
    exit_code: 0
    assertions:
      - "cap.example returns a deployed result."
    b12_assertions:
      - "cap.example -> mcp:example_query"
`
	tests := []struct {
		name       string
		body       string
		baseline   map[string]struct{}
		wantDetail string
	}{
		{
			name:       "unknown YAML key",
			body:       "schema_version: 1\nproofs:\n" + validEntry + "    unexpected_field: true\n",
			wantDetail: "unexpected_field",
		},
		{
			name:       "duplicate slug",
			body:       "schema_version: 1\nproofs:\n" + validEntry + validEntry,
			wantDetail: "duplicate proof entry",
		},
		{
			name:       "wrong schema_version",
			body:       "schema_version: 2\nproofs:\n" + validEntry,
			wantDetail: "schema_version is 2, want 1",
		},
		{
			name:       "missing slug",
			body:       "schema_version: 1\nproofs:\n  - tier: deployed_services\n",
			wantDetail: "missing slug",
		},
		{
			name:       "invalid slug pattern",
			body:       "schema_version: 1\nproofs:\n" + validEntry + "  - slug: Bad_Slug\n",
			wantDetail: "invalid slug",
		},
		{
			name:       "traversal slug pattern",
			body:       "schema_version: 1\nproofs:\n" + validEntry + "  - slug: ../evil\n",
			wantDetail: "invalid slug",
		},
		{
			name:       "trailing second YAML document",
			body:       "schema_version: 1\nproofs:\n" + validEntry + "---\nschema_version: 1\nproofs: []\n",
			wantDetail: "multiple YAML documents",
		},
		{
			name:       "non-zero exit_code",
			body:       strings.Replace(validEntry, "exit_code: 0", "exit_code: 1", 1),
			wantDetail: "exit_code is 1, want 0",
		},
		{
			name:       "corrupt catalog not excused by baseline",
			body:       "schema_version: 99\nproofs: []\n",
			baseline:   map[string]struct{}{"prod-example": {}},
			wantDetail: "schema_version is 99, want 1",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			repoRoot := t.TempDir()
			writeRemoteValidationTestSource(t, repoRoot, "scripts/run-remote-e2e-example.sh")
			body := test.body
			if !strings.HasPrefix(body, "schema_version:") {
				body = "schema_version: 1\nproofs:\n" + body
			}
			writeRemoteValidationProofFile(t, repoRoot, body)
			matrix := matrixWithRemoteValidationRefs(matrixRefSpec{capability: "cap.example", ref: "prod-example"})

			findings := CheckRemoteValidationArtifacts(matrix, repoRoot, test.baseline)
			if len(findings) != 1 || !strings.Contains(findings[0].Reason, test.wantDetail) {
				t.Fatalf("findings = %+v, want one containing %q", findings, test.wantDetail)
			}
		})
	}
}
