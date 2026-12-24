// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"encoding/json"
	"reflect"
	"testing"
)

// TestTemplateLabelsEdgeShapes pins the unknown-vs-empty contract of
// templateLabels on the shapes the fixture corpus does not carry: a
// Pod's own labels, a malformed CronJob spec, a template-less spec,
// and a template whose metadata does not decode. Absent or broken
// metadata is unknown (nil, false), never an empty non-match.
func TestTemplateLabelsEdgeShapes(t *testing.T) {
	pod := &object{Kind: "Pod"}
	pod.Metadata.Labels = map[string]string{"app": "web", "tier": "edge"}

	cases := []struct {
		name string
		obj  *object
		want map[string]string
		ok   bool
	}{
		{"pod labels ride metadata", pod, map[string]string{"app": "web", "tier": "edge"}, true},
		{"cronjob malformed spec", &object{Kind: "CronJob", Spec: json.RawMessage(`{"jobTemplate":`)}, nil, false},
		{"deployment without template", &object{Kind: "Deployment", Spec: json.RawMessage(`{"replicas":2}`)}, nil, false},
		{"deployment template not an object", &object{Kind: "Deployment", Spec: json.RawMessage(`{"template":"nope"}`)}, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := templateLabels(tc.obj)
			if ok != tc.ok {
				t.Fatalf("templateLabels(%s) ok = %v, want %v", tc.obj.Kind, ok, tc.ok)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("templateLabels(%s) = %v, want %v", tc.obj.Kind, got, tc.want)
			}
		})
	}
}
