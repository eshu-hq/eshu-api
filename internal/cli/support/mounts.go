// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package support

import (
	"errors"
	"net/http"
)

// MountAnswerQualityScore registers ONLY the POST /api/v0/answer-quality/score
// route on mux through a private inner mux, leaving every other CLI-support
// route unmounted.
func MountAnswerQualityScore(mux *http.ServeMux) error {
	if mux == nil {
		return errors.New("support: MountAnswerQualityScore requires a non-nil mux")
	}
	inner := http.NewServeMux()
	(&Handlers{}).Mount(inner)
	mux.Handle("POST /api/v0/answer-quality/score", inner)
	return nil
}

// MountReportBundleCapture registers ONLY the POST /api/v0/report/bundle/capture
// route on mux through a private inner mux, leaving every other CLI-support
// route unmounted.
func MountReportBundleCapture(mux *http.ServeMux) error {
	if mux == nil {
		return errors.New("support: MountReportBundleCapture requires a non-nil mux")
	}
	inner := http.NewServeMux()
	(&Handlers{}).Mount(inner)
	mux.Handle("POST /api/v0/report/bundle/capture", inner)
	return nil
}

// MountReportBundleValidate registers ONLY the POST /api/v0/report/bundle/validate
// route on mux through a private inner mux, leaving every other CLI-support
// route unmounted.
func MountReportBundleValidate(mux *http.ServeMux) error {
	if mux == nil {
		return errors.New("support: MountReportBundleValidate requires a non-nil mux")
	}
	inner := http.NewServeMux()
	(&Handlers{}).Mount(inner)
	mux.Handle("POST /api/v0/report/bundle/validate", inner)
	return nil
}
