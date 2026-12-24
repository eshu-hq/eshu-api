// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"reflect"
	"strings"
	"testing"
)

func TestRemovedComputeEnvVarsRegistryShape(t *testing.T) {
	t.Parallel()

	const wantCount = 126
	if len(RemovedComputeEnvVars) != wantCount {
		t.Fatalf("len(RemovedComputeEnvVars) = %d, want %d", len(RemovedComputeEnvVars), wantCount)
	}
	for i, name := range RemovedComputeEnvVars {
		if !strings.HasPrefix(name, "ESHU_API_") || !strings.HasSuffix(name, "_COMPUTE") {
			t.Errorf("entry %d (%q) does not match ESHU_API_*_COMPUTE", i, name)
		}
		if name == "ESHU_API_CONTENT_COMPUTE" {
			t.Errorf("registry must exclude test-only phantom %q", name)
		}
		if i > 0 && RemovedComputeEnvVars[i-1] >= name {
			t.Errorf("registry not strictly sorted/unique at index %d: %q >= %q", i, RemovedComputeEnvVars[i-1], name)
		}
	}
}

func TestValidateRemovedComputeFlags(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		env     map[string]string
		wantOn  []string
		wantOff []string
	}{
		{
			name: "empty environment",
			env:  nil,
		},
		{
			name: "blank and whitespace values ignored",
			env: map[string]string{
				"ESHU_API_STATUS_COMPUTE": "",
				"ESHU_API_CICD_COMPUTE":   "  \t\n ",
			},
		},
		{
			name: "on values classified into onValue",
			env: map[string]string{
				"ESHU_API_STATUS_COMPUTE": "1",
				"ESHU_API_CICD_COMPUTE":   "true",
				"ESHU_API_ASK_COMPUTE":    "TRUE",
				"ESHU_API_IMPACT_COMPUTE": "  True\t",
				"ESHU_API_AUTH_COMPUTE":   " 1 ",
			},
			wantOn: []string{
				"ESHU_API_ASK_COMPUTE",
				"ESHU_API_AUTH_COMPUTE",
				"ESHU_API_CICD_COMPUTE",
				"ESHU_API_IMPACT_COMPUTE",
				"ESHU_API_STATUS_COMPUTE",
			},
		},
		{
			name: "off and junk values classified into offValue",
			env: map[string]string{
				"ESHU_API_STATUS_COMPUTE": "0",
				"ESHU_API_CICD_COMPUTE":   "false",
				"ESHU_API_ASK_COMPUTE":    "FALSE",
				"ESHU_API_IMPACT_COMPUTE": "junk",
				"ESHU_API_AUTH_COMPUTE":   "2",
			},
			wantOff: []string{
				"ESHU_API_ASK_COMPUTE",
				"ESHU_API_AUTH_COMPUTE",
				"ESHU_API_CICD_COMPUTE",
				"ESHU_API_IMPACT_COMPUTE",
				"ESHU_API_STATUS_COMPUTE",
			},
		},
		{
			name: "mixed on and off returned sorted",
			env: map[string]string{
				"ESHU_API_STATUS_COMPUTE": "1",
				"ESHU_API_ASK_COMPUTE":    "0",
				"ESHU_API_CICD_COMPUTE":   "true",
				"ESHU_API_AUTH_COMPUTE":   "false",
			},
			wantOn:  []string{"ESHU_API_CICD_COMPUTE", "ESHU_API_STATUS_COMPUTE"},
			wantOff: []string{"ESHU_API_ASK_COMPUTE", "ESHU_API_AUTH_COMPUTE"},
		},
		{
			name: "phantom ESHU_API_CONTENT_COMPUTE and unknown vars ignored",
			env: map[string]string{
				"ESHU_API_CONTENT_COMPUTE": "0",
				"ESHU_API_UNIFIED_AUTH":    "1",
				"SOME_OTHER_VAR":           "0",
			},
		},
		{
			name: "phantom ESHU_API_CONTENT_COMPUTE on value also ignored",
			env: map[string]string{
				"ESHU_API_CONTENT_COMPUTE": "1",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			gotOn, gotOff := ValidateRemovedComputeFlags(func(k string) string { return tc.env[k] })
			if !reflect.DeepEqual(gotOn, tc.wantOn) {
				t.Errorf("onValue = %v, want %v", gotOn, tc.wantOn)
			}
			if !reflect.DeepEqual(gotOff, tc.wantOff) {
				t.Errorf("offValue = %v, want %v", gotOff, tc.wantOff)
			}
		})
	}
}

func TestValidateRemovedComputeFlagsNilGetenvReadsProcessEnv(t *testing.T) {
	t.Setenv("ESHU_API_CICD_COMPUTE", "1")
	t.Setenv("ESHU_API_ASK_COMPUTE", "0")

	gotOn, gotOff := ValidateRemovedComputeFlags(nil)
	if !reflect.DeepEqual(gotOn, []string{"ESHU_API_CICD_COMPUTE"}) {
		t.Errorf("onValue = %v, want [ESHU_API_CICD_COMPUTE]", gotOn)
	}
	if !reflect.DeepEqual(gotOff, []string{"ESHU_API_ASK_COMPUTE"}) {
		t.Errorf("offValue = %v, want [ESHU_API_ASK_COMPUTE]", gotOff)
	}
}
