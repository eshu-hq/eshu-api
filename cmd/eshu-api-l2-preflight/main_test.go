// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envVar(name, value string) map[string]any { return map[string]any{"name": name, "value": value} }

func deployment(name, container string, env ...any) map[string]any {
	return map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": name, "namespace": "sentnsz9"},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{
			"containers": []any{map[string]any{"name": container, "image": "senthostz9/img:1", "env": env}},
		}}},
	}
}

func egressDenyPolicy() map[string]any {
	return map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy",
		"metadata": map[string]any{"name": "sentegressz9", "namespace": "sentnsz9"},
		"spec": map[string]any{
			"podSelector": map[string]any{},
			"policyTypes": []any{"Egress"},
		},
	}
}

func render(t *testing.T, objs ...any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"kind": "List", "items": objs})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func passingRender(t *testing.T) []byte {
	return render(t,
		deployment("sentcorez9", "core"),
		deployment("sentdestz9", "api",
			envVar("ESHU_API_AUTH_COMPUTE", "1"),
			envVar("ESHU_API_AUTH_READ_DSN", "postgres://senthostz9/r"),
			envVar("ESHU_API_AUTH_SESSION_DSN", "postgres://senthostz9/s"),
			envVar("ESHU_API_AUTH_AUDIT_DSN", "postgres://senthostz9/a"),
			envVar("ESHU_API_AUTH_ADMIN_READ_DSN", "postgres://senthostz9/ar"),
			envVar("ESHU_API_AUTH_SESSION_WRITE_DSN", "postgres://senthostz9/sw"),
			envVar("ESHU_API_AUTH_IDENTITY_LOGIN_DSN", "postgres://senthostz9/il"),
			envVar("ESHU_API_AUTH_IDENTITY_WRITE_DSN", "postgres://senthostz9/iw"),
			envVar("ESHU_API_AUTH_ADMIN_WRITE_DSN", "postgres://senthostz9/aw"),
			envVar("ESHU_API_AUTH_PROVIDER_WRITE_DSN", "postgres://senthostz9/pw"),
			envVar("ESHU_API_AUTH_PROVIDER_READ_DSN", "postgres://senthostz9/pr"),
			envVar("ESHU_API_AUTH_PROVIDER_PROBE_DSN", "postgres://senthostz9/pp"),
			envVar("ESHU_API_AUTH_SAML_LOGIN_DSN", "postgres://senthostz9/sl"),
			envVar("ESHU_API_KEY", "sentkeyz9"),
		),
		egressDenyPolicy(),
	)
}

var baseArgs = []string{"-core", "Deployment/sentcorez9", "-core-container", "core", "-dest", "Deployment/sentdestz9", "-dest-container", "api"}

func runWith(t *testing.T, args []string, stdin []byte) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(args, bytes.NewReader(stdin), &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunPassExitsZero(t *testing.T) {
	code, out, errOut := runWith(t, baseArgs, passingRender(t))
	if code != 0 || !strings.HasSuffix(out, "verdict: PASS\n") {
		t.Fatalf("code = %d, out:\n%s\nstderr: %s", code, out, errOut)
	}
}

func TestRunFailAndUnknownExitOne(t *testing.T) {
	failing := render(t, deployment("sentcorez9", "core", envVar("ESHU_AUTH_RESOURCE_URI", "https://senthostz9")), deployment("sentdestz9", "api"))
	if code, out, _ := runWith(t, baseArgs, failing); code != 1 || !strings.Contains(out, "verdict: FAIL") {
		t.Errorf("FAIL render: code = %d, out:\n%s", code, out)
	}
	unknownDest := deployment("sentdestz9", "api", envVar("ESHU_API_KEY", "k"))
	spec := unknownDest["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)
	spec["containers"].([]any)[0].(map[string]any)["envFrom"] = []any{map[string]any{"secretRef": map[string]any{"name": "sentsecretz9"}}}
	unknown := render(t, deployment("sentcorez9", "core"), unknownDest)
	if code, out, _ := runWith(t, baseArgs, unknown); code != 1 || !strings.Contains(out, "verdict: UNKNOWN") {
		t.Errorf("UNKNOWN render: code = %d, out:\n%s", code, out)
	}
}

func TestRunReadsAFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "render.json")
	if err := os.WriteFile(path, passingRender(t), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := runWith(t, append([]string{"-f", path}, baseArgs...), nil); code != 0 {
		t.Fatalf("code = %d, out:\n%s\nstderr: %s", code, out, errOut)
	}
	code, _, errOut := runWith(t, append([]string{"-f", path + ".missing"}, baseArgs...), nil)
	if code != 2 || strings.Contains(errOut, "render.json") {
		t.Errorf("missing file: code = %d, stderr %q (must not echo the path)", code, errOut)
	}
}

func TestRunUsageAndInputErrorsExitTwo(t *testing.T) {
	cases := map[string]struct {
		args  []string
		stdin []byte
	}{
		"unknown flag":              {args: []string{"-nope"}},
		"missing targets":           {args: []string{"-core", "Deployment/sentcorez9"}},
		"target without a kind":     {args: []string{"-core", "sentcorez9", "-core-container", "c", "-dest", "Deployment/sentdestz9", "-dest-container", "api"}},
		"target with an empty name": {args: []string{"-core", "Deployment/", "-core-container", "c", "-dest", "Deployment/sentdestz9", "-dest-container", "api"}},
		"dest without a container":  {args: []string{"-core", "Deployment/sentcorez9", "-core-container", "core", "-dest", "Deployment/sentdestz9"}},
		"stray argument":            {args: append(append([]string{}, baseArgs...), "extra")},
		"bad json":                  {args: baseArgs, stdin: []byte(`{"kind":sentvalz9}`)},
		"workload not found":        {args: []string{"-core", "Deployment/sentcorez9x", "-core-container", "core", "-dest", "Deployment/sentdestz9", "-dest-container", "api"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			stdin := tc.stdin
			if stdin == nil {
				stdin = passingRender(t)
			}
			code, out, errOut := runWith(t, tc.args, stdin)
			if code != 2 {
				t.Errorf("code = %d, want 2; stderr %q", code, errOut)
			}
			for _, leak := range []string{"sentcorez9", "sentdestz9", "sentnsz9", "senthostz9", "sentkeyz9", "sentvalz9"} {
				if strings.Contains(out+errOut, leak) {
					t.Errorf("output leaks %q: stdout %q stderr %q", leak, out, errOut)
				}
			}
		})
	}
}

func TestRunNamespaceFlagsNarrowTheMatch(t *testing.T) {
	args := append(append([]string{}, baseArgs...), "-core-namespace", "sentnsz9", "-dest-namespace", "sentnsz9")
	if code, out, errOut := runWith(t, args, passingRender(t)); code != 0 {
		t.Fatalf("code = %d, out:\n%s\nstderr: %s", code, out, errOut)
	}
	args = append(append([]string{}, baseArgs...), "-core-namespace", "other")
	if code, _, _ := runWith(t, args, passingRender(t)); code != 2 {
		t.Errorf("a namespace that matches nothing: code = %d, want 2", code)
	}
}

func TestRunStdoutFailureExitsTwo(t *testing.T) {
	var errOut bytes.Buffer
	if code := run(baseArgs, bytes.NewReader(passingRender(t)), failWriter{}, &errOut); code != 2 {
		t.Errorf("code = %d, want 2", code)
	}
}

type failWriter struct{}

func (failWriter) Write([]byte) (int, error) { return 0, os.ErrClosed }
