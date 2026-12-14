// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// The package-registry PG world's built-in vulnerability-hint arm
// (core #12729). The pinned library's packages list reads, for every
// non-empty page, the active package_registry.vulnerability_hint facts
// of the page's package ids in one statement
// (vulnerability_hints_store.go listPackageVulnerabilityHintsQuery):
// $1 the package ids as a text[] valuer, $2 scoped, $3 the allowed
// scope ids, $4 the per-package LIMIT. It scans (package_id, fact_id,
// schema_version, payload). The arm serves the seeded facts in that
// shape, so the parity legs run the library's real decode, dedupe, and
// cap over a hermetic world.

import (
	"database/sql/driver"
	"fmt"
	"reflect"
	"sort"
)

// packageRegistryHintQueryFragment identifies the hint read.
const packageRegistryHintQueryFragment = "f.fact_kind = 'package_registry.vulnerability_hint'"

// packageRegistryPGHint is one seeded package_registry.vulnerability_hint
// fact as the store scans it.
type packageRegistryPGHint struct {
	FactID        string
	SchemaVersion string
	Payload       string
}

// withHints seeds the active hint facts the world serves per
// package_id and returns the world.
func (w *packageRegistryPGWorld) withHints(hints map[string][]packageRegistryPGHint) *packageRegistryPGWorld {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hints = hints
	return w
}

// hintReadIDs returns the package ids of every hint read so far.
func (w *packageRegistryPGWorld) hintReadIDs() [][]string {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([][]string, len(w.hintReads))
	for i, ids := range w.hintReads {
		out[i] = append([]string(nil), ids...)
	}
	return out
}

// serveHints answers one hint read: the seeded facts of each requested
// package id, package ids ascending, at most $4 per package. A
// malformed argument list fails closed.
func (w *packageRegistryPGWorld) serveHints(args []driver.NamedValue) (driver.Rows, error) {
	if len(args) != 4 {
		return nil, fmt.Errorf("package registry pg fake: hint read has %d args, want 4", len(args))
	}
	ids, err := packageRegistryStringSlice(args[0].Value)
	if err != nil {
		return nil, err
	}
	limit, ok := args[3].Value.(int)
	if !ok || limit <= 0 {
		return nil, fmt.Errorf("package registry pg fake: hint per-package limit %#v, want a positive int", args[3].Value)
	}
	sorted := append([]string(nil), ids...)
	sort.Strings(sorted)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.hintReads = append(w.hintReads, append([]string(nil), ids...))
	var rows [][]driver.Value
	for _, id := range sorted {
		facts := w.hints[id]
		if len(facts) > limit {
			facts = facts[:limit]
		}
		for _, fact := range facts {
			rows = append(rows, []driver.Value{id, fact.FactID, fact.SchemaVersion, []byte(fact.Payload)})
		}
	}
	return &packageRegistryPGRows{cols: []string{"package_id", "fact_id", "schema_version", "payload"}, vals: rows}, nil
}

// packageRegistryStringSlice reads a text[] argument: the store sends
// a pointer to a named []string type (array.Of), which the fake reads
// by kind rather than by the internal type name.
func packageRegistryStringSlice(v any) ([]string, error) {
	rv := reflect.ValueOf(v)
	for rv.IsValid() && rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	if !rv.IsValid() || rv.Kind() != reflect.Slice || rv.Type().Elem().Kind() != reflect.String {
		return nil, fmt.Errorf("package registry pg fake: hint package ids %T, want a string slice", v)
	}
	out := make([]string, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).String()
	}
	return out, nil
}
