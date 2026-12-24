// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package assets

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

var (
	anySchemeURLRe      = regexp.MustCompile(`(?i)[a-z][a-z0-9+.-]*://[^\s<>"'()\[\]{}]+`)
	schemelessAuthURLRe = regexp.MustCompile(`//[^\s<>"'()\[\]{}@]+@[^\s<>"'()\[\]{}]+`)

	// Closed allowlist of Prometheus/Mimir/Grafana alert annotation keys.
	// Keys outside these two sets are dropped by construction so arbitrary
	// secret/key/credential/callback annotations can never reach Postgres or APIs.
	allowedAnnotationURLKeys = map[string]struct{}{
		"runbook_url":       {},
		"dashboard_url":     {},
		"panel_url":         {},
		"playbook_url":      {},
		"documentation_url": {},
	}
	allowedAnnotationProseKeys = map[string]struct{}{
		"summary":     {},
		"description": {},
		"message":     {},
		"title":       {},
		"impact":      {},
		"action":      {},
	}
	webhookSecretHosts = map[string]struct{}{
		"hooks.slack.com":       {},
		"hooks.zapier.com":      {},
		"discord.com":           {},
		"discordapp.com":        {},
		"outlook.office.com":    {},
		"outlook.office365.com": {},
		"events.pagerduty.com":  {},
		"api.telegram.org":      {},
		"chat.googleapis.com":   {},
	}
)

// SanitizeAnnotations returns an allowlisted copy of raw. Only standard
// Prometheus/Mimir/Grafana structural annotation keys are retained; all other
// keys are dropped by construction. URL-typed keys retain only http(s)
// scheme+host+path (dropping userinfo, query, fragment, and webhook URLs); prose
// keys strip credentials/queries/fragments from embedded http(s) URLs and drop
// non-http(s) DSNs, schemeless credential URLs, and webhook token paths.
func SanitizeAnnotations(raw map[string]string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]string, len(raw))
	for k, v := range raw {
		key := strings.TrimSpace(k)
		lowerKey := strings.ToLower(key)
		var cleaned string
		switch {
		case isAllowedAnnotationURLKey(lowerKey):
			cleaned = sanitizeAnnotationURLField(v)
		case isAllowedAnnotationProseKey(lowerKey):
			cleaned = sanitizeAnnotationProseField(v)
		default:
			continue
		}
		if cleaned != "" {
			out[key] = cleaned
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func isAllowedAnnotationURLKey(lowerKey string) bool {
	_, ok := allowedAnnotationURLKeys[lowerKey]
	return ok
}

func isAllowedAnnotationProseKey(lowerKey string) bool {
	_, ok := allowedAnnotationProseKeys[lowerKey]
	return ok
}

func isWebhookSecretURL(parsed *url.URL) bool {
	host := strings.ToLower(parsed.Hostname())
	if _, ok := webhookSecretHosts[host]; ok {
		return true
	}
	lowerPath := strings.ToLower(parsed.Path)
	return strings.Contains(lowerPath, "/webhooks/") ||
		strings.Contains(lowerPath, "/webhook/") ||
		strings.Contains(lowerPath, "/hooks/") ||
		strings.Contains(lowerPath, "/hook/")
}

func sanitizeParsedHTTPURL(raw string, dropOnWebhook bool) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return ""
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http", "https":
	default:
		return ""
	}
	if isWebhookSecretURL(parsed) {
		if dropOnWebhook {
			return ""
		}
		return (&url.URL{Scheme: scheme, Host: parsed.Host}).String()
	}
	clean := url.URL{Scheme: scheme, Host: parsed.Host, Path: parsed.Path, RawPath: parsed.RawPath}
	return clean.String()
}

func sanitizeAnnotationURLField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n") {
		return ""
	}
	return sanitizeParsedHTTPURL(trimmed, true)
}

func sanitizeAnnotationProseField(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	replaced := anySchemeURLRe.ReplaceAllStringFunc(trimmed, func(match string) string {
		body := strings.TrimRight(match, ".,;:!")
		suffix := match[len(body):]
		cleaned := sanitizeParsedHTTPURL(body, false)
		if cleaned == "" {
			// Non-http(s) DSNs (postgres://, ftp://, redis://, etc.) and
			// malformed URLs are stripped rather than leaked verbatim.
			return suffix
		}
		return fmt.Sprintf("%s%s", cleaned, suffix)
	})
	replaced = schemelessAuthURLRe.ReplaceAllString(replaced, "")
	return strings.TrimSpace(replaced)
}

// sanitizeRuleMetadata returns a copy of raw with any unallowlisted or
// sensitive annotation values scrubbed so metadata stored on legacy rows can
// never leak credentials or arbitrary keys through the read API.
// allowedMetadataSummaryKeys is the explicit allowlist of structural metadata
// keys projected from observability_assets_current.metadata_summary into HTTP,
// MCP, and enrichment responses (#12237). Unrecognized keys are dropped so raw
// payloads or unexpected credential fields can never leak through.
var allowedMetadataSummaryKeys = map[string]struct{}{
	"access":                  {},
	"active_alert_count":      {},
	"active_at":               {},
	"annotations":             {},
	"client_namespace":        {},
	"condition":               {},
	"connection_type":         {},
	"datasource_names":        {},
	"datasource_type":         {},
	"datasource_types":        {},
	"disable_resolve_message": {},
	"error_count":             {},
	"error_rate":              {},
	"exec_err_state":          {},
	"expression":              {},
	"file":                    {},
	"fingerprint":             {},
	"for":                     {},
	"group_name":              {},
	"integration_type":        {},
	"is_default":              {},
	"k8s_deployment_name":     {},
	"last_evaluation_at":      {},
	"last_seen_at":            {},
	"no_data_state":           {},
	"p95_latency_ms":          {},
	"panel_count":             {},
	"referenced_queries":      {},
	"request_count":           {},
	"request_rate":            {},
	"routes":                  {},
	"rule_type":               {},
	"rule_uid":                {},
	"scrape_pool":             {},
	"server_namespace":        {},
	"service_namespace":       {},
	"tag_scope":               {},
	"target_identifier":       {},
	"updated_at":              {},
	"value":                   {},
	"volume_bytes":            {},
	"volume_entries":          {},
	"volume_streams":          {},
	"window_seconds":          {},
}

// SanitizeMetadataSummary returns an allowlisted copy of raw with annotations
// sanitized through SanitizeAnnotations (dropping sensitive keys and stripping
// URL userinfo, query strings, fragments, and webhook path tokens).
func SanitizeMetadataSummary(raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		if _, ok := allowedMetadataSummaryKeys[k]; !ok {
			continue
		}
		if k == "annotations" {
			if clean := sanitizeAnnotationValue(v); len(clean) > 0 {
				out[k] = clean
			}
			continue
		}
		out[k] = v
	}
	return out
}

func sanitizeAnnotationValue(raw any) map[string]string {
	switch m := raw.(type) {
	case map[string]string:
		return SanitizeAnnotations(m)
	case map[string]any:
		converted := make(map[string]string, len(m))
		for k, v := range m {
			if s, ok := v.(string); ok {
				converted[k] = s
			}
		}
		return SanitizeAnnotations(converted)
	default:
		return nil
	}
}
