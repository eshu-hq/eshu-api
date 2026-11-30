// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/authwrite"
	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

const (
	probeDSN = "ESHU_API_AUTH_PROVIDER_PROBE_DSN"
	oauthDSN = "ESHU_API_AUTH_OAUTH_LOGIN_DSN"
)

// networkPolicy builds a NetworkPolicy object with the given spec.
func networkPolicy(name, namespace string, spec map[string]any) map[string]any {
	meta := map[string]any{"name": name}
	if namespace != "" {
		meta["namespace"] = namespace
	}
	return map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": meta, "spec": spec}
}

// withDSN returns w with one more literal env entry.
func withDSN(w workload, name, value string) workload {
	w.env = append(w.env, lit(name, value))
	return w
}

// withSecretDSN returns w with one more required secretKeyRef env entry.
func withSecretDSN(w workload, name string) workload {
	w.env = append(w.env, secretKey(name, "dsn-secret", "k"))
	return w
}

// labeledDest is a dest workload with probe+oauth DSNs set and pod labels,
// so NetworkPolicy selectors have something to match.
func labeledDest() workload {
	d := g2Dest()
	d.labels = map[string]string{"app": "api"}
	d.env = append(d.env,
		secretKey(probeDSN, "dsn-secret", "probe"),
		secretKey(oauthDSN, "dsn-secret", "oauth"),
	)
	return d
}

// denyAll is a deny-all egress spec selecting every pod in the namespace.
func denyAll() map[string]any {
	return map[string]any{"podSelector": map[string]any{}, "policyTypes": []any{"Egress"}}
}

// allowAll is an allow-all egress spec selecting every pod in the namespace.
func allowAll() map[string]any {
	return map[string]any{
		"podSelector": map[string]any{},
		"policyTypes": []any{"Egress"},
		"egress":      []any{map[string]any{}},
	}
}

// fullV4CarveOut lists every protected v4 range, so a 0.0.0.0/0 allow with
// these excepts is fully carved and restrictive.
func fullV4CarveOut() []any {
	return []any{
		"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
		"127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16",
	}
}

func TestPreflightEgress(t *testing.T) {
	t.Run("neither DSN passes without any policy", func(t *testing.T) {
		report := checkKinds(t, g2Core(), g2Dest())
		for _, v := range []string{probeDSN, oauthDSN} {
			row := resultOf(t, report, lp.CheckEgressPolicy, v, lp.SideDest)
			if row.Result != lp.Pass || row.Reason != "no_dsn" {
				t.Errorf("%s = (%s, %s), want (PASS, no_dsn)\n%s", v, row.Result, row.Reason, text(t, report))
			}
			if row.Source != lp.SourceAbsent {
				t.Errorf("%s source = %s, want absent", v, row.Source)
			}
		}
		if got := report.Verdict(); got != lp.Pass {
			t.Errorf("verdict = %s, want PASS\n%s", got, text(t, report))
		}
	})

	t.Run("each DSN alone fails without a policy", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			set, unset string
		}{
			{"probe only", probeDSN, oauthDSN},
			{"oauth only", oauthDSN, probeDSN},
		} {
			dest := withSecretDSN(g2Dest(), tc.set)
			report := checkKinds(t, g2Core(), dest)
			row := resultOf(t, report, lp.CheckEgressPolicy, tc.set, lp.SideDest)
			if row.Result != lp.Fail || row.Reason != "no_egress_policy" {
				t.Errorf("%s: set = (%s, %s), want (FAIL, no_egress_policy)\n%s", tc.name, row.Result, row.Reason, text(t, report))
			}
			row = resultOf(t, report, lp.CheckEgressPolicy, tc.unset, lp.SideDest)
			if row.Result != lp.Pass || row.Reason != "no_dsn" {
				t.Errorf("%s: unset = (%s, %s), want (PASS, no_dsn)\n%s", tc.name, row.Result, row.Reason, text(t, report))
			}
			if got := report.Verdict(); got != lp.Fail {
				t.Errorf("%s: verdict = %s, want FAIL", tc.name, got)
			}
		}
	})

	t.Run("non-selecting policies fail like no policy", func(t *testing.T) {
		dest := labeledDest()
		policies := []any{
			networkPolicy("wrong-pods", "ns-a", map[string]any{
				"podSelector": map[string]any{"matchLabels": map[string]any{"app": "other"}},
				"policyTypes": []any{"Egress"},
			}),
			networkPolicy("wrong-ns", "ns-b", denyAll()),
			networkPolicy("ingress-only", "ns-a", map[string]any{
				"podSelector": map[string]any{},
				"policyTypes": []any{"Ingress"},
				"egress":      []any{map[string]any{}},
			}),
		}
		report := checkKinds(t, g2Core(), dest, policies...)
		for _, v := range []string{probeDSN, oauthDSN} {
			row := resultOf(t, report, lp.CheckEgressPolicy, v, lp.SideDest)
			if row.Result != lp.Fail || row.Reason != "no_egress_policy" {
				t.Errorf("%s = (%s, %s), want (FAIL, no_egress_policy)\n%s", v, row.Result, row.Reason, text(t, report))
			}
		}
	})

	t.Run("permissive policies fail", func(t *testing.T) {
		cases := map[string]map[string]any{
			"empty egress rule": allowAll(),
			"empty to list": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{}}},
			},
			"empty peer": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{map[string]any{}}}},
			},
			"bare v4 allow-all": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{map[string]any{"ipBlock": map[string]any{"cidr": "0.0.0.0/0"}}}}},
			},
			"v4 allow-all missing one carve-out": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{map[string]any{"ipBlock": map[string]any{
					"cidr": "0.0.0.0/0",
					"except": []any{
						"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
						"127.0.0.0/8", "100.64.0.0/10",
					},
				}}}}},
			},
			"bare v6 allow-all": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{map[string]any{"ipBlock": map[string]any{"cidr": "::/0"}}}}},
			},
		}
		for name, spec := range cases {
			t.Run(name, func(t *testing.T) {
				report := checkKinds(t, g2Core(), labeledDest(), networkPolicy("pol", "ns-a", spec))
				row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
				if row.Result != lp.Fail || row.Reason != "policy_permissive" {
					t.Errorf("%s = (%s, %s), want (FAIL, policy_permissive)\n%s", probeDSN, row.Result, row.Reason, text(t, report))
				}
			})
		}
	})

	t.Run("permissive union wins over restrictive", func(t *testing.T) {
		report := checkKinds(t, g2Core(), labeledDest(),
			networkPolicy("deny", "ns-a", denyAll()),
			networkPolicy("allow", "ns-a", allowAll()),
		)
		row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
		if row.Result != lp.Fail || row.Reason != "policy_permissive" {
			t.Errorf("union = (%s, %s), want (FAIL, policy_permissive)\n%s", row.Result, row.Reason, text(t, report))
		}
	})

	t.Run("restrictive policies pass", func(t *testing.T) {
		cases := map[string]map[string]any{
			"deny all": denyAll(),
			"absent podSelector denies all": {
				"policyTypes": []any{"Egress"},
			},
			"podSelector peer only": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "db"}}},
				}}},
			},
			"specific public /32": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"ipBlock": map[string]any{"cidr": "203.0.113.7/32"}},
				}}},
			},
			"full v4 carve-out": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"ipBlock": map[string]any{"cidr": "0.0.0.0/0", "except": fullV4CarveOut()}},
				}}},
			},
			"full v6 carve-out": {
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"ipBlock": map[string]any{"cidr": "::/0", "except": []any{
						"fe80::/10", "fc00::/7", "::1/128",
						"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16",
						"127.0.0.0/8", "100.64.0.0/10", "169.254.0.0/16",
					}}},
				}}},
			},
			"implicit egress governing without policyTypes": {
				"podSelector": map[string]any{},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"podSelector": map[string]any{"matchLabels": map[string]any{"app": "db"}}},
				}}},
			},
		}
		for name, spec := range cases {
			t.Run(name, func(t *testing.T) {
				report := checkKinds(t, g2Core(), labeledDest(), networkPolicy("pol", "ns-a", spec))
				for _, v := range []string{probeDSN, oauthDSN} {
					row := resultOf(t, report, lp.CheckEgressPolicy, v, lp.SideDest)
					if row.Result != lp.Pass || row.Reason != "policy_restrictive" {
						t.Errorf("%s: %s = (%s, %s), want (PASS, policy_restrictive)\n%s", name, v, row.Result, row.Reason, text(t, report))
					}
				}
				if got := report.Verdict(); got != lp.Pass {
					t.Errorf("%s: verdict = %s, want PASS\n%s", name, got, text(t, report))
				}
			})
		}
	})

	t.Run("empty selector with allow-all fails", func(t *testing.T) {
		report := checkKinds(t, g2Core(), labeledDest(), networkPolicy("pol", "ns-a", allowAll()))
		row := resultOf(t, report, lp.CheckEgressPolicy, oauthDSN, lp.SideDest)
		if row.Result != lp.Fail || row.Reason != "policy_permissive" {
			t.Errorf("= (%s, %s), want (FAIL, policy_permissive)\n%s", row.Result, row.Reason, text(t, report))
		}
	})

	t.Run("undecided shapes are unknown", func(t *testing.T) {
		t.Run("optional DSN stays unknown under a restrictive policy", func(t *testing.T) {
			dest := g2Dest()
			dest.labels = map[string]string{"app": "api"}
			dest.env = append(dest.env,
				map[string]any{
					"name": probeDSN, "valueFrom": map[string]any{
						"secretKeyRef": map[string]any{"name": "dsn-secret", "key": "probe", "optional": true},
					},
				},
				secretKey(oauthDSN, "dsn-secret", "oauth"),
			)
			report := checkKinds(t, g2Core(), dest, networkPolicy("pol", "ns-a", denyAll()))
			row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
			if row.Result != lp.Unknown || row.Reason != "presence_unknown" {
				t.Errorf("= (%s, %s), want (UNKNOWN, presence_unknown)\n%s", row.Result, row.Reason, text(t, report))
			}
		})
		t.Run("matchExpressions", func(t *testing.T) {
			report := checkKinds(t, g2Core(), labeledDest(), networkPolicy("pol", "ns-a", map[string]any{
				"podSelector": map[string]any{"matchExpressions": []any{
					map[string]any{"key": "app", "operator": "In", "values": []any{"api"}},
				}},
				"policyTypes": []any{"Egress"},
			}))
			row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
			if row.Result != lp.Unknown || row.Reason != "policy_undecided" {
				t.Errorf("= (%s, %s), want (UNKNOWN, policy_undecided)\n%s", row.Result, row.Reason, text(t, report))
			}
		})
		t.Run("labels unknown with a non-empty selector", func(t *testing.T) {
			dest := withSecretDSN(g2Dest(), probeDSN)
			report := checkKinds(t, g2Core(), dest, networkPolicy("pol", "ns-a", map[string]any{
				"podSelector": map[string]any{"matchLabels": map[string]any{"app": "api"}},
				"policyTypes": []any{"Egress"},
			}))
			row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
			if row.Result != lp.Unknown || row.Reason != "policy_undecided" {
				t.Errorf("= (%s, %s), want (UNKNOWN, policy_undecided)\n%s", row.Result, row.Reason, text(t, report))
			}
		})
		t.Run("malformed CIDR", func(t *testing.T) {
			report := checkKinds(t, g2Core(), labeledDest(), networkPolicy("pol", "ns-a", map[string]any{
				"podSelector": map[string]any{}, "policyTypes": []any{"Egress"},
				"egress": []any{map[string]any{"to": []any{
					map[string]any{"ipBlock": map[string]any{"cidr": "not-a-cidr"}},
				}}},
			}))
			row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
			if row.Result != lp.Unknown || row.Reason != "policy_undecided" {
				t.Errorf("= (%s, %s), want (UNKNOWN, policy_undecided)\n%s", row.Result, row.Reason, text(t, report))
			}
		})
	})
}

func TestPreflightEgressNamesMatchTheBoot(t *testing.T) {
	report := checkKinds(t, g2Core(), labeledDest())
	for _, pool := range []authwrite.Pool{authwrite.ProviderProbe, authwrite.OAuthLogin} {
		found := false
		for _, row := range report.Rows {
			found = found || (row.Check == lp.CheckEgressPolicy && row.Variable == pool.DSNEnv())
		}
		if !found {
			t.Errorf("pool %s: no egress_policy row checks %s", pool, pool.DSNEnv())
		}
	}
}

func TestPreflightEgressCarriesNoNamesOrSelectors(t *testing.T) {
	dest := labeledDest()
	dest.labels = map[string]string{"app": "egressvalq7"}
	report := checkKinds(t, g2Core(), dest,
		networkPolicy("egresspolq7", "ns-a", map[string]any{
			"podSelector": map[string]any{"matchLabels": map[string]any{"app": "egressvalq7"}},
			"policyTypes": []any{"Egress"},
			"egress": []any{map[string]any{"to": []any{
				map[string]any{"ipBlock": map[string]any{"cidr": "203.0.113.0/24"}},
			}}},
		}),
	)
	out := text(t, report)
	for _, s := range []string{"egresspolq7", "egressvalq7", "203.0.113.0/24"} {
		if strings.Contains(out, s) {
			t.Errorf("report leaks %q:\n%s", s, out)
		}
	}
	row := resultOf(t, report, lp.CheckEgressPolicy, probeDSN, lp.SideDest)
	if row.Result != lp.Pass || row.Reason != "policy_restrictive" {
		t.Errorf("= (%s, %s), want (PASS, policy_restrictive)\n%s", row.Result, row.Reason, text(t, report))
	}
}
