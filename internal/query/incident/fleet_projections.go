// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incident

import (
	"strings"
	"time"
)

// FleetPagerDutyServiceRow is the projected service response returned by
// GET /api/v0/incidents/services and FleetEnrichmentSection.
type FleetPagerDutyServiceRow struct {
	ServiceID            string    `json:"service_id"`
	ScopeID              string    `json:"scope_id"`
	EntityKind           string    `json:"entity_kind"`
	Provider             string    `json:"provider"`
	Name                 string    `json:"name"`
	Description          string    `json:"description,omitempty"`
	ServiceType          string    `json:"service_type,omitempty"`
	Status               string    `json:"status,omitempty"`
	AlertCreation        string    `json:"alert_creation,omitempty"`
	DeclaredMatchState   string    `json:"declared_match_state,omitempty"`
	EscalationPolicyID   string    `json:"escalation_policy_id,omitempty"`
	EscalationPolicyName string    `json:"escalation_policy_name,omitempty"`
	TeamIDs              []string  `json:"team_ids"`
	TeamNames            []string  `json:"team_names"`
	SanitizedHTMLURL     string    `json:"sanitized_html_url,omitempty"`
	ObservedAt           time.Time `json:"observed_at"`
}

// FleetEscalationPolicyRow is the projected escalation policy response returned
// by GET /api/v0/incidents/escalation-policies and FleetEnrichmentSection.
type FleetEscalationPolicyRow struct {
	EscalationPolicyID string    `json:"escalation_policy_id"`
	ScopeID            string    `json:"scope_id"`
	Provider           string    `json:"provider"`
	Name               string    `json:"name"`
	Description        string    `json:"description,omitempty"`
	NumLoops           *int      `json:"num_loops,omitempty"`
	ServiceIDs         []string  `json:"service_ids"`
	ServiceNames       []string  `json:"service_names"`
	TeamIDs            []string  `json:"team_ids"`
	TeamNames          []string  `json:"team_names"`
	SanitizedHTMLURL   string    `json:"sanitized_html_url,omitempty"`
	ObservedAt         time.Time `json:"observed_at"`
}

// FleetOnCallResponder is one sanitized active responder shift projected from a
// schedule's metadata_summary. Redaction by construction: only display names,
// user IDs, escalation metadata, and shift timestamps are projected — never
// phone numbers, SMS endpoints, or private email addresses.
type FleetOnCallResponder struct {
	UserID             string `json:"user_id,omitempty"`
	DisplayName        string `json:"display_name,omitempty"`
	EscalationLevel    *int   `json:"escalation_level,omitempty"`
	EscalationPolicyID string `json:"escalation_policy_id,omitempty"`
	Start              string `json:"start,omitempty"`
	End                string `json:"end,omitempty"`
}

// FleetOnCallScheduleRow is the sanitized on-call schedule projection returned
// by GET /api/v0/incidents/oncall and FleetEnrichmentSection.
type FleetOnCallScheduleRow struct {
	ScheduleID          string                 `json:"schedule_id"`
	ScopeID             string                 `json:"scope_id"`
	Provider            string                 `json:"provider"`
	Name                string                 `json:"name"`
	Description         string                 `json:"description,omitempty"`
	TimeZone            string                 `json:"time_zone,omitempty"`
	EscalationPolicyIDs []string               `json:"escalation_policy_ids"`
	CurrentOnCalls      []FleetOnCallResponder `json:"current_on_calls"`
	TeamIDs             []string               `json:"team_ids"`
	TeamNames           []string               `json:"team_names"`
	SanitizedHTMLURL    string                 `json:"sanitized_html_url,omitempty"`
	ObservedAt          time.Time              `json:"observed_at"`
}

// projectPagerDutyServiceRow projects one service/business_service row into its
// sanitized response shape.
func projectPagerDutyServiceRow(r FleetEntityRow) FleetPagerDutyServiceRow {
	serviceID := r.ServiceID
	if serviceID == "" {
		serviceID = r.EntityID
	}
	return FleetPagerDutyServiceRow{
		ServiceID:            serviceID,
		ScopeID:              r.ScopeID,
		EntityKind:           r.EntityKind,
		Provider:             r.Provider,
		Name:                 r.Name,
		Description:          r.Description,
		ServiceType:          r.ServiceType,
		Status:               metadataString(r.MetadataSummary, "status"),
		AlertCreation:        metadataString(r.MetadataSummary, "alert_creation"),
		DeclaredMatchState:   metadataString(r.MetadataSummary, "declared_match_state"),
		EscalationPolicyID:   r.EscalationPolicyID,
		EscalationPolicyName: r.EscalationPolicyName,
		TeamIDs:              nonNilFleetStrings(r.TeamIDs),
		TeamNames:            nonNilFleetStrings(r.TeamNames),
		SanitizedHTMLURL:     r.SanitizedHTMLURL,
		ObservedAt:           r.ObservedAt.UTC(),
	}
}

// projectEscalationPolicyRow projects one escalation_policy row into its
// sanitized response shape.
func projectEscalationPolicyRow(r FleetEntityRow) FleetEscalationPolicyRow {
	policyID := r.EscalationPolicyID
	if policyID == "" {
		policyID = r.EntityID
	}
	serviceIDs := metadataStringSlice(r.MetadataSummary, "service_ids")
	if len(serviceIDs) == 0 && r.ServiceID != "" {
		serviceIDs = []string{r.ServiceID}
	}
	serviceNames := metadataStringSlice(r.MetadataSummary, "service_names")
	if len(serviceNames) == 0 && r.ServiceName != "" {
		serviceNames = []string{r.ServiceName}
	}
	return FleetEscalationPolicyRow{
		EscalationPolicyID: policyID,
		ScopeID:            r.ScopeID,
		Provider:           r.Provider,
		Name:               r.Name,
		Description:        r.Description,
		NumLoops:           metadataIntPtr(r.MetadataSummary, "num_loops"),
		ServiceIDs:         serviceIDs,
		ServiceNames:       serviceNames,
		TeamIDs:            nonNilFleetStrings(r.TeamIDs),
		TeamNames:          nonNilFleetStrings(r.TeamNames),
		SanitizedHTMLURL:   r.SanitizedHTMLURL,
		ObservedAt:         r.ObservedAt.UTC(),
	}
}

// projectOnCallScheduleRow projects one schedule row into its sanitized
// response shape, extracting only allowlisted fields from metadata_summary.
// now is the read-time clock used to drop expired shifts from current_on_calls.
func projectOnCallScheduleRow(r FleetEntityRow, now time.Time) FleetOnCallScheduleRow {
	policyIDs := metadataStringSlice(r.MetadataSummary, "escalation_policy_ids")
	if len(policyIDs) == 0 && r.EscalationPolicyID != "" {
		policyIDs = []string{r.EscalationPolicyID}
	}
	return FleetOnCallScheduleRow{
		ScheduleID:          r.EntityID,
		ScopeID:             r.ScopeID,
		Provider:            r.Provider,
		Name:                r.Name,
		Description:         r.Description,
		TimeZone:            metadataString(r.MetadataSummary, "time_zone"),
		EscalationPolicyIDs: policyIDs,
		CurrentOnCalls:      projectOnCallResponders(r.MetadataSummary, now),
		TeamIDs:             nonNilFleetStrings(r.TeamIDs),
		TeamNames:           nonNilFleetStrings(r.TeamNames),
		SanitizedHTMLURL:    r.SanitizedHTMLURL,
		ObservedAt:          r.ObservedAt.UTC(),
	}
}

// projectOnCallResponders extracts only allowlisted display/shift fields from
// metadata_summary["current_on_calls"], dropping any extraneous contact keys.
//
// It also normalizes at read time so rows persisted by an older reducer heal
// without a reprojection (#13513): shifts whose end is strictly before now are
// not current and are dropped, and shifts that repeat the same responder,
// escalation level, and window are collapsed to their first occurrence. A
// shift with no end, or an end that does not parse as RFC 3339, is kept: the
// read model cannot prove it expired. The result is never nil.
func projectOnCallResponders(summary map[string]any, now time.Time) []FleetOnCallResponder {
	raw, ok := summary["current_on_calls"]
	if !ok || raw == nil {
		return []FleetOnCallResponder{}
	}
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return []FleetOnCallResponder{}
	}
	out := make([]FleetOnCallResponder, 0, len(items))
	seen := make(map[onCallShiftKey]struct{}, len(items))
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		entry := FleetOnCallResponder{
			UserID:             metadataString(m, "user_id"),
			DisplayName:        metadataString(m, "display_name"),
			EscalationLevel:    metadataIntPtr(m, "escalation_level"),
			EscalationPolicyID: metadataString(m, "escalation_policy_id"),
			Start:              metadataString(m, "start"),
			End:                metadataString(m, "end"),
		}
		if entry.UserID == "" && entry.DisplayName == "" && entry.EscalationLevel == nil && entry.EscalationPolicyID == "" && entry.Start == "" && entry.End == "" {
			continue
		}
		if onCallShiftExpired(entry.End, now) {
			continue
		}
		key := newOnCallShiftKey(entry)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, entry)
	}
	return out
}

// onCallShiftKey identifies one responder shift for de-duplication. The
// escalation policy is deliberately not part of the key: PagerDuty reports a
// schedule once per escalation policy that routes to it, so the same person on
// the same level and window arrives as several rows that differ only by policy.
// User identity uses UserID when present and falls back to DisplayName when
// UserID is blank, matching schedule+user+level+window semantics.
type onCallShiftKey struct {
	userKey  string
	level    int
	hasLevel bool
	start    string
	end      string
}

func newOnCallShiftKey(e FleetOnCallResponder) onCallShiftKey {
	userKey := "id:" + e.UserID
	if e.UserID == "" {
		userKey = "name:" + e.DisplayName
	}
	key := onCallShiftKey{
		userKey: userKey,
		start:   canonicalOnCallTimestamp(e.Start),
		end:     canonicalOnCallTimestamp(e.End),
	}
	if e.EscalationLevel != nil {
		key.level = *e.EscalationLevel
		key.hasLevel = true
	}
	return key
}

// canonicalOnCallTimestamp normalizes parseable RFC 3339 timestamps to UTC
// RFC3339Nano for dedupe-key comparison while leaving the projected response
// fields verbatim. Unparseable or empty strings are returned unchanged.
func canonicalOnCallTimestamp(raw string) string {
	if raw == "" {
		return ""
	}
	parsed, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return raw
	}
	return parsed.UTC().Format(time.RFC3339Nano)
}

// onCallShiftExpired reports whether end parses as an RFC 3339 timestamp that
// is strictly before now. A shift ending exactly at now is still current, and
// a zero reference clock disables expiry filtering explicitly.
func onCallShiftExpired(end string, now time.Time) bool {
	if end == "" || now.IsZero() {
		return false
	}
	endAt, err := time.Parse(time.RFC3339Nano, end)
	if err != nil {
		return false
	}
	return endAt.Before(now)
}

func metadataString(m map[string]any, key string) string {
	if len(m) == 0 {
		return ""
	}
	s, ok := m[key].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(s)
}

func metadataIntPtr(m map[string]any, key string) *int {
	if len(m) == 0 {
		return nil
	}
	switch v := m[key].(type) {
	case int:
		n := v
		return &n
	case int64:
		n := int(v)
		return &n
	case float64:
		n := int(v)
		return &n
	default:
		return nil
	}
}

func metadataStringSlice(m map[string]any, key string) []string {
	if len(m) == 0 {
		return []string{}
	}
	switch v := m[key].(type) {
	case []string:
		return cleanFleetIDs(v)
	case []any:
		raw := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				raw = append(raw, s)
			}
		}
		return cleanFleetIDs(raw)
	default:
		return []string{}
	}
}
