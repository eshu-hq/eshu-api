// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"net/http"
	"strings"
)

// Dispatch lanes: which handler served the request. The native lane is
// the explicit per-family routes registered ahead of the proxy
// (suppression, retirement, terminal-failure, retire-unclaimed,
// admin-identity, provider-config, d7/d8, leafb, sign-in-policy,
// compare, content, freshness, code-flow, code-search, code-graph, code-dead-code, code-divergence, code-relationships, code-scan, code-investigation, code-secrets, code-cypher, code-language, iac, w8a,
// entities, workloads, graph-entities, impact, OIDC/GitHub/SAML, and
// setup), each filing its dispatch outcomes
// and authorizer judgments
// on every return path; the relay lane is the generic byte-for-byte
// proxy every other family crosses.
const (
	viaNative = "native"
	viaRelay  = "relay"
)

// Dispatch outcomes: the closed vocabulary for what happened at the
// dispatch step. A local_503 is synthesized by dest (unconfigured
// origin, unreachable core, unbuildable request) and never carries
// Retry-After; core_503 and core_retryable_503 are relayed core
// answers, the latter keeping the Retry-After the core sent; a
// local_ok is a dest-side termination with no core contact (static or
// store-backed native leaf), filed with zero core latency. A
// local_retryable_503 is a dest-side retryable verdict that carries
// Retry-After (the flag-ON delta-union lane's graph-unavailable and
// admission answers), so local_503 keeps meaning "never Retry-After".
// A local_error is any other dest-side 5xx answer (500, 502, 504,
// including a contained library panic), keeping local_ok reserved for
// non-5xx local answers (eshu-hq/eshu-api#710).
const (
	outcomeCoreOK         = "core_ok"
	outcomeCore503        = "core_503"
	outcomeCoreRetryable  = "core_retryable_503"
	outcomeLocal503       = "local_503"
	outcomeLocalOK        = "local_ok"
	outcomeLocalError     = "local_error"
	outcomeLocalRetryable = "local_retryable_503"
	outcomeDenied         = "denied"
)

// localDispatchOutcome maps a local-lane HTTP status and Retry-After
// flag to its closed dispatch outcome: 503 with Retry-After is
// local_retryable_503, any other 503 is local_503, any other 5xx
// (500..599) is local_error, and every non-5xx answer (2xx/3xx/4xx or
// implicit 0) is local_ok.
func localDispatchOutcome(status int, retryAfter bool) (string, bool) {
	if status == http.StatusServiceUnavailable {
		if retryAfter {
			return outcomeLocalRetryable, true
		}
		return outcomeLocal503, false
	}
	if status >= http.StatusInternalServerError && status < 600 {
		return outcomeLocalError, false
	}
	return outcomeLocalOK, false
}

// Family authorizer decisions and the fallback family label.
const (
	decisionAllow = "allow"
	decisionDeny  = "deny"
	familyOther   = "other"
)

// correlationHeader is echoed on dispatch responses (caller value when
// supplied, minted otherwise) and guaranteed upstream. Trace context
// itself (traceparent/tracestate) already crosses the relay untouched;
// dest never interprets it.
const correlationHeader = "X-Correlation-ID"

// durationBuckets bounds the request-duration and core-latency
// histograms in seconds. The top bound matches the dispatch timeout,
// so a timed-out core call still lands in a finite bucket.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30}

// familyPrefixes maps a stripped route prefix (the path after /api/v0
// or /api/v1) to its closed family label, longest prefix first. Route
// evidence lives in contracts/upstream/*-wire-shapes.txt (mutation
// families) and the read-transport Native-now wave (read families).
// Anything unlisted collapses to "other": raw path params never become
// label values, so cardinality stays bounded by this table.
var familyPrefixes = []struct {
	prefix string
	family string
}{
	{"/supply-chain/impact/suppressions", "suppression"},
	{"/admin/collector-failures/acknowledge", "terminal_failure"},
	{"/admin/collector-failures/", "terminal_failure"},
	{"/admin/repository-retirements", "retirement"},
	{"/admin/workflow-retire-unclaimed", "retire_unclaimed"},
	{"/admin/work-items", "admin"},
	{"/admin/decisions", "admin"},
	{"/admin/dead-letter", "admin"},
	{"/admin/backfill", "admin"},
	{"/admin/delta-union", "admin"},
	{"/admin/shared-projection", "admin"},
	{"/admin/reindex", "admin"},
	{"/admin/skip", "admin"},
	{"/admin/input-invalid-facts", "admin"},
	{"/admin/nvd-baseline-trip", "admin"},
	{"/admin/changed-since", "admin"},
	{"/admin/replay-events", "admin"},
	{"/admin/recover-generations", "recovery"},
	{"/admin/refinalize", "recovery"},
	{"/admin/reopen", "recovery"},
	{"/admin/replay", "recovery"},
	{"/auth/admin/provider-configs", "provider_config"},
	{"/auth/admin/sign-in-policy", "sign_in_policy"},
	{"/auth/admin/audit/", "governance_audit"},
	{"/auth/admin/", "admin_identity"},
	{"/auth/browser-session", "browser_session"},
	{"/auth/sessions", "session_list"},
	{"/auth/profile", "profile"},
	{"/auth/local/invitations", "admin_identity"},
	{"/auth/local/", "local_identity"},
	{"/auth/sign-in-policy", "sign_in_policy"},
	{"/auth/setup-state", "setup"},
	{"/auth/setup/", "setup"},
	{"/auth/oidc/", "oidc_login"},
	{"/auth/github/", "github_login"},
	{"/auth/saml/", "saml_login"},
	{"/auth/providers", "auth_providers"},
	{"/cloud/security-groups", "security"},
	{"/cloud/resource-types", "infra"},
	{"/cloud/runtime-drift", "iac"},
	{"/answer-quality/score", "cli_support"},
	{"/investigation/packet/render", "cli_support"},
	{"/report/bundle/capture", "cli_support"},
	{"/report/bundle/validate", "cli_support"},
	{"/service/report/compose", "cli_support"},
	{"/services/", "service_intel"},
	{"/investigations/services", "service_intel"},
	{"/secrets-iam", "secrets_iam"},
	{"/vault", "secrets_iam"},
	{"/security", "security"},
	{"/search/semantic", "semantic_search"},
	{"/replatforming", "iac"},
	{"/aws/runtime-drift", "iac"},
	{"/terraform", "terraform"},
	{"/metrics", "metrics"},
	{"/capabilities", "capabilities"},
	{"/ask", "ask"},
	{"/compare", "compare"},
	{"/code/flow", "code_flow"},
	{"/code/call-chain", "code_graph"},
	{"/code/call-graph", "code_graph"},
	{"/code/routes", "code_graph"},
	{"/code/dead-code", "code_dead_code"},
	{"/code/divergence", "code_divergence"},
	{"/code/relationships", "code_relationships"},
	{"/code/complexity", "code_scan"},
	{"/code/quality", "code_scan"},
	{"/code/imports", "code_scan"},
	{"/code/bundles", "code_scan"},
	{"/code/structure", "code_investigation"},
	{"/code/topics", "code_investigation"},
	{"/code/security", "code_secrets"},
	{"/code/cypher", "code_cypher"},
	{"/code/visualize", "code_cypher"},
	{"/code/language-query", "code_language"},
	{"/code/symbols", "code_search"},
	{"/code/search", "code_search"},
	{"/entities", "entities"},
	{"/workloads", "workloads"},
	{"/graph/entities", "graph_entities"},
	{"/impact", "impact"},
	{"/openapi.json", "api_router"},
	{"/docs", "api_router"},
	{"/redoc", "api_router"},
	{"/ci-cd", "cicd"},
	{"/documentation/", "documentation"},
	{"/cloud/dns-records", "infra"},
	{"/cloud/resources", "infra"},
	{"/ecosystem", "infra"},
	{"/infra/", "infra"},
	{"/relationships/", "infra"},
	{"/package-registry", "package_registry"},
	{"/deployment-config", "repositories"},
	{"/repositories", "repositories"},
	{"/catalog", "repositories"},
	{"/evidence/", "evidence"},
	{"/investigations/deployable-unit", "evidence"},
	{"/investigations/drift", "evidence"},
	{"/investigation-workflows", "investigation_workflows"},
	{"/query-playbooks", "playbooks"},
	{"/status", "status"},
	{"/collectors", "status"},
	{"/collector-readiness", "status"},
	{"/ingesters", "status"},
	{"/index-status", "status"},
	{"/freshness", "freshness"},
	{"/content", "content"},
	{"/supply-chain", "supply_chain"},
	{"/investigations/supply-chain", "supply_chain"},
	{"/iac/", "iac"},
	{"/kubernetes", "kubernetes"},
	{"/observability", "observability"},
	{"/work-items", "work_items"},
	{"/semantic/", "semantic"},
	{"/dependencies", "dependencies"},
	{"/images", "images"},
	{"/incidents", "incidents"},
	{"/runtime-declarations", "runtime_declarations"},
	{"/cloud/inventory", "cloud_inventory"},
	{"/cloud/ssm-host-inventory", "cloud_inventory"},
	{"/service-catalog", "service_catalog"},
	{"/codeowners", "codeowners"},
	{"/ownership", "codeowners"},
}

// classifyFamily maps a request path to its closed family label. The
// /api/v0 (or /api/v1, pre-rewrite) prefix is stripped first; the
// longest listed prefix wins; anything else is "other".
func classifyFamily(path string) string {
	stripped := path
	for _, apiPrefix := range []string{"/api/v0", "/api/v1"} {
		if rest, ok := strings.CutPrefix(path, apiPrefix); ok {
			stripped = rest
			break
		}
	}
	if stripped == "" {
		stripped = "/"
	}
	for _, entry := range familyPrefixes {
		if strings.HasPrefix(stripped, entry.prefix) {
			return entry.family
		}
	}
	return familyOther
}

// statusClass maps a status code to its closed class label.
func statusClass(code int) string {
	switch {
	case code >= 200 && code < 300:
		return "2xx"
	case code >= 300 && code < 400:
		return "3xx"
	case code >= 400 && code < 500:
		return "4xx"
	case code >= 500 && code < 600:
		return "5xx"
	default:
		return "unknown"
	}
}
