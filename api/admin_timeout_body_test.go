// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestStripAdminTimeoutField pins the body the dead-letters,
// input-invalid-facts, and poisoned-links lanes hand the pinned apilib:
// every member encoding/json binds to core's timeout_ms goes (any key
// case), every other member stays, and a body that is not exactly one
// JSON object comes back byte for byte so apilib renders its canonical
// 400 for it.
func TestStripAdminTimeoutField(t *testing.T) {
	t.Parallel()
	objectCases := []struct {
		name string
		in   string
		want map[string]any
	}{
		{"strips timeout_ms", `{"limit":10,"timeout_ms":5000}`, map[string]any{"limit": float64(10)}},
		{"strips any key case", `{"limit":10,"Timeout_MS":5000,"TIMEOUT_MS":1}`, map[string]any{"limit": float64(10)}},
		{
			"keeps unknown members for apilib to reject", `{"limit":10,"timeout_ms":5000,"bogus":true}`,
			map[string]any{"limit": float64(10), "bogus": true},
		},
		{
			"keeps selectors", `{"status":" poisoned ","scope_id":" s1 ","cursor":" c1 ","limit":10,"timeout_ms":5000}`,
			map[string]any{"status": " poisoned ", "scope_id": " s1 ", "cursor": " c1 ", "limit": float64(10)},
		},
		{"only timeout_ms", `{"timeout_ms":5000}`, map[string]any{}},
	}
	for _, tc := range objectCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := stripAdminTimeoutField([]byte(tc.in))
			var got map[string]any
			if err := json.Unmarshal(out, &got); err != nil {
				t.Fatalf("stripped body %q is not JSON: %v", out, err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("stripped body = %v, want %v", got, tc.want)
			}
		})
	}

	unchanged := []struct{ name, in string }{
		{"no timeout member", `{"limit":10, "scope_id":"s1"}`},
		{"trailing data", `{"limit":10,"timeout_ms":5000} {"x":1}`},
		{"not an object", `[{"timeout_ms":5000}]`},
		{"null", `null`},
		{"malformed", `{"limit":`},
		{"empty", ``},
		{"nested timeout is not top-level", `{"limit":10,"filter":{"timeout_ms":5}}`},
	}
	for _, tc := range unchanged {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if out := stripAdminTimeoutField([]byte(tc.in)); string(out) != tc.in {
				t.Fatalf("body %q rewritten to %q, want it unchanged", tc.in, out)
			}
		})
	}
}
