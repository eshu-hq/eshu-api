// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"log/slog"
	"net/http"
)

// Closed readiness vocabulary for the eshu_api_readiness_total
// metric: result names the probe verdict and reason names why a
// not-ready verdict fired; reasonNone marks ready verdicts.
const (
	readinessReady      = "ready"
	readinessNotReady   = "not_ready"
	readinessReasonNone = "none"
)

// readyNotReadyBody is the /readyz answer when the instance cannot serve
// traffic (draining or failed localReadyCheck). It keeps the probe's
// service/probe/status key shape and adds the closed failure reason.
type readyNotReadyBody struct {
	Service string            `json:"service"`
	Probe   string            `json:"probe"`
	Status  string            `json:"status"`
	Details map[string]string `json:"details,omitempty"`
}

// health reports the served contract versions.
// It takes no credential and never discloses the API key. Every admission
// port has its own explicit key, named for its family.
func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":                                            "ok",
		"service":                                           "eshu-api",
		"core_read_contracts":                               CoreReadContractsVersion,
		"suppression_admission_contracts":                   SuppressionAdmissionContractVersion,
		"terminal_failure_admission_contracts":              TerminalFailureAdmissionContractVersion,
		"replay_ledger_admission_contracts":                 ReplayLedgerAdmissionContractVersion,
		"recovery_admission_contracts":                      RecoveryAdmissionContractVersion,
		"sign_in_policy_admission_contracts":                SignInPolicyAdmissionContractVersion,
		"retirement_admission_contracts":                    RetirementAdmissionContractVersion,
		"admin_identity_admission_contracts":                AdminIdentityAdmissionContractVersion,
		"setup_admission_contracts":                         SetupAdmissionContractVersion,
		"provider_config_mutation_admission_contracts":      ProviderConfigMutationAdmissionContractVersion,
		"provider_config_read_admission_contracts":          ProviderConfigReadAdmissionContractVersion,
		"oidc_login_admission_contracts":                    OIDCLoginAdmissionContractVersion,
		"github_login_admission_contracts":                  GitHubLoginAdmissionContractVersion,
		"saml_login_admission_contracts":                    SAMLLoginAdmissionContractVersion,
		"admin_read_admission_contracts":                    AdminReadAdmissionContractVersion,
		"admin_identity_read_admission_contracts":           AdminIdentityReadAdmissionContractVersion,
		"governance_audit_read_admission_contracts":         GovernanceAuditReadAdmissionContractVersion,
		"terminal_failure_read_admission_contracts":         TerminalFailureReadAdmissionContractVersion,
		"delta_union_completeness_read_admission_contracts": DeltaUnionCompletenessReadAdmissionContractVersion,
		"reindex_progress_read_admission_contracts":         ReindexProgressReadAdmissionContractVersion,
		"shared_projection_tuning_report_contracts":         SharedProjectionTuningReportContractVersion,
		"retire_unclaimed_admission_contracts":              RetireUnclaimedAdmissionContractVersion,
	})
}

// checkReadyContext reports whether this standalone instance can serve
// traffic: draining always answers not_ready, otherwise any installed
// localReadyCheck (such as the 2s bounded PG auth pool check) runs, or
// /readyz answers ready when no local readiness check is registered.
func (s *Server) checkReadyContext(ctx context.Context) (bool, string) {
	if s.draining.Load() {
		return false, reasonDraining
	}
	if s.localReadyCheck != nil {
		if err := s.localReadyCheck(ctx); err != nil {
			reason := dispatchFailureReason(err)
			slog.WarnContext(ctx, "eshu-api local readiness check failed",
				slog.String("reason", reason),
				slog.String("err", err.Error()),
			)
			return false, reason
		}
	}
	return true, ""
}

// ready reports readiness in the same key shape the live probe uses:
// service, probe, status. It runs local shutdown-draining and optional
// localReadyCheck checks with zero core TCP dial, filing readiness
// counters on every call.
func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ok, reason := s.checkReadyContext(r.Context())
	if tel := s.telemetry; tel != nil {
		result, metricReason := readinessReady, readinessReasonNone
		if !ok {
			result, metricReason = readinessNotReady, reason
		}
		tel.observeReadiness(result, metricReason)
	}
	if ok {
		writeJSON(w, http.StatusOK, map[string]string{
			"service": "eshu-api",
			"probe":   "readyz",
			"status":  "ok",
		})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, readyNotReadyBody{
		Service: "eshu-api",
		Probe:   "readyz",
		Status:  "unavailable",
		Details: map[string]string{"reason": reason},
	})
}
