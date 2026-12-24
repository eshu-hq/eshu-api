// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package status

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestAnswerNarrationOpenAPIFragment_StandaloneLocalStatusPosture verifies
// that the AnswerNarration path fragment parses cleanly, preserves the GET
// /api/v0/status/answer-narration contract, omits removed compute-flag and
// relay-era phrasing, and documents the standalone local status compute
// posture (#888).
func TestAnswerNarrationOpenAPIFragment_StandaloneLocalStatusPosture(t *testing.T) {
	t.Parallel()

	raw := "{" + strings.TrimRight(strings.TrimSpace(AnswerNarration), ",") + "}"
	var parsed map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		t.Fatalf("unmarshal status AnswerNarration fragment: %v", err)
	}
	getOp, ok := parsed["/api/v0/status/answer-narration"]["get"]
	if !ok {
		t.Fatal("missing GET /api/v0/status/answer-narration operation")
	}
	if opID, _ := getOp["operationId"].(string); opID != "getAnswerNarrationStatus" {
		t.Errorf("operationId = %q, want %q", opID, "getAnswerNarrationStatus")
	}
	if scoped, ok := getOp["x-scoped-token-support"].(bool); !ok || !scoped {
		t.Errorf("x-scoped-token-support = %v, want true", getOp["x-scoped-token-support"])
	}

	desc, ok := getOp["description"].(string)
	if !ok || desc == "" {
		t.Fatal("missing or empty GET /api/v0/status/answer-narration description")
	}
	for _, forbidden := range []string{
		"ESHU_API_STATUS_COMPUTE",
		"forward path",
		"flag-on",
		"core origin",
	} {
		if strings.Contains(desc, forbidden) {
			t.Errorf("AnswerNarration description contains removed reference %q: %s", forbidden, desc)
		}
	}
	for _, required := range []string{
		"Callers are served in-process from the locally built NarrationPosture without touching PostgreSQL or Neo4j.",
		"a 503 without Retry-After means a configuration state: the local status lane is not configured on this API instance.",
	} {
		if !strings.Contains(desc, required) {
			t.Errorf("AnswerNarration description missing standalone local status posture %q: %s", required, desc)
		}
	}
}
