// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"testing"

	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

type want struct {
	check, variable, side string
	result                lp.Result
}

func TestPreflightMatrix(t *testing.T) {
	cases := map[string]struct {
		edit    func(core, dest *workload)
		want    []want
		verdict lp.Result
	}{
		"baseline passes every row": {
			edit: func(_, _ *workload) {},
			want: []want{
				{lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore, lp.Pass},
				{lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideDest, lp.Pass},
				{lp.CheckScopedTokensFile, "ESHU_SCOPED_TOKENS_FILE", lp.SideCore, lp.Pass},
				{lp.CheckScopedTokensFile, "ESHU_SCOPED_TOKENS_FILE", lp.SideDest, lp.Pass},
				{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Pass},
				{lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest, lp.Pass},
			},
			verdict: lp.Pass,
		},
		"api key empty literal fails": {
			edit:    func(_, d *workload) { d.env = append(d.env, lit("ESHU_API_KEY", " ")) },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Fail}},
			verdict: lp.Fail,
		},
		"api key non-empty literal passes": {
			edit:    func(_, d *workload) { d.env = append(d.env, lit("ESHU_API_KEY", "k")) },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Pass}},
			verdict: lp.Pass,
		},
		"api key absent fails": {
			edit:    func(_, d *workload) { d.env = d.env[:4] },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Fail}},
			verdict: lp.Fail,
		},
		"api key from a configmap key fails": {
			edit:    func(_, d *workload) { d.env = append(d.env, configMapKey("ESHU_API_KEY", "cm", "k", false)) },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Fail}},
			verdict: lp.Fail,
		},
		"api key from an optional secret is unknown": {
			edit:    func(_, d *workload) { d.env = append(d.env, optionalSecretKey("ESHU_API_KEY", "s", "k")) },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Unknown}},
			verdict: lp.Unknown,
		},
		"api key on core only is not enough": {
			edit:    func(c, d *workload) { d.env = d.env[:4]; c.env = []any{lit("ESHU_API_KEY", "k")} },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Fail}},
			verdict: lp.Fail,
		},
		"all auth dsns absent passes": {
			edit: func(_, d *workload) {
				d.env = []any{secretKey("ESHU_API_KEY", "s", "k")}
			},
			want: []want{
				{lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest, lp.Pass},
				{lp.CheckAuthDSNs, "ESHU_API_AUTH_SESSION_DSN", lp.SideDest, lp.Pass},
			},
			verdict: lp.Pass,
		},
		"optional secret auth dsn alone is unknown": {
			edit: func(_, d *workload) {
				d.env = []any{
					optionalSecretKey("ESHU_API_AUTH_AUDIT_DSN", "s", "a"),
					secretKey("ESHU_API_KEY", "s", "k"),
				}
			},
			want: []want{
				{lp.CheckAuthDSNs, "ESHU_API_AUTH_AUDIT_DSN", lp.SideDest, lp.Unknown},
				{lp.CheckAuthDSNs, "ESHU_API_AUTH_SESSION_DSN", lp.SideDest, lp.Unknown},
			},
			verdict: lp.Unknown,
		},
		"later env entry wins": {
			edit: func(_, d *workload) {
				d.env = append(d.env, lit("ESHU_API_KEY", ""), secretKey("ESHU_API_KEY", "s", "k"))
			},
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Pass}},
			verdict: lp.Pass,
		},
		"field ref resource uri fails": {
			edit:    func(c, _ *workload) { c.env = append(c.env, fieldRef("ESHU_AUTH_RESOURCE_URI")) },
			want:    []want{{lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore, lp.Fail}},
			verdict: lp.Fail,
		},
		"cronjob and pod kinds resolve": {
			edit:    func(c, d *workload) { c.kind = "CronJob"; d.kind = "Pod" },
			want:    []want{{lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest, lp.Pass}},
			verdict: lp.Pass,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core, dest := g2Core(), g2Dest()
			tc.edit(&core, &dest)
			report := checkKinds(t, core, dest)
			for _, w := range tc.want {
				if got := resultOf(t, report, w.check, w.variable, w.side).Result; got != w.result {
					t.Errorf("%s %s %s = %s, want %s\n%s", w.check, w.variable, w.side, got, w.result, text(t, report))
				}
			}
			if got := report.Verdict(); got != tc.verdict {
				t.Errorf("verdict = %s, want %s\n%s", got, tc.verdict, text(t, report))
			}
		})
	}
}

// checkKinds runs the preflight with targets that follow the workloads' kinds.
func checkKinds(t *testing.T, core, dest workload, extra ...any) lp.Report {
	t.Helper()
	objs := append([]any{core.object(), dest.object()}, extra...)
	render, err := lp.ParseRender(bytesReader(renderList(t, objs...)))
	if err != nil {
		t.Fatalf("ParseRender: %v", err)
	}
	report, err := lp.Check(render,
		lp.Target{Kind: core.kind, Name: core.name, Container: core.container},
		lp.Target{Kind: dest.kind, Name: dest.name, Container: dest.container})
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return report
}

func TestPreflightEnvFromIsUnknownNotPass(t *testing.T) {
	t.Run("secret envFrom leaves an unset variable unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{envFromSecret("bulk", "")}
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("resource uri dest = %s, want UNKNOWN", got)
		}
		row := resultOf(t, report, lp.CheckEnvFrom, "-", lp.SideDest)
		if row.Result != lp.Unknown || row.Source != lp.SourceEnvFrom {
			t.Errorf("envFrom row = %+v, want UNKNOWN from envFrom", row)
		}
		if report.Verdict() != lp.Unknown {
			t.Errorf("verdict = %s, want UNKNOWN", report.Verdict())
		}
	})
	t.Run("explicit env entries win over an unresolved envFrom", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{envFromSecret("bulk", "")}
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckAPIKey, "ESHU_API_KEY", lp.SideDest).Result; got != lp.Pass {
			t.Errorf("api key = %s, want PASS (env precedes envFrom)", got)
		}
	})
	t.Run("a prefix that cannot match keeps the variable decided, the source stays unknown", func(t *testing.T) {
		core := g2Core()
		core.envFrom = []any{envFromSecret("bulk", "OTHER_")}
		report := checkKinds(t, core, g2Dest())
		if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore).Result; got != lp.Pass {
			t.Errorf("resource uri core = %s, want PASS", got)
		}
		if got := resultOf(t, report, lp.CheckEnvFrom, "-", lp.SideCore).Result; got != lp.Unknown {
			t.Errorf("envFrom row = %s, want UNKNOWN", got)
		}
		if report.Verdict() != lp.Unknown {
			t.Errorf("verdict = %s, want UNKNOWN", report.Verdict())
		}
	})
	t.Run("a configmap outside the render is unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{envFromConfigMap("missing", "")}
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckEnvFrom, "-", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("envFrom row = %s, want UNKNOWN", got)
		}
	})
	t.Run("a configmap in the render resolves and is not reported", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{envFromConfigMap("plain", "")}
		report := checkKinds(t, g2Core(), dest, configMap("plain", "ns-a", map[string]string{"OTHER": "x"}))
		if report.Verdict() != lp.Pass {
			t.Errorf("verdict = %s, want PASS\n%s", report.Verdict(), text(t, report))
		}
		for _, row := range report.Rows {
			if row.Check == lp.CheckEnvFrom {
				t.Errorf("unexpected envFrom row %+v", row)
			}
		}
	})
	t.Run("a resolved configmap that sets the variable is read with its prefix", func(t *testing.T) {
		core := g2Core()
		core.envFrom = []any{envFromConfigMap("plain", "ESHU_AUTH_")}
		report := checkKinds(t, core, g2Dest(), configMap("plain", "ns-a", map[string]string{"RESOURCE_URI": "x"}))
		row := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore)
		if row.Result != lp.Fail || row.Source != lp.SourceEnvFrom {
			t.Errorf("resource uri core = %+v, want FAIL from envFrom", row)
		}
	})
	t.Run("a configmap of the same name in another namespace does not resolve", func(t *testing.T) {
		core := g2Core()
		core.envFrom = []any{envFromConfigMap("plain", "")}
		report := checkKinds(t, core, g2Dest(), configMap("plain", "ns-b", map[string]string{}))
		if got := resultOf(t, report, lp.CheckEnvFrom, "-", lp.SideCore).Result; got != lp.Unknown {
			t.Errorf("envFrom row = %s, want UNKNOWN", got)
		}
	})
	t.Run("a later resolved source decides over an earlier unresolved one", func(t *testing.T) {
		core := g2Core()
		core.envFrom = []any{envFromSecret("bulk", ""), envFromConfigMap("plain", "")}
		report := checkKinds(t, core, g2Dest(), configMap("plain", "ns-a", map[string]string{"ESHU_AUTH_RESOURCE_URI": "x"}))
		if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore).Result; got != lp.Fail {
			t.Errorf("resource uri core = %s, want FAIL", got)
		}
	})
	t.Run("an earlier resolved source still proves presence under a later unresolved one", func(t *testing.T) {
		core := g2Core()
		core.envFrom = []any{envFromConfigMap("plain", ""), envFromSecret("bulk", "")}
		report := checkKinds(t, core, g2Dest(), configMap("plain", "ns-a", map[string]string{"ESHU_AUTH_RESOURCE_URI": "x"}))
		if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore).Result; got != lp.Fail {
			t.Errorf("resource uri core = %s, want FAIL", got)
		}
	})
	t.Run("a duplicated configmap is ambiguous", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{envFromConfigMap("plain", "")}
		cm := configMap("plain", "ns-a", map[string]string{})
		report := checkKinds(t, g2Core(), dest, cm, cm)
		if got := resultOf(t, report, lp.CheckEnvFrom, "-", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("envFrom row = %s, want UNKNOWN", got)
		}
	})
}

// TestPreflightPartialAuthDSNsRequiresEveryAuthDSN pins auth_dsns: when
// any auth DSN is present, the manifest needs the G1 reader DSN, both G2
// DSNs, the G3 admin_read DSN, the G4 session_write DSN
// (eshu-hq/eshu-api#569), the G5a identity_login DSN
// (eshu-hq/eshu-api#581), the G5b identity_write DSN
// (eshu-hq/eshu-api#582), the G6a admin_write DSN (eshu-hq/eshu-api#594),
// the G6b provider_write DSN (eshu-hq/eshu-api#597), the G6c
// provider_read DSN (eshu-hq/eshu-api#600), and the G7a saml_login DSN
// (eshu-hq/eshu-api#606). On an image at or past each wave's L1, routes
// of a wave whose DSN is unset answer the local 503, so each absence is
// a FAIL.
func TestPreflightPartialAuthDSNsRequiresEveryAuthDSN(t *testing.T) {
	dsns := []string{
		"ESHU_API_AUTH_READ_DSN", "ESHU_API_AUTH_SESSION_DSN", "ESHU_API_AUTH_AUDIT_DSN",
		"ESHU_API_AUTH_ADMIN_READ_DSN", "ESHU_API_AUTH_SESSION_WRITE_DSN",
		"ESHU_API_AUTH_IDENTITY_LOGIN_DSN",
		"ESHU_API_AUTH_IDENTITY_WRITE_DSN",
		"ESHU_API_AUTH_ADMIN_WRITE_DSN",
		"ESHU_API_AUTH_PROVIDER_WRITE_DSN",
		"ESHU_API_AUTH_PROVIDER_READ_DSN",
		"ESHU_API_AUTH_SAML_LOGIN_DSN",
	}
	for i, missing := range dsns {
		t.Run(missing+" missing", func(t *testing.T) {
			dest := g2Dest()
			dest.env = append(append([]any{}, dest.env[:i]...), dest.env[i+1:]...)
			report := checkKinds(t, g2Core(), dest)
			for _, dsn := range dsns {
				wantResult := lp.Pass
				if dsn == missing {
					wantResult = lp.Fail
				}
				if got := resultOf(t, report, lp.CheckAuthDSNs, dsn, lp.SideDest).Result; got != wantResult {
					t.Errorf("%s = %s, want %s", dsn, got, wantResult)
				}
			}
			if report.Verdict() != lp.Fail {
				t.Errorf("verdict = %s, want FAIL", report.Verdict())
			}
		})
	}
	t.Run("an empty literal dsn counts as absent", func(t *testing.T) {
		dest := g2Dest()
		dest.env = append(dest.env, lit("ESHU_API_AUTH_SESSION_DSN", ""))
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_SESSION_DSN", lp.SideDest).Result; got != lp.Fail {
			t.Errorf("session dsn = %s, want FAIL", got)
		}
	})
	t.Run("an optional secret dsn is unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.env = append(dest.env, optionalSecretKey("ESHU_API_AUTH_AUDIT_DSN", "s", "a"))
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_AUDIT_DSN", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("audit dsn = %s, want UNKNOWN", got)
		}
	})
	t.Run("a single auth dsn requires all remaining eleven", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{secretKey("ESHU_API_AUTH_READ_DSN", "s", "r"), secretKey("ESHU_API_KEY", "s", "k")}
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest).Result; got != lp.Pass {
			t.Errorf("read dsn = %s, want PASS", got)
		}
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_SESSION_DSN", lp.SideDest).Result; got != lp.Fail {
			t.Errorf("session dsn = %s, want FAIL on partial auth DSN wiring", got)
		}
		if report.Verdict() != lp.Fail {
			t.Errorf("verdict = %s, want FAIL", report.Verdict())
		}
	})
	t.Run("all auth dsns empty passes as all_absent", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{lit("ESHU_API_AUTH_READ_DSN", ""), secretKey("ESHU_API_KEY", "s", "k")}
		report := checkKinds(t, g2Core(), dest)
		if report.Verdict() != lp.Pass {
			t.Errorf("verdict = %s, want PASS when all auth DSNs are absent/empty\n%s", report.Verdict(), text(t, report))
		}
		if row := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest); row.Reason != "all_absent" {
			t.Errorf("read dsn row = %+v, want reason all_absent", row)
		}
	})
	t.Run("an auth dsn from a configmap in the render is read", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{
			configMapKey("ESHU_API_AUTH_READ_DSN", "dsns", "read", false),
			secretKey("ESHU_API_KEY", "s", "k"),
		}
		report := checkKinds(t, g2Core(), dest, configMap("dsns", "ns-a", map[string]string{"read": "postgres://db/r"}))
		row := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest)
		if row.Result != lp.Pass || row.Source != lp.SourceConfigMapKeyRef {
			t.Errorf("read dsn row = %+v, want PASS from configMapKeyRef", row)
		}
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_SESSION_DSN", lp.SideDest).Result; got != lp.Fail {
			t.Errorf("session dsn = %s, want FAIL", got)
		}
	})
	t.Run("an optional configmap key that is missing is absent", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{
			configMapKey("ESHU_API_AUTH_READ_DSN", "dsns", "read", true),
			secretKey("ESHU_API_KEY", "s", "k"),
		}
		report := checkKinds(t, g2Core(), dest, configMap("dsns", "ns-a", map[string]string{}))
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest).Result; got != lp.Pass {
			t.Errorf("read dsn row = %s, want PASS (all_absent)", got)
		}
	})
	t.Run("a required configmap key that is missing is unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{
			configMapKey("ESHU_API_AUTH_READ_DSN", "dsns", "read", false),
			secretKey("ESHU_API_KEY", "s", "k"),
		}
		report := checkKinds(t, g2Core(), dest, configMap("dsns", "ns-a", map[string]string{}))
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("read dsn row = %s, want UNKNOWN", got)
		}
	})
	t.Run("a configmap key outside the render is unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.env = []any{
			configMapKey("ESHU_API_AUTH_READ_DSN", "absent", "read", false),
			secretKey("ESHU_API_KEY", "s", "k"),
		}
		report := checkKinds(t, g2Core(), dest)
		if got := resultOf(t, report, lp.CheckAuthDSNs, "ESHU_API_AUTH_READ_DSN", lp.SideDest).Result; got != lp.Unknown {
			t.Errorf("read dsn row = %s, want UNKNOWN", got)
		}
	})
}

func TestPreflightResourceURIOnEitherSideFails(t *testing.T) {
	cases := map[string]struct {
		core, dest []any
		wantCore   lp.Result
		wantDest   lp.Result
	}{
		"core literal":        {core: []any{lit("ESHU_AUTH_RESOURCE_URI", "https://aud.example")}, wantCore: lp.Fail, wantDest: lp.Pass},
		"dest secret":         {dest: []any{secretKey("ESHU_AUTH_RESOURCE_URI", "s", "u")}, wantCore: lp.Pass, wantDest: lp.Fail},
		"core empty literal":  {core: []any{lit("ESHU_AUTH_RESOURCE_URI", "")}, wantCore: lp.Fail, wantDest: lp.Pass},
		"both sides":          {core: []any{lit("ESHU_AUTH_RESOURCE_URI", "a")}, dest: []any{lit("ESHU_AUTH_RESOURCE_URI", "a")}, wantCore: lp.Fail, wantDest: lp.Fail},
		"only a sidecar sets": {wantCore: lp.Pass, wantDest: lp.Pass},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core, dest := g2Core(), g2Dest()
			core.env = append(core.env, tc.core...)
			dest.env = append(dest.env, tc.dest...)
			report := checkKinds(t, core, dest)
			if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore).Result; got != tc.wantCore {
				t.Errorf("core = %s, want %s", got, tc.wantCore)
			}
			if got := resultOf(t, report, lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideDest).Result; got != tc.wantDest {
				t.Errorf("dest = %s, want %s", got, tc.wantDest)
			}
			wantVerdict := lp.Pass
			if tc.wantCore == lp.Fail || tc.wantDest == lp.Fail {
				wantVerdict = lp.Fail
			}
			if report.Verdict() != wantVerdict {
				t.Errorf("verdict = %s, want %s", report.Verdict(), wantVerdict)
			}
		})
	}
}
