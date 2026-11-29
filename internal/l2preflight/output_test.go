// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	lp "github.com/eshu-hq/eshu-api/internal/l2preflight"
)

// Sentinels planted in every value, name, namespace, image and host the
// leak fixture carries. None may reach the report or an error.
var sentinels = []string{
	"sentnsq7", "sentcorewl7", "sentdestwl7", "sentctrq7", "sentimgq7", "senthostq7",
	"sentpassq7", "sentsecretq7", "sentkeyq7", "sentcmq7", "sentvalq7", "sentpathq7", "sentvolq7",
}

func leakFixture() (core, dest workload, extra []any) {
	core = workload{
		kind: "Deployment", name: "sentcorewl7", namespace: "sentnsq7", container: "sentctrq7c", image: "senthostq7/sentimgq7:1",
		env: []any{
			lit("ESHU_AUTH_RESOURCE_URI", "https://senthostq7/sentvalq7"),
			lit(tokensVar, "/sentpathq7/a.json"),
			secretKey("ESHU_API_KEY", "sentsecretq7", "sentkeyq7"),
		},
		envFrom: []any{envFromSecret("sentsecretq7", ""), envFromConfigMap("sentcmq7", "")},
		mounts:  []any{mount("sentvolq7", "/sentpathq7", "")},
		volumes: []any{secretVolume("sentvolq7", "sentsecretq7")},
	}
	dest = workload{
		kind: "StatefulSet", name: "sentdestwl7", namespace: "sentnsq7", container: "sentctrq7d", image: "senthostq7/sentimgq7:2",
		env: []any{
			lit("ESHU_API_AUTH_COMPUTE", "1"),
			lit("ESHU_LOCAL_AUTH", "1"),
			lit("ESHU_API_AUTH_SESSION_DSN", "postgres://u:sentpassq7@senthostq7:5432/db"),
			configMapKey("ESHU_API_AUTH_READ_DSN", "sentcmq7", "sentkeyq7", false),
			secretKey("ESHU_API_AUTH_AUDIT_DSN", "sentsecretq7", "sentkeyq7"),
			lit("ESHU_API_KEY", "sentvalq7"),
			lit(tokensVar, "/sentpathq7/b.json"),
		},
		envFrom: []any{envFromConfigMap("sentcmq7", "")},
	}
	extra = []any{configMap("sentcmq7", "sentnsq7", map[string]string{"sentkeyq7": "postgres://senthostq7/sentvalq7"})}
	return core, dest, extra
}

func assertNoSentinel(t *testing.T, where, got string) {
	t.Helper()
	for _, s := range sentinels {
		if strings.Contains(got, s) {
			t.Errorf("%s leaks %q:\n%s", where, s, got)
		}
	}
}

func TestPreflightOutputCarriesNoValuesOrObjectNames(t *testing.T) {
	core, dest, extra := leakFixture()
	report := checkKinds(t, core, dest, extra...)
	out := text(t, report)
	assertNoSentinel(t, "report", out)
	for _, result := range []lp.Result{lp.Pass, lp.Fail, lp.Unknown} {
		if !strings.Contains(out, string(result)) {
			t.Errorf("leak fixture must exercise %s rows:\n%s", result, out)
		}
	}
	for _, name := range []string{"ESHU_AUTH_RESOURCE_URI", "ESHU_API_KEY", tokensVar, lp.SideCore, lp.SideDest, lp.SourceSecretKeyRef, lp.SourceLiteral, lp.SourceConfigMapKeyRef, lp.SourceEnvFrom} {
		if !strings.Contains(out, name) {
			t.Errorf("report must name %q:\n%s", name, out)
		}
	}
	if report.Verdict() != lp.Fail {
		t.Errorf("verdict = %s, want FAIL", report.Verdict())
	}

	render, err := lp.ParseRender(bytesReader(renderList(t, core.object(), dest.object())))
	if err != nil {
		t.Fatal(err)
	}
	misses := map[string][2]lp.Target{
		"core workload":  {{Kind: "Deployment", Name: "sentcorewl7x", Container: "c"}, {Kind: "StatefulSet", Name: "sentdestwl7", Container: dest.container}},
		"dest workload":  {{Kind: "Deployment", Name: "sentcorewl7", Container: core.container}, {Kind: "Deployment", Name: "sentdestwl7", Container: dest.container}},
		"core container": {{Kind: "Deployment", Name: "sentcorewl7", Container: "sentctrq7x"}, {Kind: "StatefulSet", Name: "sentdestwl7", Container: dest.container}},
		"namespace":      {{Kind: "Deployment", Name: "sentcorewl7", Namespace: "sentnsq7x", Container: core.container}, {Kind: "StatefulSet", Name: "sentdestwl7", Container: dest.container}},
	}
	for name, m := range misses {
		_, err := lp.Check(render, m[0], m[1])
		if err == nil {
			t.Fatalf("%s: want a lookup error", name)
		}
		assertNoSentinel(t, name+" error", err.Error())
	}

	bad := []byte(`{"kind":"List","items":[{"kind":"ConfigMap","data":{"k":sentvalq7}}]}`)
	if _, err := lp.ParseRender(bytes.NewReader(bad)); err == nil {
		t.Fatal("want a parse error")
	} else {
		assertNoSentinel(t, "syntax error", err.Error())
	}
	typed := []byte(`{"kind":"ConfigMap","metadata":{"name":"sentcmq7"},"data":{"sentkeyq7":["sentvalq7"]}}`)
	if _, err := lp.ParseRender(bytes.NewReader(typed)); err == nil {
		t.Fatal("want a type error")
	} else {
		assertNoSentinel(t, "type error", err.Error())
	}
}

func TestParseRenderAcceptsStreamsAndNestedLists(t *testing.T) {
	core, dest := g2Core(), g2Dest()
	coreDoc, err := json.Marshal(core.object())
	if err != nil {
		t.Fatal(err)
	}
	nested := renderList(t, map[string]any{"kind": "DeploymentList", "items": []any{dest.object()}})
	stream := bytes.Join([][]byte{coreDoc, []byte("null"), nested}, []byte("\n"))
	render, err := lp.ParseRender(bytes.NewReader(stream))
	if err != nil {
		t.Fatalf("ParseRender: %v", err)
	}
	c, d := targets()
	report, err := lp.Check(render, c, d)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if report.Verdict() != lp.Pass {
		t.Errorf("verdict = %s, want PASS\n%s", report.Verdict(), text(t, report))
	}
}

func TestCheckLookupErrors(t *testing.T) {
	core, dest := g2Core(), g2Dest()
	twin := g2Core()
	twin.namespace = "ns-b"
	render, err := lp.ParseRender(bytesReader(renderList(t, core.object(), dest.object(), twin.object())))
	if err != nil {
		t.Fatal(err)
	}
	c, d := targets()
	if _, err := lp.Check(render, c, d); !errors.Is(err, lp.ErrAmbiguous) {
		t.Errorf("two namespaces: err = %v, want ErrAmbiguous", err)
	}
	c.Namespace = "ns-b"
	if _, err := lp.Check(render, c, d); err != nil {
		t.Errorf("namespace narrows the match: %v", err)
	}
	c.Kind = "deployment"
	if _, err := lp.Check(render, c, d); err != nil {
		t.Errorf("kind matches without case: %v", err)
	}
	if _, err := lp.Check(render, lp.Target{Kind: "Deployment", Name: "nope", Container: "core"}, d); !errors.Is(err, lp.ErrNotFound) {
		t.Errorf("missing workload: err = %v, want ErrNotFound", err)
	}
	if _, err := lp.Check(render, c, lp.Target{Kind: "Deployment", Name: "api-dest", Container: "nope"}); !errors.Is(err, lp.ErrNotFound) {
		t.Errorf("missing container: err = %v, want ErrNotFound", err)
	}
	if _, err := lp.Check(nil, c, d); err == nil {
		t.Error("nil render: want an error")
	}
	cm := configMap("core", "ns-a", nil)
	cm["kind"] = "Deployment"
	cm["spec"] = "not an object"
	broken, err := lp.ParseRender(bytesReader(renderList(t, cm, dest.object())))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lp.Check(broken, lp.Target{Kind: "Deployment", Name: "core", Container: "core"}, d); err == nil {
		t.Error("a workload whose spec is not an object: want an error")
	}
	if _, err := lp.ParseRender(strings.NewReader("")); !errors.Is(err, lp.ErrEmpty) {
		t.Errorf("empty input: err = %v, want ErrEmpty", err)
	}
}

func TestReportVerdictAndText(t *testing.T) {
	if got := (lp.Report{}).Verdict(); got != lp.Unknown {
		t.Errorf("empty report verdict = %s, want UNKNOWN (nothing was proven)", got)
	}
	report := check(t, g2Core().object(), g2Dest().object())
	out := text(t, report)
	if !strings.HasPrefix(out, "CHECK") || !strings.HasSuffix(out, "verdict: PASS\n") {
		t.Errorf("text layout:\n%s", out)
	}
	if err := report.WriteText(failWriter{}); err == nil {
		t.Error("a failing writer must surface its error")
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, errors.New("write refused") }
