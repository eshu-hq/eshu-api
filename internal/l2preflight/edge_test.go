// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"errors"
	"strings"
	"testing"

	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

func TestPreflightSourceKinds(t *testing.T) {
	cases := map[string]struct {
		entry  any
		source string
		result lp.Result
	}{
		"resourceFieldRef": {
			entry:  map[string]any{"name": "ESHU_AUTH_RESOURCE_URI", "valueFrom": map[string]any{"resourceFieldRef": map[string]any{"resource": "limits.cpu"}}},
			source: lp.SourceResourceFieldRef, result: lp.Fail,
		},
		"empty valueFrom": {
			entry:  map[string]any{"name": "ESHU_AUTH_RESOURCE_URI", "valueFrom": map[string]any{}},
			source: lp.SourceValueFrom, result: lp.Unknown,
		},
		"optional configmap key outside the render": {
			entry:  configMapKey("ESHU_AUTH_RESOURCE_URI", "absent", "k", true),
			source: lp.SourceConfigMapKeyRef, result: lp.Unknown,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core := g2Core()
			core.env = append(core.env, tc.entry)
			row := resultOf(t, checkKinds(t, core, g2Dest()), lp.CheckResourceURI, "ESHU_AUTH_RESOURCE_URI", lp.SideCore)
			if row.Source != tc.source || row.Result != tc.result {
				t.Errorf("row = %+v, want %s %s", row, tc.source, tc.result)
			}
		})
	}
	t.Run("an envFrom source naming nothing is unknown", func(t *testing.T) {
		dest := g2Dest()
		dest.envFrom = []any{map[string]any{"prefix": "X_"}}
		row := resultOf(t, checkKinds(t, g2Core(), dest), lp.CheckEnvFrom, "-", lp.SideDest)
		if row.Result != lp.Unknown || row.Reason != "unrecognized_source" {
			t.Errorf("row = %+v", row)
		}
	})
}

func TestPreflightScopedTokensVolumeEdges(t *testing.T) {
	tokens := func(w *workload, mounts, volumes []any) {
		w.env = append(w.env, lit(tokensVar, "/etc/tokens/tokens.json"))
		w.mounts, w.volumes = mounts, volumes
	}
	projected := map[string]any{"name": "t", "projected": map[string]any{"sources": []any{map[string]any{"secret": map[string]any{"name": "tok"}}}}}
	cases := map[string]struct {
		mounts, volumes []any
		result          lp.Result
		reason          string
	}{
		"a root mount covers the path": {
			mounts: []any{mount("t", "/", "")}, volumes: []any{secretVolume("t", "tok")},
			result: lp.Pass, reason: "same_path_same_source",
		},
		"a projected volume compares by its sources": {
			mounts: []any{mount("t", "/etc/tokens", "")}, volumes: []any{projected},
			result: lp.Pass, reason: "same_path_same_source",
		},
		"two mounts at the deepest path": {
			mounts:  []any{mount("t", "/etc/tokens", ""), mount("u", "/etc/tokens", "")},
			volumes: []any{secretVolume("t", "tok"), secretVolume("u", "tok")},
			result:  lp.Unknown, reason: "ambiguous_mount",
		},
		"a volume with two sources": {
			mounts:  []any{mount("t", "/etc/tokens", "")},
			volumes: []any{map[string]any{"name": "t", "secret": map[string]any{}, "configMap": map[string]any{}}},
			result:  lp.Unknown, reason: "volume_kind_unverifiable",
		},
		"a volume entry that is not an object": {
			mounts: []any{mount("t", "/etc/tokens", "")}, volumes: []any{"t"},
			result: lp.Unknown, reason: "volume_not_found",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			core, dest := g2Core(), g2Dest()
			tokens(&core, tc.mounts, tc.volumes)
			tokens(&dest, tc.mounts, tc.volumes)
			row := resultOf(t, checkKinds(t, core, dest), lp.CheckScopedTokensFile, tokensVar, lp.SideDest)
			if row.Result != tc.result || row.Reason != tc.reason {
				t.Errorf("row = %+v, want %s %s", row, tc.result, tc.reason)
			}
		})
	}
}

func TestParseRenderShapes(t *testing.T) {
	t.Run("a template-shaped custom kind resolves", func(t *testing.T) {
		dest := g2Dest()
		dest.kind = "Rollout"
		if v := checkKinds(t, g2Core(), dest).Verdict(); v != lp.Pass {
			t.Errorf("verdict = %s, want PASS", v)
		}
	})
	t.Run("a workload without a spec has no container", func(t *testing.T) {
		obj := map[string]any{"kind": "Deployment", "metadata": map[string]any{"name": "core"}}
		render, err := lp.ParseRender(bytesReader(renderList(t, obj, g2Dest().object())))
		if err != nil {
			t.Fatal(err)
		}
		c, d := targets()
		if _, err := lp.Check(render, c, d); !errors.Is(err, lp.ErrNotFound) {
			t.Errorf("err = %v, want ErrNotFound", err)
		}
	})
	for _, kind := range []string{"Pod", "CronJob"} {
		t.Run(kind+" spec of the wrong type", func(t *testing.T) {
			obj := map[string]any{"kind": kind, "metadata": map[string]any{"name": "core"}, "spec": []any{1}}
			render, err := lp.ParseRender(bytesReader(renderList(t, obj, g2Dest().object())))
			if err != nil {
				t.Fatal(err)
			}
			_, d := targets()
			if _, err := lp.Check(render, lp.Target{Kind: kind, Name: "core", Container: "core"}, d); err == nil {
				t.Error("want an error")
			}
		})
	}
	t.Run("a list item of the wrong type", func(t *testing.T) {
		if _, err := lp.ParseRender(strings.NewReader(`{"kind":"List","items":[5]}`)); err == nil {
			t.Error("want an error")
		}
	})
	t.Run("a failing reader", func(t *testing.T) {
		_, err := lp.ParseRender(errReader{})
		if err == nil || strings.Contains(err.Error(), "read refused") {
			t.Errorf("err = %v, want a generic decode error", err)
		}
	})
	t.Run("only null documents", func(t *testing.T) {
		if _, err := lp.ParseRender(strings.NewReader("null\nnull")); !errors.Is(err, lp.ErrEmpty) {
			t.Errorf("err = %v, want ErrEmpty", err)
		}
	})
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("read refused") }
