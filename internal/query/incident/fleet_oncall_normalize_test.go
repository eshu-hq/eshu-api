// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package incident

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// oncallNormalizeNow is the fixed clock every on-call normalization test uses
// so expiry decisions never depend on wall time.
var oncallNormalizeNow = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

func oncallShift(user string, level float64, start, end string) any {
	m := map[string]any{
		"user_id":              user,
		"display_name":         "Responder " + user,
		"escalation_level":     level,
		"escalation_policy_id": "PEP1",
	}
	if start != "" {
		m["start"] = start
	}
	if end != "" {
		m["end"] = end
	}
	return m
}

// TestProjectOnCallRespondersDeduplicatesIdenticalShifts pins the #13513
// evidence: the same L1 responder listed twice with an identical end time
// (PagerDuty returns one row per escalation policy that routes to a schedule)
// must project once, in first-seen order.
func TestProjectOnCallRespondersDeduplicatesIdenticalShifts(t *testing.T) {
	t.Parallel()

	end := "2026-12-29T09:00:00Z"
	dup := oncallShift("U1", 1, "2026-12-28T09:00:00Z", end).(map[string]any)
	dupOtherPolicy := map[string]any{}
	for k, v := range dup {
		dupOtherPolicy[k] = v
	}
	dupOtherPolicy["escalation_policy_id"] = "PEP2"

	got := projectOnCallResponders(map[string]any{"current_on_calls": []any{
		dup,
		oncallShift("U2", 2, "2026-12-28T09:00:00Z", end),
		dupOtherPolicy,
		dup,
	}}, oncallNormalizeNow)

	if len(got) != 2 {
		t.Fatalf("len = %d, want 2 (U1 L1 once, U2 L2 once): %+v", len(got), got)
	}
	if got[0].UserID != "U1" || got[1].UserID != "U2" {
		t.Fatalf("order = %q,%q, want U1,U2 (first-seen order)", got[0].UserID, got[1].UserID)
	}
	if got[0].EscalationPolicyID != "PEP1" {
		t.Fatalf("kept policy = %q, want first-seen PEP1", got[0].EscalationPolicyID)
	}
}

// TestProjectOnCallRespondersKeepsDistinctWindowsAndLevels guards against
// over-deduplication: a different level, window, or user is a different shift.
func TestProjectOnCallRespondersKeepsDistinctWindowsAndLevels(t *testing.T) {
	t.Parallel()

	got := projectOnCallResponders(map[string]any{"current_on_calls": []any{
		oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
		oncallShift("U1", 2, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
		oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-30T09:00:00Z"),
		oncallShift("U1", 1, "2026-12-27T09:00:00Z", "2026-12-29T09:00:00Z"),
		oncallShift("U3", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
	}}, oncallNormalizeNow)
	if len(got) != 5 {
		t.Fatalf("len = %d, want 5 distinct shifts: %+v", len(got), got)
	}
}

// TestProjectOnCallRespondersDropsExpiredShifts pins the other #13513
// symptom: shifts that ended 7 days ago are not "current" responders.
func TestProjectOnCallRespondersDropsExpiredShifts(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		end      string
		wantKept bool
	}{
		{"expired seven days ago", "2026-12-21T09:00:00Z", false},
		{"expired one second ago", "2026-12-28T11:59:59Z", false},
		{"expired fractional seconds", "2026-12-28T11:59:59.999999999Z", false},
		{"ends exactly now", "2026-12-28T12:00:00Z", true},
		{"ends in the future", "2026-12-29T09:00:00Z", true},
		{"future with offset", "2026-12-28T08:00:00-05:00", true},
		{"expired with offset", "2026-12-28T06:00:00-05:00", false},
		{"open ended (no end)", "", true},
		{"unparseable end is not provably expired", "next tuesday", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := projectOnCallResponders(map[string]any{"current_on_calls": []any{
				oncallShift("U1", 1, "2026-12-14T09:00:00Z", tc.end),
			}}, oncallNormalizeNow)
			if kept := len(got) == 1; kept != tc.wantKept {
				t.Fatalf("end=%q kept=%v, want %v (rows=%+v)", tc.end, kept, tc.wantKept, got)
			}
		})
	}
}

// TestProjectOnCallRespondersAllExpiredIsEmptyArray keeps the JSON contract:
// current_on_calls is `[]`, never null, when every shift has expired.
func TestProjectOnCallRespondersAllExpiredIsEmptyArray(t *testing.T) {
	t.Parallel()

	got := projectOnCallResponders(map[string]any{"current_on_calls": []any{
		oncallShift("U1", 1, "2026-12-14T09:00:00Z", "2026-12-21T09:00:00Z"),
	}}, oncallNormalizeNow)
	if got == nil || len(got) != 0 {
		t.Fatalf("got = %#v, want non-nil empty slice", got)
	}
}

// TestFleetHandlerOnCallHealsPersistedRows proves the read path normalizes
// rows already persisted by the old reducer, through the HTTP handler and an
// injected clock.
func TestFleetHandlerOnCallHealsPersistedRows(t *testing.T) {
	t.Parallel()

	store := &fakeFleetStore{entities: []FleetEntityRow{{
		ScopeID: "pd:prod", EntityKind: FleetEntityKindSchedule, EntityID: "PSCH1",
		Provider: "pagerduty", Name: "Primary", TeamIDs: []string{}, TeamNames: []string{},
		MetadataSummary: map[string]any{"current_on_calls": []any{
			oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
			oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
			oncallShift("U9", 1, "2026-12-14T09:00:00Z", "2026-12-21T09:00:00Z"),
			oncallShift("U4", 2, "2026-12-28T09:00:00Z", ""),
		}},
		ObservedAt: oncallNormalizeNow,
	}}}
	h := &FleetHandler{Store: store, Now: func() time.Time { return oncallNormalizeNow }}
	w, body := serveFleet(t, h, "/api/v0/incidents/oncall?schedule_id=PSCH1", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
	}
	schedules := body["data"].(map[string]any)["schedules"].([]any)
	onCalls := schedules[0].(map[string]any)["current_on_calls"].([]any)
	if len(onCalls) != 2 {
		t.Fatalf("current_on_calls = %#v, want U1 once and open-ended U4", onCalls)
	}
	if onCalls[0].(map[string]any)["user_id"] != "U1" || onCalls[1].(map[string]any)["user_id"] != "U4" {
		t.Fatalf("current_on_calls = %#v, want U1 then U4", onCalls)
	}
}

// TestFleetEnricherOnCallHealsPersistedRows covers the second read path that
// projects schedules (incident/service/repository enrichment).
func TestFleetEnricherOnCallHealsPersistedRows(t *testing.T) {
	t.Parallel()

	store := &fakeFleetStore{entities: []FleetEntityRow{{
		ScopeID: "pd:prod", EntityKind: FleetEntityKindSchedule, EntityID: "PSCH1",
		Provider: "pagerduty", Name: "Primary", TeamIDs: []string{}, TeamNames: []string{},
		MetadataSummary: map[string]any{"current_on_calls": []any{
			oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
			oncallShift("U1", 1, "2026-12-28T09:00:00Z", "2026-12-29T09:00:00Z"),
			oncallShift("U9", 1, "2026-12-14T09:00:00Z", "2026-12-21T09:00:00Z"),
		}},
		ObservedAt: oncallNormalizeNow,
	}}}
	e := FleetEnricher{Store: store, Now: func() time.Time { return oncallNormalizeNow }}
	rows, _, err := e.lookupBoundSchedules(context.Background(), []string{"PSCH1"}, nil, FleetGrant{AllScopes: true})
	if err != nil {
		t.Fatalf("lookupBoundSchedules: %v", err)
	}
	if len(rows) != 1 || len(rows[0].CurrentOnCalls) != 1 || rows[0].CurrentOnCalls[0].UserID != "U1" {
		t.Fatalf("rows = %+v, want one schedule with U1 only", rows)
	}
}

// TestProjectOnCallRespondersCanonicalizesUserAndTimestampKeys verifies that
// duplicate rows for the same user_id collapse even if display_name or RFC 3339
// timezone offset representation differs, while distinct no-ID display names
// stay separate and a zero reference clock disables expiry filtering.
func TestProjectOnCallRespondersCanonicalizesUserAndTimestampKeys(t *testing.T) {
	t.Parallel()

	first := map[string]any{
		"user_id":              "U1",
		"display_name":         "Alice",
		"escalation_level":     float64(1),
		"escalation_policy_id": "PEP1",
		"start":                "2026-12-28T09:00:00Z",
		"end":                  "2026-12-29T09:00:00Z",
	}
	sameUserDifferentNameAndOffset := map[string]any{
		"user_id":              "U1",
		"display_name":         "Alice Smith",
		"escalation_level":     float64(1),
		"escalation_policy_id": "PEP2",
		"start":                "2026-12-28T04:00:00-05:00",
		"end":                  "2026-12-29T09:00:00+00:00",
	}
	noIDOne := map[string]any{
		"display_name":     "On-Call A",
		"escalation_level": float64(1),
		"start":            "2026-12-28T09:00:00Z",
		"end":              "2026-12-29T09:00:00Z",
	}
	noIDTwo := map[string]any{
		"display_name":     "On-Call B",
		"escalation_level": float64(1),
		"start":            "2026-12-28T09:00:00Z",
		"end":              "2026-12-29T09:00:00Z",
	}

	got := projectOnCallResponders(map[string]any{
		"current_on_calls": []any{first, sameUserDifferentNameAndOffset, noIDOne, noIDTwo},
	}, oncallNormalizeNow)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3 (U1 once + two distinct no-ID names): %+v", len(got), got)
	}
	if got[0].Start != "2026-12-28T09:00:00Z" || got[0].DisplayName != "Alice" {
		t.Fatalf("first projected row = %+v, want verbatim first occurrence", got[0])
	}

	// Zero reference clock explicitly skips expiry filtering.
	expiredOnly := projectOnCallResponders(map[string]any{
		"current_on_calls": []any{oncallShift("U9", 1, "2026-12-14T09:00:00Z", "2026-12-21T09:00:00Z")},
	}, time.Time{})
	if len(expiredOnly) != 1 {
		t.Fatalf("zero now len = %d, want 1", len(expiredOnly))
	}
}

// TestFleetNowDefaultsToWallClock keeps the zero value usable in production
// wiring where no clock is injected.
func TestFleetNowDefaultsToWallClock(t *testing.T) {
	t.Parallel()

	before := time.Now().UTC()
	got := (&FleetHandler{}).now()
	if got.Before(before) || got.Location() != time.UTC {
		t.Fatalf("handler default clock = %v, want UTC wall clock >= %v", got, before)
	}
	got = FleetEnricher{}.now()
	if got.Before(before) || got.Location() != time.UTC {
		t.Fatalf("enricher default clock = %v, want UTC wall clock >= %v", got, before)
	}
}
