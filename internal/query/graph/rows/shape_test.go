// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rows

import (
	"reflect"
	"testing"

	neo4jdriver "github.com/neo4j/neo4j-go-driver/v5/neo4j"
)

func TestGraphNodeFromValueAndSlice(t *testing.T) {
	t.Parallel()

	driverNode := neo4jdriver.Node{
		ElementId: "node-1",
		Labels:    []string{"Function"},
		Props:     map[string]any{"id": "e1", "name": "run"},
	}

	for _, tc := range []struct {
		name  string
		input any
		want  bool
	}{
		{name: "value", input: driverNode, want: true},
		{name: "pointer", input: &driverNode, want: true},
		{name: "nil pointer", input: (*neo4jdriver.Node)(nil), want: false},
		{name: "map fallback not driver node", input: map[string]any{"id": "e1"}, want: false},
	} {
		got, ok := GraphNodeFromValue(tc.input)
		if ok != tc.want {
			t.Fatalf("%s: ok = %t, want %t", tc.name, ok, tc.want)
		}
		if ok && (got.ElementID != "node-1" || !reflect.DeepEqual(got.Labels, driverNode.Labels) || got.Props["id"] != "e1") {
			t.Fatalf("%s: got = %+v", tc.name, got)
		}
	}

	slice, ok := GraphNodeSlice([]neo4jdriver.Node{driverNode})
	if !ok || len(slice) != 1 {
		t.Fatalf("GraphNodeSlice(non-empty) = (%v, %t), want len 1 true", slice, ok)
	}
	emptySlice, ok := GraphNodeSlice([]neo4jdriver.Node{})
	if !ok || len(emptySlice) != 0 {
		t.Fatalf("GraphNodeSlice(empty) = (%v, %t), want len 0 true", emptySlice, ok)
	}
	if _, ok := GraphNodeSlice([]string{"not-nodes"}); ok {
		t.Fatal("GraphNodeSlice([]string) = true, want false")
	}
}

func TestGraphRelationshipAndPathFromValue(t *testing.T) {
	t.Parallel()

	rel := neo4jdriver.Relationship{
		ElementId:      "rel-1",
		StartElementId: "node-a",
		EndElementId:   "node-b",
		Type:           "CALLS",
		Props:          map[string]any{"confidence": 0.9},
	}
	for _, tc := range []struct {
		name  string
		input any
		want  bool
	}{
		{name: "value", input: rel, want: true},
		{name: "pointer", input: &rel, want: true},
		{name: "nil pointer", input: (*neo4jdriver.Relationship)(nil), want: false},
		{name: "string", input: "CALLS", want: false},
	} {
		got, ok := GraphRelationshipFromValue(tc.input)
		if ok != tc.want {
			t.Fatalf("%s: ok = %t, want %t", tc.name, ok, tc.want)
		}
		if ok && (got.Type != "CALLS" || got.StartElementID != "node-a" || got.EndElementID != "node-b" || got.Props["confidence"] != 0.9) {
			t.Fatalf("%s: got = %+v", tc.name, got)
		}
	}

	path := neo4jdriver.Path{
		Nodes:         []neo4jdriver.Node{{ElementId: "node-a", Labels: []string{"Service"}}},
		Relationships: []neo4jdriver.Relationship{rel},
	}
	for _, tc := range []struct {
		name  string
		input any
		want  bool
	}{
		{name: "value", input: path, want: true},
		{name: "pointer", input: &path, want: true},
		{name: "nil pointer", input: (*neo4jdriver.Path)(nil), want: false},
		{name: "int", input: 42, want: false},
	} {
		got, ok := GraphPathFromValue(tc.input)
		if ok != tc.want {
			t.Fatalf("%s: ok = %t, want %t", tc.name, ok, tc.want)
		}
		if ok && (len(got.Nodes) != 1 || len(got.Relationships) != 1 || got.Nodes[0].ElementID != "node-a") {
			t.Fatalf("%s: got = %+v", tc.name, got)
		}
	}
}

func TestGraphPathNodePropsAndRouteToCallerEntityFromChain(t *testing.T) {
	t.Parallel()

	if props, ok := GraphPathNodeProps(neo4jdriver.Node{Props: map[string]any{"k": "v"}}); !ok || props["k"] != "v" {
		t.Fatalf("GraphPathNodeProps(node) = (%v, %t)", props, ok)
	}
	if props, ok := GraphPathNodeProps(map[string]any{"properties": map[string]any{"k": "nested"}}); !ok || props["k"] != "nested" {
		t.Fatalf("GraphPathNodeProps(nested) = (%v, %t)", props, ok)
	}
	if _, ok := GraphPathNodeProps("bad"); ok {
		t.Fatal("GraphPathNodeProps(string) = true, want false")
	}

	got := RouteToCallerEntityFromChain([]any{
		neo4jdriver.Node{Props: map[string]any{"id": "first"}},
		neo4jdriver.Node{Props: map[string]any{"uid": "u2", "name": "fn", "relative_path": "a.go", "repo_id": "r1", "language": "go"}},
	})
	if got["entity_id"] != "u2" || got["file_path"] != "a.go" || got["name"] != "fn" {
		t.Fatalf("RouteToCallerEntityFromChain = %v", got)
	}
	if RouteToCallerEntityFromChain([]any{"bad"}) != nil {
		t.Fatal("RouteToCallerEntityFromChain(bad tail) != nil")
	}
}

func TestReflectDecodersFailClosedOnMalformedStructs(t *testing.T) {
	t.Parallel()

	type Node struct {
		ElementId string
		Labels    []string
		Props     map[string]any
	}
	type Relationship struct {
		ElementId      string
		StartElementId string
		EndElementId   string
		Type           string
		Props          map[string]any
	}
	type Path struct {
		Nodes         []Node
		Relationships []Relationship
	}

	// Same type names in the wrong package must fail closed.
	if _, ok := GraphNodeFromValue(Node{ElementId: "n1"}); ok {
		t.Fatal("GraphNodeFromValue(local Node) = true, want false")
	}
	if _, ok := GraphRelationshipFromValue(Relationship{ElementId: "r1"}); ok {
		t.Fatal("GraphRelationshipFromValue(local Relationship) = true, want false")
	}
	if _, ok := GraphPathFromValue(Path{}); ok {
		t.Fatal("GraphPathFromValue(local Path) = true, want false")
	}

	// Zero-value driver structs remain valid (nil Labels/Props/Nodes/Relationships).
	if got, ok := GraphNodeFromValue(neo4jdriver.Node{}); !ok || got.ElementID != "" {
		t.Fatalf("GraphNodeFromValue(zero neo4j.Node) = (%+v, %t), want ok=true", got, ok)
	}
	if got, ok := GraphRelationshipFromValue(neo4jdriver.Relationship{}); !ok || got.Type != "" {
		t.Fatalf("GraphRelationshipFromValue(zero neo4j.Relationship) = (%+v, %t), want ok=true", got, ok)
	}
	if got, ok := GraphPathFromValue(neo4jdriver.Path{}); !ok || len(got.Nodes) != 0 || len(got.Relationships) != 0 {
		t.Fatalf("GraphPathFromValue(zero neo4j.Path) = (%+v, %t), want ok=true", got, ok)
	}

	// Malformed node shapes must return ok=false with zero panics.
	malformedNodes := []struct {
		name string
		val  reflect.Value
	}{
		{name: "invalid reflect.Value", val: reflect.Value{}},
		{name: "non-struct", val: reflect.ValueOf("not-a-struct")},
		{name: "missing ElementId", val: reflect.ValueOf(struct {
			Labels []string
			Props  map[string]any
		}{})},
		{name: "non-string ElementId", val: reflect.ValueOf(struct {
			ElementId int
			Labels    []string
			Props     map[string]any
		}{ElementId: 7})},
		{name: "missing Labels", val: reflect.ValueOf(struct {
			ElementId string
			Props     map[string]any
		}{ElementId: "n1"})},
		{name: "wrong Labels element type", val: reflect.ValueOf(struct {
			ElementId string
			Labels    []int
			Props     map[string]any
		}{ElementId: "n1", Labels: []int{1}})},
		{name: "missing Props", val: reflect.ValueOf(struct {
			ElementId string
			Labels    []string
		}{ElementId: "n1"})},
		{name: "wrong Props map type", val: reflect.ValueOf(struct {
			ElementId string
			Labels    []string
			Props     map[string]string
		}{ElementId: "n1", Props: map[string]string{"k": "v"}})},
	}
	for _, tc := range malformedNodes {
		if got, ok := graphNodeFromReflect(tc.val); ok {
			t.Errorf("graphNodeFromReflect(%s) = (%+v, true), want ok=false", tc.name, got)
		}
	}

	// Malformed relationship shapes must return ok=false with zero panics.
	malformedRels := []struct {
		name string
		val  reflect.Value
	}{
		{name: "invalid reflect.Value", val: reflect.Value{}},
		{name: "non-struct", val: reflect.ValueOf(123)},
		{name: "missing ElementId", val: reflect.ValueOf(struct {
			StartElementId string
			EndElementId   string
			Type           string
			Props          map[string]any
		}{})},
		{name: "missing StartElementId", val: reflect.ValueOf(struct {
			ElementId    string
			EndElementId string
			Type         string
			Props        map[string]any
		}{})},
		{name: "non-string EndElementId", val: reflect.ValueOf(struct {
			ElementId      string
			StartElementId string
			EndElementId   int
			Type           string
			Props          map[string]any
		}{})},
		{name: "missing Type", val: reflect.ValueOf(struct {
			ElementId      string
			StartElementId string
			EndElementId   string
			Props          map[string]any
		}{})},
		{name: "wrong Props type", val: reflect.ValueOf(struct {
			ElementId      string
			StartElementId string
			EndElementId   string
			Type           string
			Props          string
		}{})},
	}
	for _, tc := range malformedRels {
		if got, ok := graphRelationshipFromReflect(tc.val); ok {
			t.Errorf("graphRelationshipFromReflect(%s) = (%+v, true), want ok=false", tc.name, got)
		}
	}

	// Malformed path shapes must return ok=false with zero panics.
	malformedPaths := []struct {
		name string
		val  reflect.Value
	}{
		{name: "invalid reflect.Value", val: reflect.Value{}},
		{name: "non-struct", val: reflect.ValueOf([]int{1})},
		{name: "missing Nodes", val: reflect.ValueOf(struct {
			Relationships []Relationship
		}{})},
		{name: "missing Relationships", val: reflect.ValueOf(struct {
			Nodes []Node
		}{})},
		{name: "non-slice Nodes", val: reflect.ValueOf(struct {
			Nodes         string
			Relationships []Relationship
		}{Nodes: "not-a-slice"})},
		{name: "non-slice Relationships", val: reflect.ValueOf(struct {
			Nodes         []Node
			Relationships int
		}{Relationships: 9})},
		{name: "bad node element inside Nodes slice", val: reflect.ValueOf(struct {
			Nodes         []struct{ ElementId int }
			Relationships []Relationship
		}{Nodes: []struct{ ElementId int }{{ElementId: 1}}})},
		{name: "bad rel element inside Relationships slice", val: reflect.ValueOf(struct {
			Nodes         []Node
			Relationships []struct{ Type int }
		}{
			Nodes:         []Node{{ElementId: "n1"}},
			Relationships: []struct{ Type int }{{Type: 2}},
		})},
	}
	for _, tc := range malformedPaths {
		if got, ok := graphPathFromReflect(tc.val); ok {
			t.Errorf("graphPathFromReflect(%s) = (%+v, true), want ok=false", tc.name, got)
		}
	}
}
