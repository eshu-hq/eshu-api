// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/eshu-hq/eshu-api/api"
	"github.com/eshu-hq/eshu-api/internal/authread"
	"github.com/eshu-hq/eshu-api/internal/authwrite"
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

func TestPreflightNamesMatchTheBoot(t *testing.T) {
	report := check(t, g2Core().object(), g2Dest().object())
	names := map[string]string{
		"api.AuthComputeEnvVar":            api.AuthComputeEnvVar,
		"authread.AuthReadDSNEnv":          authread.AuthReadDSNEnv,
		"authwrite.SessionDSNEnv":          authwrite.SessionDSNEnv,
		"authwrite.AuditDSNEnv":            authwrite.AuditDSNEnv,
		"cmd/eshu-api apiKeyEnvVar":        bootConst(t, "apiKeyEnvVar"),
		"cmd/eshu-api localAuthEnvVar":     bootConst(t, "localAuthEnvVar"),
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
	// The preflight checks the two G2 DSNs. The G3 admin_read pool
	// (eshu-hq/eshu-api#556) has no preflight row until the G3 wave
	// extends the preflight; a fourth pool must trip this too.
	if got := authwrite.All(); len(got) != 3 || got[2] != authwrite.AdminRead {
		t.Errorf("authwrite pools = %v; the preflight checks the two G2 DSNs and admin_read is pending its G3 row", got)
	}
}
