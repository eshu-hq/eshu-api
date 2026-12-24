// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
)

// bootConst reads the string value of an unexported const in cmd/eshu-api,
// so a rename on the boot side fails here instead of leaving the preflight
// checking a variable the binary no longer reads.
func bootConst(t *testing.T, name string) string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "cmd", "eshu-api", "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("cmd/eshu-api sources: %v (%d files)", err, len(files))
	}
	re := regexp.MustCompile(`(?m)^const ` + regexp.QuoteMeta(name) + ` = "([^"]+)"$`)
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if m := re.FindSubmatch(src); m != nil {
			return string(m[1])
		}
	}
	t.Fatalf("const %s not found in cmd/eshu-api", name)
	return ""
}

// TestPreflightNamesMatchTheBoot pins the preflight's stdlib-only
// copies to the boot constants. Since #889 the checked DSNs are the
// cohesive pgpools variables: the read and auth writer DSNs carry
// auth_dsns rows (the latter also the egress_policy row), and the
// optional audit DSN carries its optional row. The admin writer DSN
// is pinned as a literal only: admin mutations are not part of auth
// L2 enablement, so it deliberately has no preflight row. No row
// may name a retired per-lane DSN.
func TestPreflightNamesMatchTheBoot(t *testing.T) {
	report := check(t, g2Core().object(), g2Dest().object())
	names := map[string]string{
		"pgpools.ReadDSNEnv":               pgpools.ReadDSNEnv,
		"pgpools.AuthWriteDSNEnv":          pgpools.AuthWriteDSNEnv,
		"pgpools.AuditWriteDSNEnv":         pgpools.AuditWriteDSNEnv,
		"cmd/eshu-api apiKeyEnvVar":        bootConst(t, "apiKeyEnvVar"),
		"cmd/eshu-api oidcBearerAudience":  bootConst(t, "oidcBearerAudienceEnv"),
		"cmd/eshu-api scopedTokensFileEnv": bootConst(t, "scopedTokensFileEnv"),
	}
	for where, name := range names {
		found := false
		for _, row := range report.Rows {
			if row.Variable == name {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%s = %q: no preflight row checks it", where, name)
		}
	}
	if pgpools.AdminWriteDSNEnv != "ESHU_API_ADMIN_WRITE_DSN" {
		t.Errorf("pgpools.AdminWriteDSNEnv = %q, want the cohesive literal", pgpools.AdminWriteDSNEnv)
	}
	for _, row := range report.Rows {
		if row.Variable == pgpools.AdminWriteDSNEnv {
			t.Errorf("admin writer DSN has a preflight row %+v; it is not part of auth L2", row)
		}
		for _, legacy := range pgpools.RemovedDSNNames() {
			if row.Variable == legacy.Name {
				t.Errorf("row %+v checks retired variable %s", row, legacy.Name)
			}
		}
	}
}
