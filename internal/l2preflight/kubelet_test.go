// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"testing"

	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

// The kubelet skips an optional configMapKeyRef whose key the ConfigMap
// lacks (makeEnvironmentVariables `continue`s before writing tmpEnv), so an
// earlier env entry or an envFrom source keeps the variable.
func TestPreflightOptionalMissingKeyFallsThrough(t *testing.T) {
	skip := configMapKey("ESHU_AUTH_RESOURCE_URI", "plain", "nokey", true)
	cases := map[string]struct {
		env, envFrom []any
		data         map[string]string
		want         lp.Result
	}{
		"over an envFrom configmap that sets it": {
			env: []any{skip}, envFrom: []any{envFromConfigMap("plain", "")},
			data: map[string]string{"ESHU_AUTH_RESOURCE_URI": "https://x"}, want: lp.Fail,
		},
		"over an earlier literal": {
			env:  []any{lit("ESHU_AUTH_RESOURCE_URI", "https://x"), skip},
			data: map[string]string{}, want: lp.Fail,
		},
		"with nothing earlier": {
			env: []any{skip}, data: map[string]string{}, want: lp.Pass,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core := g2Core()
			core.env = append(core.env, tc.env...)
			core.envFrom = tc.envFrom
			report := checkKinds(t, core, g2Dest(), configMap("plain", "ns-a", tc.data))
			row := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore)
			if row.Result != tc.want {
				t.Errorf("row = %+v, want %s", row, tc.want)
			}
		})
	}
	t.Run("a skipped flag keeps the earlier literal", func(t *testing.T) {
		dest := g2Dest()
		dest.env = append(dest.env, configMapKey("ESHU_API_AUTH_COMPUTE", "plain", "nokey", true))
		report := checkKinds(t, g2Core(), dest, configMap("plain", "ns-a", map[string]string{}))
		row := resultOf(t, report, lp.CheckFlagDSNs, "ESHU_API_AUTH_COMPUTE", lp.SideDest)
		if row.Result != lp.Pass || row.Reason != "on" || row.Source != lp.SourceLiteral {
			t.Errorf("row = %+v, want PASS on from the literal", row)
		}
	})
}

// The kubelet expands $(VAR) in a non-empty literal against envFrom and
// earlier env entries (expansion.Expand); the preflight does not, so a
// value that depends on a reference is undecided, never PASS.
func TestPreflightLiteralReferencesAreUnknown(t *testing.T) {
	t.Run("a flag set by reference", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{lit("FLAG", "true"), lit("ESHU_API_AUTH_COMPUTE", "$(FLAG)"), secretKey("ESHU_API_KEY", "key-secret", "key")}
		report := checkKinds(t, g2Core(), dest)
		if row := resultOf(t, report, lp.CheckFlagDSNs, "ESHU_API_AUTH_COMPUTE", lp.SideDest); row.Result != lp.Unknown {
			t.Errorf("flag row = %+v, want UNKNOWN", row)
		}
		if v := report.Verdict(); v == lp.Pass {
			t.Errorf("verdict = %s, want not PASS", v)
		}
	})
	t.Run("local auth set by reference beside a G2 DSN", func(t *testing.T) {
		dest := g2Dest()
		dest.env = append(dest.env, lit("ESHU_LOCAL_AUTH", "$(X)"))
		report := checkKinds(t, g2Core(), dest)
		if row := resultOf(t, report, lp.CheckLocalAuth, "ESHU_LOCAL_AUTH", lp.SideDest); row.Result != lp.Unknown {
			t.Errorf("local auth row = %+v, want UNKNOWN", row)
		}
		if v := report.Verdict(); v == lp.Pass {
			t.Errorf("verdict = %s, want not PASS", v)
		}
	})
	cases := map[string]struct {
		check, variable string
		value           string
		want            lp.Result
		reason          string
	}{
		"an escaped reference is a plain literal": {
			check: lp.CheckFlagDSNs, variable: "ESHU_API_AUTH_COMPUTE", value: "$$(FLAG)", want: lp.Pass, reason: "off",
		},
		"an unclosed reference is a plain literal": {
			check: lp.CheckFlagDSNs, variable: "ESHU_API_AUTH_COMPUTE", value: "$(FLAG", want: lp.Pass, reason: "off",
		},
		"a DSN with fixed text around a reference is set": {
			check: lp.CheckFlagDSNs, variable: "ESHU_API_AUTH_READ_DSN", value: "postgres://$(USER)@db/eshu", want: lp.Pass, reason: "set",
		},
		"a DSN that is only a reference is undecided": {
			check: lp.CheckFlagDSNs, variable: "ESHU_API_AUTH_READ_DSN", value: " $(DSN) ", want: lp.Unknown, reason: "presence_unknown",
		},
		"a shared key that is only a reference is undecided": {
			check: lp.CheckAPIKey, variable: "ESHU_API_KEY", value: "$(KEY)", want: lp.Unknown, reason: "value_unknown",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			dest := g2Dest()
			dest.env = append(dest.env, lit(tc.variable, tc.value))
			row := resultOf(t, checkKinds(t, g2Core(), dest), tc.check, tc.variable, lp.SideDest)
			if row.Result != tc.want || row.Reason != tc.reason {
				t.Errorf("row = %+v, want %s %s", row, tc.want, tc.reason)
			}
		})
	}
	t.Run("a scoped-token path built by reference", func(t *testing.T) {
		core, dest := g2Core(), g2Dest()
		for _, w := range []*workload{&core, &dest} {
			w.env = append(w.env, lit(tokensVar, "$(DIR)/tokens.json"))
			w.mounts = []any{mount("t", "/etc/tokens", "")}
			w.volumes = []any{secretVolume("t", "tok")}
		}
		row := resultOf(t, checkKinds(t, core, dest), lp.CheckScopedTokensFile, tokensVar, lp.SideDest)
		if row.Result != lp.Unknown || row.Reason != "path_unknown" {
			t.Errorf("row = %+v, want UNKNOWN path_unknown", row)
		}
	})
}

// A required configMapKeyRef whose ConfigMap is not in the render is a
// value the render never shows: the DSN row must be UNKNOWN, never PASS
// (the tool exists to stop the flag-without-DSNs upgrade trap).
func TestPreflightDSNFromAbsentConfigMapIsUnknown(t *testing.T) {
	for _, dsn := range []string{"ESHU_API_AUTH_READ_DSN", "ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN"} {
		for _, optional := range []bool{false, true} {
			name := dsn + " required"
			if optional {
				name = dsn + " optional"
			}
			t.Run(name, func(t *testing.T) {
				dest := g2Dest()
				for i, e := range dest.env {
					if e.(map[string]any)["name"] == dsn {
						dest.env[i] = configMapKey(dsn, "absent", "dsn", optional)
					}
				}
				report := checkKinds(t, g2Core(), dest)
				row := resultOf(t, report, lp.CheckFlagDSNs, dsn, lp.SideDest)
				if row.Result != lp.Unknown {
					t.Errorf("row = %+v, want UNKNOWN", row)
				}
				if report.Verdict() == lp.Pass {
					t.Errorf("verdict = PASS, want non-pass\n%s", text(t, report))
				}
			})
		}
	}
}

// A later envFrom source beats an earlier one, so an unresolvable later
// source can override a value an earlier ConfigMap shows: the flag is
// undecided. Reversing the loop would read the earlier value as final.
func TestPreflightLaterEnvFromShadowsEarlierValue(t *testing.T) {
	dest := g2Dest()
	dest.env = dest.env[1:] // the flag comes only from envFrom below
	dest.envFrom = []any{envFromConfigMap("plain", ""), envFromSecret("bulk", "")}
	report := checkKinds(t, g2Core(), dest, configMap("plain", "ns-a", map[string]string{"ESHU_API_AUTH_COMPUTE": "1"}))
	row := resultOf(t, report, lp.CheckFlagDSNs, "ESHU_API_AUTH_COMPUTE", lp.SideDest)
	if row.Result != lp.Unknown {
		t.Errorf("flag row = %+v, want UNKNOWN", row)
	}
	// Swapped order: the resolved ConfigMap is the later source and wins.
	dest.envFrom = []any{envFromSecret("bulk", ""), envFromConfigMap("plain", "")}
	report = checkKinds(t, g2Core(), dest, configMap("plain", "ns-a", map[string]string{"ESHU_API_AUTH_COMPUTE": "1"}))
	row = resultOf(t, report, lp.CheckFlagDSNs, "ESHU_API_AUTH_COMPUTE", lp.SideDest)
	if row.Result != lp.Pass || row.Reason != "on" {
		t.Errorf("flag row = %+v, want PASS on (the later resolved source wins)", row)
	}
}
