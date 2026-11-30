// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight_test

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/l2preflight"
)

// workload is a test builder for one rendered pod-template object. Its
// fields hold the raw Kubernetes JSON shapes, so a fixture reads like the
// manifest it stands for.
type workload struct {
	kind, name, namespace, container string
	image                            string
	env, envFrom, mounts, volumes    []any
	// labels are the pod-template labels, emitted as object metadata for a
	// Pod and as template metadata otherwise. Nil emits no metadata, which
	// reads as labels unknown.
	labels map[string]string
}

func (w workload) object() map[string]any {
	c := map[string]any{"name": w.container, "image": w.image}
	if w.env != nil {
		c["env"] = w.env
	}
	if w.envFrom != nil {
		c["envFrom"] = w.envFrom
	}
	if w.mounts != nil {
		c["volumeMounts"] = w.mounts
	}
	pod := map[string]any{"containers": []any{
		map[string]any{"name": "sidecar-" + w.container, "env": []any{lit("ESHU_AUTH_RESOURCE_URI", "https://sidecar.example")}},
		c,
	}}
	if w.volumes != nil {
		pod["volumes"] = w.volumes
	}
	meta := map[string]any{"name": w.name}
	if w.namespace != "" {
		meta["namespace"] = w.namespace
	}
	tmplMeta := func() map[string]any {
		if w.labels == nil {
			return map[string]any{"spec": pod}
		}
		return map[string]any{"metadata": map[string]any{"labels": w.labels}, "spec": pod}
	}
	var spec map[string]any
	switch w.kind {
	case "Pod":
		if w.labels != nil {
			meta["labels"] = w.labels
		}
		spec = pod
	case "CronJob":
		spec = map[string]any{"jobTemplate": map[string]any{"spec": map[string]any{"template": tmplMeta()}}}
	default:
		spec = map[string]any{"template": tmplMeta()}
	}
	return map[string]any{"apiVersion": "apps/v1", "kind": w.kind, "metadata": meta, "spec": spec}
}

func configMap(name, namespace string, data map[string]string) map[string]any {
	meta := map[string]any{"name": name}
	if namespace != "" {
		meta["namespace"] = namespace
	}
	return map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": meta, "data": data}
}

func lit(name, value string) any { return map[string]any{"name": name, "value": value} }

func secretKey(name, secret, key string) any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key}}}
}

func optionalSecretKey(name, secret, key string) any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": secret, "key": key, "optional": true}}}
}

func configMapKey(name, cm, key string, optional bool) any {
	ref := map[string]any{"name": cm, "key": key}
	if optional {
		ref["optional"] = true
	}
	return map[string]any{"name": name, "valueFrom": map[string]any{"configMapKeyRef": ref}}
}

func fieldRef(name string) any {
	return map[string]any{"name": name, "valueFrom": map[string]any{"fieldRef": map[string]any{"fieldPath": "metadata.name"}}}
}

func envFromConfigMap(cm, prefix string) any {
	src := map[string]any{"configMapRef": map[string]any{"name": cm}}
	if prefix != "" {
		src["prefix"] = prefix
	}
	return src
}

func envFromSecret(secret, prefix string) any {
	src := map[string]any{"secretRef": map[string]any{"name": secret}}
	if prefix != "" {
		src["prefix"] = prefix
	}
	return src
}

func mount(volume, path, subPath string) any {
	m := map[string]any{"name": volume, "mountPath": path}
	if subPath != "" {
		m["subPath"] = subPath
	}
	return m
}

func secretVolume(volume, secret string) any {
	return map[string]any{"name": volume, "secret": map[string]any{"secretName": secret}}
}

// g2Dest is a dest workload that passes every dest check: the flag on, all
// eleven auth DSNs (the G1 reader, the two G2 pools, the G3 admin_read, the
// G4 session_write, the G5a identity_login, the G5b identity_write, the G6a
// admin_write, the G6b provider_write, the G6c provider_read and the G7a
// saml_login pools) and
// the shared key from secrets, no local auth, no resource URI, no
// scoped-token file.
func g2Dest() workload {
	return workload{
		kind: "Deployment", name: "api-dest", namespace: "ns-a", container: "api", image: "registry.example/api:1",
		env: []any{
			lit("ESHU_API_AUTH_COMPUTE", "true"),
			secretKey("ESHU_API_AUTH_READ_DSN", "dsn-secret", "read"),
			secretKey("ESHU_API_AUTH_SESSION_DSN", "dsn-secret", "session"),
			secretKey("ESHU_API_AUTH_AUDIT_DSN", "dsn-secret", "audit"),
			secretKey("ESHU_API_AUTH_ADMIN_READ_DSN", "dsn-secret", "admin-read"),
			secretKey("ESHU_API_AUTH_SESSION_WRITE_DSN", "dsn-secret", "session-write"),
			secretKey("ESHU_API_AUTH_IDENTITY_LOGIN_DSN", "dsn-secret", "identity-login"),
			secretKey("ESHU_API_AUTH_IDENTITY_WRITE_DSN", "dsn-secret", "identity-write"),
			secretKey("ESHU_API_AUTH_ADMIN_WRITE_DSN", "dsn-secret", "admin-write"),
			secretKey("ESHU_API_AUTH_PROVIDER_WRITE_DSN", "dsn-secret", "provider-write"),
			secretKey("ESHU_API_AUTH_PROVIDER_READ_DSN", "dsn-secret", "provider-read"),
			secretKey("ESHU_API_AUTH_SAML_LOGIN_DSN", "dsn-secret", "saml-login"),
			secretKey("ESHU_API_KEY", "key-secret", "key"),
		},
	}
}

// g2Core is a core workload that passes every core check.
func g2Core() workload {
	return workload{
		kind: "Deployment", name: "core", namespace: "ns-a", container: "core", image: "registry.example/core:1",
		env: []any{secretKey("ESHU_API_KEY", "key-secret", "key")},
	}
}

func targets() (core, dest l2preflight.Target) {
	return l2preflight.Target{Kind: "Deployment", Name: "core", Container: "core"},
		l2preflight.Target{Kind: "Deployment", Name: "api-dest", Container: "api"}
}

// renderList encodes objs as one kubectl-style List document.
func renderList(t *testing.T, objs ...any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "List", "items": objs})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// check parses the render and runs the preflight with the default targets.
func check(t *testing.T, objs ...any) l2preflight.Report {
	t.Helper()
	render, err := l2preflight.ParseRender(bytes.NewReader(renderList(t, objs...)))
	if err != nil {
		t.Fatalf("ParseRender: %v", err)
	}
	core, dest := targets()
	report, err := l2preflight.Check(render, core, dest)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return report
}

// resultOf returns the single row of report for check id, variable and side,
// failing the test when there is not exactly one.
func resultOf(t *testing.T, report l2preflight.Report, id, variable, side string) l2preflight.Row {
	t.Helper()
	var found []l2preflight.Row
	for _, row := range report.Rows {
		if row.Check == id && row.Variable == variable && row.Side == side {
			found = append(found, row)
		}
	}
	if len(found) != 1 {
		t.Fatalf("rows for (%s, %s, %s) = %v, want exactly one; report:\n%s", id, variable, side, found, text(t, report))
	}
	return found[0]
}

func bytesReader(b []byte) io.Reader { return bytes.NewReader(b) }

func text(t *testing.T, report l2preflight.Report) string {
	t.Helper()
	var buf bytes.Buffer
	if err := report.WriteText(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}
