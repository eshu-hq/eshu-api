// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
)

func TestReportBundleQueryProfileAccepted(t *testing.T) {
	t.Parallel()

	for _, lane := range []struct {
		name   string
		envVar string
	}{
		{"capture", api.ReportBundleCaptureComputeEnvVar},
		{"validate", api.ReportBundleValidateComputeEnvVar},
	} {
		for _, profile := range []string{"", "   ", "production", " production "} {
			t.Run(lane.name+"/"+profile, func(t *testing.T) {
				t.Parallel()

				b := &boot{waveTelemetry: &telemetry{}}
				srv := api.NewServer("http://127.0.0.1:1", "key")
				get := bootEnv(map[string]string{
					lane.envVar:           "1",
					g2PureQueryProfileEnv: profile,
				})
				err := applyWaveComputeLanes(srv, reportBundleWirers(), waveLaneBootDeps{
					Boot: b, Server: srv, Getenv: get, APIKey: "key",
				})
				if err != nil {
					t.Fatalf("profile %q unexpectedly failed: %v", profile, err)
				}
			})
		}
	}
}

func TestReportBundleQueryProfileRefused(t *testing.T) {
	t.Parallel()

	for _, lane := range []struct {
		name  string
		label string
	}{
		{"capture", "report bundle capture"},
		{"validate", "report bundle validate"},
	} {
		for _, apiKey := range []string{"key", ""} {
			for _, profile := range []string{"local_lightweight", "staging", "PRODUCTION"} {
				t.Run(lane.name+"/key="+apiKey+"/"+profile, func(t *testing.T) {
					t.Parallel()

					b := &boot{}
					var mountCalls, telCalls int
					_, missing, err := wireReportBundleLaneWith(waveLaneBootDeps{
						Boot:   b,
						Getenv: bootEnv(map[string]string{g2PureQueryProfileEnv: profile}),
						APIKey: apiKey,
						buildTelemetry: func(func(string) string, *slog.Logger) (*telemetry, error) {
							telCalls++
							return nil, errors.New("unexpected telemetry build")
						},
					}, lane.label, func(*http.ServeMux) error {
						mountCalls++
						return nil
					})
					if err == nil {
						t.Fatalf("profile %q succeeded, want boot refusal", profile)
					}
					if !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), profile) {
						t.Fatalf("error %q must name %s and %q", err, g2PureQueryProfileEnv, profile)
					}
					if len(missing) != 0 || mountCalls != 0 || telCalls != 0 || len(closerNames(b)) != 0 {
						t.Fatalf("profile refusal leaked side effects: missing=%v mountCalls=%d telCalls=%d closers=%v",
							missing, mountCalls, telCalls, closerNames(b))
					}
				})
			}
		}
	}
}

func TestReportBundleNilGetenvDefaultsToProcessEnv(t *testing.T) {
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")

	_, _, err := wireReportBundleLaneWith(waveLaneBootDeps{
		APIKey: "key",
	}, "report bundle capture", func(*http.ServeMux) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "local_lightweight") {
		t.Fatalf("nil Getenv err = %v, want profile refusal", err)
	}
}

func TestReportBundleBinaryBuildRefusesNonProductionProfile(t *testing.T) {
	for _, lane := range api.WaveComputeLanes() {
		t.Setenv(api.WaveComputeEnvVar(lane), "")
	}
	t.Setenv("ESHU_API_ADMIN_READ_DSN", "")
	t.Setenv("ESHU_API_AUTH_READ_DSN", "")
	t.Setenv(g2PureQueryProfileEnv, "local_lightweight")

	core := screamingCore(t)
	defer core.Close()

	// OFF succeeds even with non-production profile in env.
	if _, err := testHandler(t, newServer(core.URL, "key", nil)); err != nil {
		t.Fatalf("build() with flags OFF and non-production profile = %v", err)
	}

	for _, envVar := range []string{
		api.ReportBundleCaptureComputeEnvVar,
		api.ReportBundleValidateComputeEnvVar,
	} {
		t.Run(envVar, func(t *testing.T) {
			t.Setenv(api.ReportBundleCaptureComputeEnvVar, "")
			t.Setenv(api.ReportBundleValidateComputeEnvVar, "")
			t.Setenv(envVar, "1")
			_, err := testHandler(t, newServer(core.URL, "key", nil))
			if err == nil || !strings.Contains(err.Error(), g2PureQueryProfileEnv) || !strings.Contains(err.Error(), "local_lightweight") {
				t.Fatalf("build(%s=1) err = %v, want %s refusal", envVar, err, g2PureQueryProfileEnv)
			}
		})
	}
}
