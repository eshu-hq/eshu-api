// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/capabilitycatalog"
	"github.com/eshu-hq/eshu-api/internal/query/capability"
)

// TestCapabilitiesHandlerCompactFieldsMatchFullEntry proves every field the
// compact view keeps has the same value as the corresponding full-view
// (capabilitycatalog.Entry) field, for every catalog entry -- the compact
// projection must be a value-preserving subset, not a lossy rename (#6795
// review finding). The field set to compare is derived from
// capability.CompactEntry's own json tags via reflection, so a field added to
// the compact projection later is covered automatically instead of going
// unchecked.
func TestCapabilitiesHandlerCompactFieldsMatchFullEntry(t *testing.T) {
	t.Parallel()

	catalog, err := capabilitycatalog.Load()
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	limit := len(catalog.Entries)

	compactEnvelope := capabilitiesRequest(t, "/api/v0/capabilities?limit="+strconv.Itoa(limit))
	compactData := compactEnvelope.Data.(map[string]any)
	compactEntries := compactData["capabilities"].([]any)
	if len(compactEntries) != len(catalog.Entries) {
		t.Fatalf("compact page = %d entries, want %d", len(compactEntries), len(catalog.Entries))
	}

	fields := jsonFieldNames(reflect.TypeOf(capability.CompactEntry{}))
	if len(fields) == 0 {
		t.Fatal("no json fields discovered on capability.CompactEntry; reflection helper is broken")
	}

	fullJSON, err := json.Marshal(catalog.Entries)
	if err != nil {
		t.Fatalf("marshal catalog.Entries: %v", err)
	}
	var fullEntries []map[string]any
	if err := json.Unmarshal(fullJSON, &fullEntries); err != nil {
		t.Fatalf("decode full entries: %v", err)
	}
	if len(fullEntries) != len(catalog.Entries) {
		t.Fatalf("decoded full entries = %d, want %d", len(fullEntries), len(catalog.Entries))
	}

	for i, raw := range compactEntries {
		entry := raw.(map[string]any)
		full := fullEntries[i]
		for _, field := range fields {
			gotVal, gotOK := entry[field]
			wantVal, wantOK := full[field]
			if gotOK != wantOK {
				t.Fatalf("entry %d field %q presence = %v, want %v (got=%#v, want=%#v)", i, field, gotOK, wantOK, gotVal, wantVal)
			}
			if !reflect.DeepEqual(gotVal, wantVal) {
				t.Fatalf("entry %d field %q = %#v, want %#v", i, field, gotVal, wantVal)
			}
		}
		if _, ok := entry["profiles"]; ok {
			t.Fatalf("entry %d compact view still carries profiles", i)
		}
		if _, ok := entry["proof_signals"]; ok {
			t.Fatalf("entry %d compact view still carries proof_signals", i)
		}
	}
}

// jsonFieldNames returns the JSON field name for every exported field of t
// (a struct type), in field declaration order, derived from its json tags.
func jsonFieldNames(t reflect.Type) []string {
	names := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		name := strings.Split(t.Field(i).Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		names = append(names, name)
	}
	return names
}

// TestCapabilitiesHandlerFullViewIncludesProfilesAndAuthorization proves
// view=full plus include_authorization=true restores the pre-#6795 shape, so
// console and any other caller of the full detail keeps working via opt-in.
func TestCapabilitiesHandlerFullViewIncludesProfilesAndAuthorization(t *testing.T) {
	t.Parallel()

	envelope := capabilitiesRequest(t, "/api/v0/capabilities?view=full&include_authorization=true&limit=2")
	data := envelope.Data.(map[string]any)

	authorization := data["authorization"].(map[string]any)
	if version, _ := authorization["version"].(string); version == "" {
		t.Fatal("include_authorization=true returned empty authorization catalog")
	}

	capabilities := data["capabilities"].([]any)
	if len(capabilities) == 0 {
		t.Fatal("capabilities page is empty")
	}
	entry := capabilities[0].(map[string]any)
	if _, ok := entry["profiles"]; !ok {
		t.Fatal("view=full entry missing profiles")
	}
}

// jsonSliceFieldPaths returns the JSON path (as a slice of key names) for
// every slice-typed field of t, recursing into nested struct fields. It does
// not recurse into slice-of-struct element types: the default
// (include_authorization=false) response's top-level authorization slices
// are always empty by construction, so there are no elements to inspect.
func jsonSliceFieldPaths(t reflect.Type, prefix []string) [][]string {
	var paths [][]string
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		name := strings.Split(field.Tag.Get("json"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		path := append(append([]string{}, prefix...), name)
		switch field.Type.Kind() {
		case reflect.Slice:
			paths = append(paths, path)
		case reflect.Struct:
			paths = append(paths, jsonSliceFieldPaths(field.Type, path)...)
		}
	}
	return paths
}

// lookupJSONPath walks m following path's keys through nested
// map[string]any values, returning the value at that path and whether every
// segment was present.
func lookupJSONPath(m map[string]any, path []string) (any, bool) {
	var cur any = m
	for _, key := range path {
		asMap, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		cur, ok = asMap[key]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// TestCapabilitiesHandlerDefaultAuthorizationArraysAreNeverNull proves that
// when include_authorization is false the top-level authorization catalog's
// array fields -- including nested ones like bootstrap_owner.delegable_roles
// -- are non-nil empty JSON arrays, not null, matching the OpenAPI fragment's
// non-nullable array declarations (#6795 review finding). The field set to
// check is derived from capabilitycatalog.AuthorizationCatalog's own json
// tags via reflection, so a field added there later is covered automatically
// instead of silently regressing to null.
func TestCapabilitiesHandlerDefaultAuthorizationArraysAreNeverNull(t *testing.T) {
	t.Parallel()

	body := capabilitiesRawBody(t, "/api/v0/capabilities")
	var envelope struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("decode envelope: %v", err)
	}
	authorization, ok := envelope.Data["authorization"].(map[string]any)
	if !ok {
		t.Fatalf("authorization field missing or wrong type: %#v", envelope.Data["authorization"])
	}

	paths := jsonSliceFieldPaths(reflect.TypeOf(capabilitycatalog.AuthorizationCatalog{}), nil)
	if len(paths) == 0 {
		t.Fatal("no slice fields discovered on AuthorizationCatalog; reflection helper is broken")
	}
	for _, path := range paths {
		value, ok := lookupJSONPath(authorization, path)
		joined := "authorization." + strings.Join(path, ".")
		if !ok {
			t.Fatalf("%s missing from default response", joined)
		}
		if value == nil {
			t.Fatalf("%s is null, want a non-nil empty array", joined)
		}
		if _, isArray := value.([]any); !isArray {
			t.Fatalf("%s = %#v (%T), want a JSON array", joined, value, value)
		}
	}
}

// TestCapabilitiesHandlerNextOffsetIsNilWhenNotTruncated proves next_offset
// is present-but-null on the last page, not merely absent, so a caller can
// always rely on the key existing.
func TestCapabilitiesHandlerNextOffsetIsNilWhenNotTruncated(t *testing.T) {
	t.Parallel()

	catalog, err := capabilitycatalog.Load()
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	envelope := capabilitiesRequest(t, "/api/v0/capabilities?limit="+strconv.Itoa(len(catalog.Entries)))
	data := envelope.Data.(map[string]any)
	if truncated, _ := data["truncated"].(bool); truncated {
		t.Fatal("page truncated with limit == catalog size, want complete page")
	}
	if _, exists := data["next_offset"]; !exists {
		t.Fatal("next_offset key missing, want present (null)")
	}
	if data["next_offset"] != nil {
		t.Fatalf("next_offset = %#v, want nil", data["next_offset"])
	}
}
