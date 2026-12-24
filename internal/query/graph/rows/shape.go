// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package rows

import (
	"reflect"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
)

const neo4jDBTypePkgPath = "github.com/neo4j/neo4j-go-driver/v5/neo4j/dbtype"

// GraphNode holds the decoded fields of a Neo4j driver node without exposing
// driver types outside the graph/rows seam.
type GraphNode struct {
	ElementID string
	Labels    []string
	Props     map[string]any
}

// GraphRelationship holds the decoded fields of a Neo4j driver relationship
// without exposing driver types outside the graph/rows seam.
type GraphRelationship struct {
	ElementID      string
	StartElementID string
	EndElementID   string
	Type           string
	Props          map[string]any
}

// GraphPath holds the decoded nodes and relationships of a Neo4j driver path
// without exposing driver types outside the graph/rows seam.
type GraphPath struct {
	Nodes         []GraphNode
	Relationships []GraphRelationship
}

func unwrapNeo4jDBTypeStruct(raw any, typeName string) (reflect.Value, bool) {
	if raw == nil {
		return reflect.Value{}, false
	}
	rv := reflect.ValueOf(raw)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, false
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return reflect.Value{}, false
	}
	rt := rv.Type()
	if rt.PkgPath() != neo4jDBTypePkgPath || rt.Name() != typeName {
		return reflect.Value{}, false
	}
	return rv, true
}

func reflectStringField(rv reflect.Value, name string) (string, bool) {
	f := rv.FieldByName(name)
	if !f.IsValid() || f.Kind() != reflect.String {
		return "", false
	}
	return f.String(), true
}

func reflectStringSliceField(rv reflect.Value, name string) ([]string, bool) {
	f := rv.FieldByName(name)
	if !f.IsValid() || f.Kind() != reflect.Slice || !f.CanInterface() {
		return nil, false
	}
	labels, ok := f.Interface().([]string)
	if !ok {
		return nil, false
	}
	return labels, true
}

func reflectPropsField(rv reflect.Value, name string) (map[string]any, bool) {
	f := rv.FieldByName(name)
	if !f.IsValid() || f.Kind() != reflect.Map || !f.CanInterface() {
		return nil, false
	}
	props, ok := f.Interface().(map[string]any)
	if !ok {
		return nil, false
	}
	return props, true
}

func graphNodeFromReflect(rv reflect.Value) (GraphNode, bool) {
	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return GraphNode{}, false
	}
	elementID, ok := reflectStringField(rv, "ElementId")
	if !ok {
		return GraphNode{}, false
	}
	labels, ok := reflectStringSliceField(rv, "Labels")
	if !ok {
		return GraphNode{}, false
	}
	props, ok := reflectPropsField(rv, "Props")
	if !ok {
		return GraphNode{}, false
	}
	return GraphNode{
		ElementID: elementID,
		Labels:    labels,
		Props:     props,
	}, true
}

func graphRelationshipFromReflect(rv reflect.Value) (GraphRelationship, bool) {
	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return GraphRelationship{}, false
	}
	elementID, ok := reflectStringField(rv, "ElementId")
	if !ok {
		return GraphRelationship{}, false
	}
	startElementID, ok := reflectStringField(rv, "StartElementId")
	if !ok {
		return GraphRelationship{}, false
	}
	endElementID, ok := reflectStringField(rv, "EndElementId")
	if !ok {
		return GraphRelationship{}, false
	}
	relType, ok := reflectStringField(rv, "Type")
	if !ok {
		return GraphRelationship{}, false
	}
	props, ok := reflectPropsField(rv, "Props")
	if !ok {
		return GraphRelationship{}, false
	}
	return GraphRelationship{
		ElementID:      elementID,
		StartElementID: startElementID,
		EndElementID:   endElementID,
		Type:           relType,
		Props:          props,
	}, true
}

func graphPathFromReflect(rv reflect.Value) (GraphPath, bool) {
	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return GraphPath{}, false
	}
	nodesField := rv.FieldByName("Nodes")
	relsField := rv.FieldByName("Relationships")
	if !nodesField.IsValid() || nodesField.Kind() != reflect.Slice ||
		!relsField.IsValid() || relsField.Kind() != reflect.Slice {
		return GraphPath{}, false
	}
	nodes := make([]GraphNode, nodesField.Len())
	for i := range nodes {
		node, ok := graphNodeFromReflect(nodesField.Index(i))
		if !ok {
			return GraphPath{}, false
		}
		nodes[i] = node
	}
	rels := make([]GraphRelationship, relsField.Len())
	for i := range rels {
		rel, ok := graphRelationshipFromReflect(relsField.Index(i))
		if !ok {
			return GraphPath{}, false
		}
		rels[i] = rel
	}
	return GraphPath{Nodes: nodes, Relationships: rels}, true
}

// GraphNodeFromValue decodes a neo4j.Node or non-nil *neo4j.Node into a
// driver-neutral GraphNode without importing the Neo4j driver outside
// internal/graphread.
func GraphNodeFromValue(raw any) (GraphNode, bool) {
	rv, ok := unwrapNeo4jDBTypeStruct(raw, "Node")
	if !ok {
		return GraphNode{}, false
	}
	return graphNodeFromReflect(rv)
}

// GraphNodeSlice converts a typed []neo4j.Node slice into []any so callers
// outside the driver seam can iterate driver node slices without importing
// neo4j-go-driver. Returns (nil, false) when raw is not a []neo4j.Node.
func GraphNodeSlice(raw any) ([]any, bool) {
	if raw == nil {
		return nil, false
	}
	rv := reflect.ValueOf(raw)
	if rv.Kind() != reflect.Slice {
		return nil, false
	}
	elem := rv.Type().Elem()
	if elem.Kind() != reflect.Struct || elem.PkgPath() != neo4jDBTypePkgPath || elem.Name() != "Node" {
		return nil, false
	}
	out := make([]any, rv.Len())
	for i := range out {
		out[i] = rv.Index(i).Interface()
	}
	return out, true
}

// GraphRelationshipFromValue decodes a neo4j.Relationship or non-nil
// *neo4j.Relationship into a driver-neutral GraphRelationship.
func GraphRelationshipFromValue(raw any) (GraphRelationship, bool) {
	rv, ok := unwrapNeo4jDBTypeStruct(raw, "Relationship")
	if !ok {
		return GraphRelationship{}, false
	}
	return graphRelationshipFromReflect(rv)
}

// GraphPathFromValue decodes a neo4j.Path or non-nil *neo4j.Path into a
// driver-neutral GraphPath.
func GraphPathFromValue(raw any) (GraphPath, bool) {
	rv, ok := unwrapNeo4jDBTypeStruct(raw, "Path")
	if !ok {
		return GraphPath{}, false
	}
	return graphPathFromReflect(rv)
}

// GraphPathNodeProps returns one projected path node's property map.
//
// It lives here because internal/query's depguard rule query-no-graph-driver
// keeps the Bolt driver's types in the handful of driver-owning files and
// packages, and its own message names the remedy: reach the graph through a
// port or an existing driver-owning file. Callers that only need a property
// off a node in a nodes(path) projection -- the NornicDB inheritance walk's
// interior grant filter, for one -- take this instead of importing the driver
// themselves. The implementation moved from root's neo4j.go for #6060 so a
// handler-family subpackage can decode a path node without importing root.
//
// The second result reports whether the value was a node shape at all, so a
// caller can fail closed on something it does not understand rather than
// treat it as a node with no properties.
func GraphPathNodeProps(node any) (map[string]any, bool) {
	if decoded, ok := GraphNodeFromValue(node); ok {
		return decoded.Props, true
	}
	if value, ok := node.(map[string]any); ok {
		if props, ok := value["properties"].(map[string]any); ok {
			return props, true
		}
		return value, true
	}
	return nil, false
}

// RouteToCallerEntityFromChain decodes the route-to-caller entity's identity
// fields from a nodes(path) value, reading the LAST node in the chain. The
// route-to-caller relationship reads anchor the known handler as the path
// start and project raw nodes(path) because NornicDB corrupts a
// CALL-subquery computed projection over path nodes (#5287); the far
// endpoint is the discovered caller/callee. nodes(path) is a neo4j.Node on
// both backends, with a map[string]any fallback. Returns nil when the chain
// is empty or its last element is not a node. The implementation moved from
// root's neo4j.go for #6060 so a handler-family subpackage can decode a
// route-to-caller chain without importing root.
func RouteToCallerEntityFromChain(chain any) map[string]any {
	props := lastChainNodeProps(chain)
	if props == nil {
		return nil
	}
	entityID := querycontract.StringVal(props, "id")
	if entityID == "" {
		entityID = querycontract.StringVal(props, "uid")
	}
	filePath := querycontract.StringVal(props, "file_path")
	if filePath == "" {
		filePath = querycontract.StringVal(props, "relative_path")
	}
	return map[string]any{
		"entity_id":  entityID,
		"name":       querycontract.StringVal(props, "name"),
		"file_path":  filePath,
		"repo_id":    querycontract.StringVal(props, "repo_id"),
		"language":   querycontract.StringVal(props, "language"),
		"start_line": querycontract.IntVal(props, "start_line"),
		"end_line":   querycontract.IntVal(props, "end_line"),
	}
}

// lastChainNodeProps returns the property map of the last node in a
// nodes(path) value, decoding both the neo4j.Node driver shape and a
// map[string]any fallback.
func lastChainNodeProps(chain any) map[string]any {
	items, ok := chain.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	props, ok := GraphPathNodeProps(items[len(items)-1])
	if !ok {
		return nil
	}
	return props
}

// GraphSemanticMetadataProjection returns the shared Cypher RETURN-clause
// projection fragment for an entity's optional semantic metadata columns,
// used by every entity read that populates graphResultMetadata-shaped rows.
// The implementation moved from root's language_query_entities.go for #6060;
// see doc.go for why it lives here rather than in querycontract.
func GraphSemanticMetadataProjection() string {
	return `
		       e.docstring as docstring,
		       e.class_context as class_context,
		       e.method_kind as method_kind,
		       e.constructor_kind as constructor_kind,
		       e.annotation_kind as annotation_kind,
		       e.context as context,
		       e.type_annotation_count as type_annotation_count,
		       e.type_annotation_kinds as type_annotation_kinds,
		       e.type_parameters as type_parameters,
		       e.dead_code_root_kinds as dead_code_root_kinds,
		       e.type_alias_kind as type_alias_kind,
		       e.framework as framework,
		       e.module_kind as module_kind,
		       e.jsx_fragment_shorthand as jsx_fragment_shorthand,
		       e.component_type_assertion as component_type_assertion,
		       e.component_wrapper_kind as component_wrapper_kind,
		       e.protocol as protocol,
		       e.implemented_for as implemented_for,
		       e.attribute_kind as attribute_kind,
		       e.value as value,
		       e.declaration_merge_group as declaration_merge_group,
		       e.declaration_merge_count as declaration_merge_count,
		       e.declaration_merge_kinds as declaration_merge_kinds,
		       e.kind as kind,
		       e.target_kind as target_kind,
		       e.type as type,
		       e.decorators as decorators,
		       e.async as async,
		       e.semantic_kind as semantic_kind,
		       e.metaclass as metaclass,
		       e.source as source,
		       e.terraform_source as terraform_source,
		       e.config_path as config_path,
		       e.includes as includes,
		       e.inputs as inputs,
		       e.locals as locals,
		       e.deployment_name as deployment_name,
		       e.repo_name as entity_repo_name,
		       e.create_deploy as create_deploy,
		       e.cluster_name as cluster_name,
		       e.zone_id as zone_id,
		       e.deploy_entry_point as deploy_entry_point,
		       e.qualified_name as qualified_name,
		       e.sql_entity_type as sql_entity_type,
		       e.schema as schema,
		       e.data_type as data_type,
		       e.table_name as table_name,
		       e.column_name as column_name,
		       e.routine_kind as routine_kind,
		       e.function_language as function_language`
}
