// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package openapi

import (
	"strings"
	"testing"
)

// D7 admin-four spec proof (Refs eshu-hq/eshu#9669, part of #6707;
// re-pinned to eshu-hq/eshu#11783 by eshu-hq/eshu-api#535). The D7 lane
// ports the four lane entries (AdminD7: the reindex, dead-letter, skip,
// and backfill POSTs) into the served document. The reindex entry
// deliberately diverges from the coreserve v0.9.22 pin for
// eshu-hq/eshu#13594 (scope is required with no workspace default,
// matching decodeReindexRequest); these spec_d7 tests and
// spec_snapshot.json pin the served assembly.
//
// New $refs the D7 lane introduces beyond the existing components
// block: none. The four entries name the versioned response $refs
// (BadRequest, Conflict, InternalError, ServiceUnavailable) and the
// ErrorResponse schema every lane already carries. The generic
// TestSpec_LocalRefsResolve covers them without edits.

// TestSpec_ServesD7Families pins the native-spec contract for the D7
// admin-four family: the assembled document is valid JSON and carries
// the four fragment path keys with their pinned summaries (the
// fragment has no operationIds, like the admin-recovery fragment), and
// exactly the one POST method each fragment entry documents.
func TestSpec_ServesD7Families(t *testing.T) {
	t.Parallel()

	served := decodePaths(t, Spec())
	for path, wantSummary := range map[string]string{
		"/api/v0/admin/backfill":    "Request a backfill",
		"/api/v0/admin/dead-letter": "Dead-letter work items",
		"/api/v0/admin/reindex":     "Request a fleet-wide or per-repository reindex",
		"/api/v0/admin/skip":        "Skip repository work items",
	} {
		item, ok := served[path].(map[string]any)
		if !ok {
			t.Errorf("paths lacks %s: %v", path, keys(served))
			continue
		}
		if len(item) != 1 {
			t.Errorf("%s serves %d methods, want exactly the one the fragment documents", path, len(item))
			continue
		}
		op, _ := item["post"].(map[string]any)
		if got := op["summary"]; got != wantSummary {
			t.Errorf("%s post summary = %v, want %q", path, got, wantSummary)
		}
		if _, hasOpID := op["operationId"]; hasOpID {
			t.Errorf("%s post carries operationId %v, want none (the pinned fragment has none)", path, op["operationId"])
		}
	}
}

// TestSpec_D7FamilySectionMatchesFragment pins lossless assembly for
// the D7 keys: the served path objects equal the ported fragment's
// parsed path objects (including the deliberate eshu-hq/eshu#13594
// divergence on /api/v0/admin/reindex), and together with the other
// spec_d7 tests and spec_snapshot.json pin the served assembly.
func TestSpec_D7FamilySectionMatchesFragment(t *testing.T) {
	t.Parallel()

	served := decodePaths(t, Spec())
	fragment := decodePaths(t, `{"paths": {`+familyPaths()+`  }}`)

	for _, path := range []string{
		"/api/v0/admin/backfill",
		"/api/v0/admin/dead-letter",
		"/api/v0/admin/reindex",
		"/api/v0/admin/skip",
	} {
		want, ok := fragment[path]
		if !ok {
			t.Fatalf("fragment lacks %s", path)
		}
		got, ok := served[path]
		if !ok {
			t.Fatalf("served spec lacks %s", path)
		}
		if !jsonEqual(got, want) {
			t.Errorf("served %s differs from the ported fragment", path)
		}
	}
}

// d7SuccessCodes maps each D7 path to the status code of its success
// response.
var d7SuccessCodes = map[string]string{
	"/api/v0/admin/backfill":    "200",
	"/api/v0/admin/dead-letter": "200",
	"/api/v0/admin/reindex":     "202",
	"/api/v0/admin/skip":        "200",
}

// TestSpec_D7DocumentsIdempotencyKey pins the keyed contract on each of
// the four served D7 operations: exactly one parameter, the optional
// Idempotency-Key header of 1 to 255 visible ASCII characters; a 409
// for a key conflict; and the idempotency_key and duplicate success
// properties, both optional because a keyless request carries neither.
func TestSpec_D7DocumentsIdempotencyKey(t *testing.T) {
	t.Parallel()

	served := decodePaths(t, Spec())
	for path, code := range d7SuccessCodes {
		item, _ := served[path].(map[string]any)
		op, ok := item["post"].(map[string]any)
		if !ok {
			t.Errorf("served spec lacks POST %s", path)
			continue
		}

		params, _ := op["parameters"].([]any)
		if len(params) != 1 {
			t.Errorf("%s documents %d parameters, want exactly the Idempotency-Key header", path, len(params))
		} else {
			param, _ := params[0].(map[string]any)
			schema, _ := param["schema"].(map[string]any)
			if param["name"] != "Idempotency-Key" || param["in"] != "header" || param["required"] != false {
				t.Errorf("%s parameter = %v %v required=%v, want optional header Idempotency-Key", path, param["name"], param["in"], param["required"])
			}
			if schema["type"] != "string" || schema["minLength"] != float64(1) || schema["maxLength"] != float64(255) || schema["pattern"] != "^[!-~]+$" {
				t.Errorf("%s Idempotency-Key schema = %v, want string 1..255 matching ^[!-~]+$", path, schema)
			}
		}

		responses, _ := op["responses"].(map[string]any)
		if _, ok := responses["409"]; !ok {
			t.Errorf("%s documents no 409 for an Idempotency-Key conflict", path)
		}

		success, _ := responses[code].(map[string]any)
		content, _ := success["content"].(map[string]any)
		media, _ := content["application/json"].(map[string]any)
		schema, _ := media["schema"].(map[string]any)
		props, _ := schema["properties"].(map[string]any)
		required, _ := schema["required"].([]any)
		for _, field := range []string{"idempotency_key", "duplicate"} {
			if _, ok := props[field]; !ok {
				t.Errorf("%s %s schema lacks property %s", path, code, field)
			}
			for _, name := range required {
				if name == field {
					t.Errorf("%s %s schema requires %s, want it optional (keyless requests omit it)", path, code, field)
				}
			}
		}
	}
}

// TestSpec_D7ReindexRequiresExplicitScope pins the #13594 contract on the
// served reindex entry: scope is required, carries no default, and the
// description never calls workspace the default, matching
// decodeReindexRequest's "scope is required" refusal.
func TestSpec_D7ReindexRequiresExplicitScope(t *testing.T) {
	t.Parallel()

	served := decodePaths(t, Spec())
	item, _ := served["/api/v0/admin/reindex"].(map[string]any)
	op, _ := item["post"].(map[string]any)
	desc, _ := op["description"].(string)
	if strings.Contains(desc, "scope workspace (the default)") {
		t.Errorf("reindex description still calls workspace the default")
	}
	if !strings.Contains(desc, "Scope is required") {
		t.Errorf("reindex description does not state %q: %q", "Scope is required", desc)
	}
	body, _ := op["requestBody"].(map[string]any)
	content, _ := body["content"].(map[string]any)
	media, _ := content["application/json"].(map[string]any)
	schema, _ := media["schema"].(map[string]any)
	required, _ := schema["required"].([]any)
	found := false
	for _, name := range required {
		if name == "scope" {
			found = true
		}
	}
	if !found {
		t.Errorf("reindex request schema required = %v, want it to contain scope", required)
	}
	props, _ := schema["properties"].(map[string]any)
	scope, _ := props["scope"].(map[string]any)
	if _, hasDefault := scope["default"]; hasDefault {
		t.Errorf("reindex scope property still carries a default: %v", scope)
	}
}
