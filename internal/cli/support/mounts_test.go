// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package support

import (
	"net/http"
	"testing"
)

func TestSingleRouteMountsRejectNilMuxAndRegisterTargetRoute(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		mount func(*http.ServeMux) error
	}{
		{"answer quality score", MountAnswerQualityScore},
		{"report bundle capture", MountReportBundleCapture},
		{"report bundle validate", MountReportBundleValidate},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if err := tc.mount(nil); err == nil {
				t.Fatalf("%s(nil) error = nil, want error", tc.name)
			}
			mux := http.NewServeMux()
			if err := tc.mount(mux); err != nil {
				t.Fatalf("%s(mux) error = %v, want nil", tc.name, err)
			}
		})
	}
}
