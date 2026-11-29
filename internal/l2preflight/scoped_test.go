// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"testing"

	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

const tokensVar = "ESHU_SCOPED_TOKENS_FILE"

// withTokens sets the scoped-token file on w at path, backed by a secret
// volume mounted at mountPath.
func withTokens(w *workload, path, volume, secret, mountPath, subPath string) {
	w.env = append(w.env, lit(tokensVar, path))
	w.mounts = append(w.mounts, mount(volume, mountPath, subPath))
	w.volumes = append(w.volumes, secretVolume(volume, secret))
}

func TestPreflightScopedTokensFileParity(t *testing.T) {
	cases := map[string]struct {
		edit   func(core, dest *workload)
		extra  []any
		result lp.Result
	}{
		"both unset": {edit: func(_, _ *workload) {}, result: lp.Pass},
		"set on core only": {
			edit:   func(c, _ *workload) { withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "") },
			result: lp.Fail,
		},
		"set on dest only": {
			edit:   func(_, d *workload) { withTokens(d, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "") },
			result: lp.Fail,
		},
		"same path same secret": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
			},
			result: lp.Pass,
		},
		"same path same secret under different volume names": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "core-vol", "tok", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/tokens.json", "api-vol", "tok", "/etc/tokens", "")
			},
			result: lp.Pass,
		},
		"paths differ": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/other.json", "t", "tok", "/etc/tokens", "")
			},
			result: lp.Fail,
		},
		"same path different secrets": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok-a", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/tokens.json", "t", "tok-b", "/etc/tokens", "")
			},
			result: lp.Fail,
		},
		"same path different subPath": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens.json", "t", "tok", "/etc/tokens.json", "a.json")
				withTokens(d, "/etc/tokens.json", "t", "tok", "/etc/tokens.json", "b.json")
			},
			result: lp.Fail,
		},
		"same path on the image filesystem": {
			edit: func(c, d *workload) {
				c.env = append(c.env, lit(tokensVar, "/etc/tokens.json"))
				d.env = append(d.env, lit(tokensVar, "/etc/tokens.json"))
			},
			result: lp.Unknown,
		},
		"same path on an emptyDir": {
			edit: func(c, d *workload) {
				for _, w := range []*workload{c, d} {
					w.env = append(w.env, lit(tokensVar, "/data/tokens.json"))
					w.mounts = append(w.mounts, mount("scratch", "/data", ""))
					w.volumes = append(w.volumes, map[string]any{"name": "scratch", "emptyDir": map[string]any{}})
				}
			},
			result: lp.Unknown,
		},
		"the deepest mount decides": {
			edit: func(c, d *workload) {
				for _, w := range []*workload{c, d} {
					w.mounts = append(w.mounts, mount("outer", "/etc", ""))
					w.volumes = append(w.volumes, map[string]any{"name": "outer", "emptyDir": map[string]any{}})
				}
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok-a", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/tokens.json", "t", "tok-b", "/etc/tokens", "")
			},
			result: lp.Fail,
		},
		"a mount with subPathExpr is unknown": {
			edit: func(c, d *workload) {
				for _, w := range []*workload{c, d} {
					w.env = append(w.env, lit(tokensVar, "/etc/tokens/tokens.json"))
					w.mounts = append(w.mounts, map[string]any{"name": "t", "mountPath": "/etc/tokens", "subPathExpr": "$(POD)"})
					w.volumes = append(w.volumes, secretVolume("t", "tok"))
				}
			},
			result: lp.Unknown,
		},
		"a mount naming no volume is unknown": {
			edit: func(c, d *workload) {
				for _, w := range []*workload{c, d} {
					w.env = append(w.env, lit(tokensVar, "/etc/tokens/tokens.json"))
					w.mounts = append(w.mounts, mount("ghost", "/etc/tokens", ""))
				}
			},
			result: lp.Unknown,
		},
		"mounted on core, the image filesystem on dest": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				d.env = append(d.env, lit(tokensVar, "/etc/tokens/tokens.json"))
			},
			result: lp.Unknown,
		},
		"a path from a secret is unknown": {
			edit: func(c, d *workload) {
				c.env = append(c.env, secretKey(tokensVar, "s", "p"))
				d.env = append(d.env, secretKey(tokensVar, "s", "p"))
			},
			result: lp.Unknown,
		},
		"presence unknown on one side": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				d.envFrom = []any{envFromSecret("bulk", "")}
			},
			result: lp.Unknown,
		},
		"workloads in different namespaces": {
			edit: func(c, d *workload) {
				d.namespace = "ns-b"
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				withTokens(d, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
			},
			result: lp.Unknown,
		},
		"a path read from a configmap in the render": {
			edit: func(c, d *workload) {
				withTokens(c, "/etc/tokens/tokens.json", "t", "tok", "/etc/tokens", "")
				d.env = append(d.env, configMapKey(tokensVar, "paths", "tokens", false))
				d.mounts = append(d.mounts, mount("t", "/etc/tokens/", ""))
				d.volumes = append(d.volumes, secretVolume("t", "tok"))
			},
			extra:  []any{configMap("paths", "ns-a", map[string]string{"tokens": "/etc/tokens/./tokens.json"})},
			result: lp.Pass,
		},
		"a relative path is unknown": {
			edit: func(c, d *workload) {
				c.env = append(c.env, lit(tokensVar, "tokens.json"))
				d.env = append(d.env, lit(tokensVar, "tokens.json"))
			},
			result: lp.Unknown,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core, dest := g2Core(), g2Dest()
			tc.edit(&core, &dest)
			report := checkKinds(t, core, dest, tc.extra...)
			for _, side := range []string{lp.SideCore, lp.SideDest} {
				if got := resultOf(t, report, lp.CheckScopedTokensFile, tokensVar, side).Result; got != tc.result {
					t.Errorf("%s = %s, want %s\n%s", side, got, tc.result, text(t, report))
				}
			}
		})
	}
}
