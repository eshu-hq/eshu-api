// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/adminwrite"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
)

// TestRemovedRegistryShape pins the frozen registry: 56 DSNs and 56
// ceilings, sorted, deduplicated, every replacement one of the eight
// cohesive variables.
func TestRemovedRegistryShape(t *testing.T) {
	t.Parallel()
	names := RemovedDSNNames()
	if len(names) != 112 {
		t.Fatalf("registry holds %d entries, want 112", len(names))
	}
	dsns, maxes := 0, 0
	validReplacement := map[string]bool{
		ReadDSNEnv: true, ReadMaxConnsEnv: true, AuthWriteDSNEnv: true, AuthWriteMaxConnsEnv: true,
		AdminWriteDSNEnv: true, AdminWriteMaxConnsEnv: true, AuditWriteDSNEnv: true, AuditWriteMaxConnsEnv: true,
	}
	seen := map[string]bool{}
	for _, r := range names {
		if seen[r.Name] {
			t.Errorf("duplicate registry entry %s", r.Name)
		}
		seen[r.Name] = true
		if !validReplacement[r.Replacement] {
			t.Errorf("%s replacement %q is not a cohesive variable", r.Name, r.Replacement)
		}
		if strings.HasSuffix(r.Name, "_MAX_CONNS") != strings.HasSuffix(r.Replacement, "_MAX_CONNS") {
			t.Errorf("%s -> %s mixes DSN and ceiling", r.Name, r.Replacement)
		}
		if strings.HasSuffix(r.Name, "_DSN") {
			dsns++
		} else {
			maxes++
		}
	}
	if dsns != 56 || maxes != 56 {
		t.Fatalf("registry holds %d DSNs and %d ceilings, want 56/56", dsns, maxes)
	}
	if !slices.IsSortedFunc(names, func(a, b RemovedDSN) int { return strings.Compare(a.Name, b.Name) }) {
		t.Fatal("registry must be sorted by name")
	}
	mut := RemovedDSNNames()
	mut[0].Name = "MUTATED"
	if RemovedDSNNames()[0].Name == "MUTATED" {
		t.Fatal("RemovedDSNNames must return a copy")
	}
	// A legacy name can never be a new name (zero collision).
	for _, r := range names {
		if validReplacement[r.Name] {
			t.Errorf("legacy name %s collides with a cohesive variable", r.Name)
		}
	}
}

// TestRemovedRegistryIsComplete censuses the legacy packages: every
// quoted ESHU_API_*_DSN / _MAX_CONNS literal in a non-test internal
// source (the graph reader's Neo4j ceiling excluded), plus the
// dynamically built adminwrite operation and audit names and the
// authwrite pool names, must be in the registry — and nothing else.
// Phase 3 of #889 deletes the legacy packages; this census then
// reduces to the frozen list alone and this test retires with them.
func TestRemovedRegistryIsComplete(t *testing.T) {
	t.Parallel()
	want := map[string]bool{}
	for _, r := range RemovedDSNNames() {
		want[r.Name] = true
	}
	got := map[string]bool{}
	lit := regexp.MustCompile(`"(ESHU_API_[A-Z0-9_]+(?:_DSN|_MAX_CONNS))"`)
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "pgpools" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range lit.FindAllStringSubmatch(string(src), -1) {
			got[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	delete(got, "ESHU_API_GRAPH_READ_MAX_CONNS") // Neo4j, not Postgres
	// The cohesive replacements legitimately appear in migrated
	// callers (l2preflight); they are targets, never legacy sources.
	for _, name := range []string{
		ReadDSNEnv, ReadMaxConnsEnv, AuthWriteDSNEnv, AuthWriteMaxConnsEnv,
		AdminWriteDSNEnv, AdminWriteMaxConnsEnv, AuditWriteDSNEnv, AuditWriteMaxConnsEnv,
	} {
		delete(got, name)
	}
	// The adminread/authread/failureread variables lost their literal
	// sources when Phase 2A (#889) deleted those packages' DSN
	// configs; the registry still refuses them at boot.
	for _, name := range []string{
		"ESHU_API_ADMIN_READ_DSN", "ESHU_API_ADMIN_READ_MAX_CONNS",
		"ESHU_API_AUTH_READ_DSN", "ESHU_API_AUTH_READ_MAX_CONNS",
		"ESHU_API_COLLECTOR_FAILURE_READ_DSN", "ESHU_API_COLLECTOR_FAILURE_READ_MAX_CONNS",
	} {
		got[name] = true
	}
	for _, op := range adminwrite.Operations() {
		got[op.DSNEnv()] = true
		got[op.MaxConnsEnv()] = true
	}
	got[adminwrite.AuditDSNEnv] = true
	got[adminwrite.AuditMaxConnsEnv] = true
	for _, p := range authwrite.All() {
		got[p.DSNEnv()] = true
		got[p.MaxConnsEnv()] = true
	}
	for name := range got {
		if !want[name] {
			t.Errorf("legacy variable %s is missing from the removed registry", name)
		}
	}
	for name := range want {
		if !got[name] {
			t.Errorf("registry variable %s has no legacy source", name)
		}
	}
}

func TestValidateRemovedDSNs(t *testing.T) {
	t.Parallel()
	env := map[string]string{
		"ESHU_API_STATUS_READ_DSN":                    "postgres://u:secretpw@h/db",
		"ESHU_API_AUTH_SESSION_MAX_CONNS":             "9",
		"ESHU_API_ADMIN_WRITE_REPLAY_DSN":             "x",
		"ESHU_API_ADMIN_WRITE_AUDIT_DSN":              "x",
		"ESHU_API_AUTH_AUDIT_DSN":                     "x",
		"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN": "x",
		"ESHU_API_ADMIN_READ_DSN":                     "x",
		"ESHU_API_CLOUD_READ_DSN":                     "   ",
		"ESHU_API_READ_DSN":                           "kept",
	}
	found := ValidateRemovedDSNs(envOf(env))
	byName := map[string]string{}
	for _, f := range found {
		byName[f.Name] = f.Replacement
		if strings.Contains(f.Name+f.Replacement, "secretpw") {
			t.Errorf("finding %+v leaks a value", f)
		}
	}
	expect := map[string]string{
		"ESHU_API_STATUS_READ_DSN":                    ReadDSNEnv,
		"ESHU_API_AUTH_SESSION_MAX_CONNS":             AuthWriteMaxConnsEnv,
		"ESHU_API_ADMIN_WRITE_REPLAY_DSN":             AdminWriteDSNEnv,
		"ESHU_API_ADMIN_WRITE_AUDIT_DSN":              AuditWriteDSNEnv,
		"ESHU_API_AUTH_AUDIT_DSN":                     AuditWriteDSNEnv,
		"ESHU_API_SUPPLY_CHAIN_SUPPRESSION_WRITE_DSN": AdminWriteDSNEnv,
		"ESHU_API_ADMIN_READ_DSN":                     ReadDSNEnv,
	}
	if len(byName) != len(expect) {
		t.Fatalf("found %v, want %v", byName, expect)
	}
	for k, v := range expect {
		if byName[k] != v {
			t.Errorf("%s -> %q, want %q", k, byName[k], v)
		}
	}
	if got := ValidateRemovedDSNs(envOf(nil)); len(got) != 0 {
		t.Fatalf("empty env must find nothing, got %v", got)
	}
	if got := ValidateRemovedDSNs(nil); len(got) != 0 {
		t.Fatalf("process env must find nothing, got %v", got)
	}
}
