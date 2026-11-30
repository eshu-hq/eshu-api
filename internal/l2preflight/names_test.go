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
		"authwrite.AdminReadDSNEnv":        authwrite.AdminReadDSNEnv,
		"authwrite.SessionWriteDSNEnv":     authwrite.SessionWriteDSNEnv,
		"authwrite.IdentityWriteDSNEnv":    authwrite.IdentityWriteDSNEnv,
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
	// The preflight checks every auth library pool DSN: the two G2 pools,
	// the G3 admin_read pool (eshu-hq/eshu-api#556) and the G4
	// session_write pool (eshu-hq/eshu-api#568, rows since #569) and the
	// G5b identity_write pool (row since eshu-hq/eshu-api#582). The G5a
	// identity_login pool (eshu-hq/eshu-api#579) is pending its row until
	// the auth-G5a L1 leaf extends the preflight; it must then leave the
	// pending set. A seventh pool must trip this until its wave adds its row.
	pending := map[authwrite.Pool]bool{authwrite.IdentityLogin: true}
	if got := authwrite.All(); len(got) != 6 || got[2] != authwrite.AdminRead || got[3] != authwrite.SessionWrite ||
		got[4] != authwrite.IdentityLogin || got[5] != authwrite.IdentityWrite {
		t.Errorf("authwrite pools = %v; the preflight checks the five pools above, identity_login is pending its G5a row, and a new pool needs its own flag_dsns row", got)
	}
	for _, pool := range authwrite.All() {
		found := false
		for _, row := range report.Rows {
			found = found || (row.Check == "flag_dsns" && row.Variable == pool.DSNEnv())
		}
		switch {
		case pending[pool] && found:
			t.Errorf("pool %s: a flag_dsns row now checks %s; drop it from the pending set", pool, pool.DSNEnv())
		case !pending[pool] && !found:
			t.Errorf("pool %s: no flag_dsns row checks %s", pool, pool.DSNEnv())
		}
	}
}
