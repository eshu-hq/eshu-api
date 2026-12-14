// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import "testing"

// TestCypherWriteFindings_CallAndStartCorrections pins the two
// mandatory corrections the production scanner carries over the
// naive promotion (ruling Q1.3): CALL { subqueries pass while
// procedure calls refuse, and START/STOP judge only at the
// statement head or before DATABASE so the legit (start:Label)
// variable passes.
func TestCypherWriteFindings_CallAndStartCorrections(t *testing.T) {
	t.Parallel()

	clean := []string{
		// The pilot's sql-table shape and the anchor-union shape.
		"CALL { MATCH (a) RETURN a UNION MATCH (b) RETURN b } RETURN a",
		"call{ MATCH (a) RETURN a } RETURN a",
		"MATCH (n) CALL { WITH n MATCH (n)-->(m) RETURN count(m) AS c } RETURN n, c",
		// Cypher 5 empty-scope subquery CALL () { ... } (buildNeo4jEntityContextAnchor).
		"CALL () { MATCH (a) RETURN a UNION MATCH (b) RETURN b } RETURN a",
		"call(){ MATCH (a) RETURN a } RETURN a",
		"CALL   (   )   { MATCH (a) RETURN a }",
		"CALL\n(\t)\r\n{ MATCH (a) RETURN a } RETURN a",
		"CALL /* a */ ( /* b */ ) /* c */ { MATCH (a) RETURN a } RETURN a",
		"CALL // c1\n( // c2\r) // c3\n{ MATCH (a) RETURN a } RETURN a",
		"MATCH (n) CALL () { MATCH (n)-->(m) RETURN count(m) AS c } RETURN n, c",
		"// bare-cr comment\rMATCH (n) RETURN n",
		"CALL () {\n\t\t\tMATCH (e:Function|Class|Repository {uid: $entity_id}) WHERE e.id = $entity_id\n\t\t\tRETURN e\n\t\t\tUNION\n\t\t\tMATCH (e:Workload|WorkloadInstance {id: $entity_id})\n\t\t\tRETURN e\n\t\t}\n\t\tWITH e, head([i IN range(0, 4) WHERE [\"Function\", \"Class\", \"Repository\", \"Workload\", \"WorkloadInstance\"][i] IN labels(e) | i]) AS anchor_rank\n\t\tORDER BY anchor_rank\n\t\tLIMIT 1\n\t\tOPTIONAL MATCH (e)<-[:CONTAINS]-(r:Repository) RETURN e, r",
		// Cypher 5 variable-scope subquery CALL (a, b) { ... }: the
		// importing form of CALL { WITH a, b ... }, read-only unless its
		// body writes (the body is still scanned). Pinned core reads use
		// it: the bounded infra relationships read (infra_scope.go
		// infraRelationshipCypher), code chain (codequery/chain), code
		// relationship resolution (codemodel), and the deployed-infra
		// security enrichment.
		"CALL (x) { MATCH (x) RETURN x }",
		"MATCH (n) CALL (n) { MATCH (n)-[r]->(t) RETURN collect(t) AS outgoing } RETURN n, outgoing",
		"MATCH (start), (end) CALL (start, end) { MATCH p = (start)-[*1..3]->(end) RETURN p } RETURN p",
		"MATCH (e), (f), (repo) CALL (e,f , repo) { MATCH (e)-->(f) RETURN count(*) AS c } RETURN c",
		"call(n){ MATCH (n) RETURN n } RETURN n",
		"CALL /* a */ ( /* b */ n /* c */ ) /* d */ { MATCH (n) RETURN n } RETURN n",
		"CALL\n(\tn_1,\r\nm2\t)\n{ MATCH (n_1) RETURN n_1 } RETURN n_1",
		// The entity-map traversal variable.
		"MATCH (start:Repository)-[:DEPENDS_ON*1..3]->(dep) RETURN dep",
		"MATCH (stop:Repository) RETURN stop.name",
		"MATCH (n) RETURN n.start, n.stop",
	}
	for _, stmt := range clean {
		if got := cypherWriteFindings(stmt); len(got) != 0 {
			t.Errorf("cypherWriteFindings(%q) = %v, want none", stmt, got)
		}
	}

	flagged := map[string]string{
		"CALL db.labels() YIELD label RETURN label":              "CALL",
		"call apoc.cypher.run('x', {})":                          "CALL",
		"MATCH (n) CALL db.labels() RETURN n":                    "CALL",
		"CALL (*) { MATCH (a) RETURN a }":                        "CALL",
		"CALL (x, *) { MATCH (a) RETURN a }":                     "CALL",
		"CALL (x,) { MATCH (a) RETURN a }":                       "CALL",
		"CALL (,x) { MATCH (a) RETURN a }":                       "CALL",
		"CALL (x y) { MATCH (a) RETURN a }":                      "CALL",
		"CALL (x.y) { MATCH (a) RETURN a }":                      "CALL",
		"CALL (1x) { MATCH (a) RETURN a }":                       "CALL",
		"CALL (x) RETURN 1":                                      "CALL",
		"CALL (x)":                                               "CALL",
		"CALL (x":                                                "CALL",
		"CALL (n) { REMOVE n.x } IN TRANSACTIONS":                "REMOVE",
		"MATCH (n) CALL (n) { SET n.x = 1 }":                     "SET",
		"CALL () RETURN 1":                                       "CALL",
		"CALL () IN TRANSACTIONS":                                "CALL",
		"CALL (`x`) { MATCH (n) RETURN n }":                      "CALL",
		"CALL ('x') { MATCH (n) RETURN n }":                      "CALL",
		"CALL (\"x\") { MATCH (n) RETURN n }":                    "CALL",
		"CALL ()":                                                "CALL",
		"CALL (":                                                 "CALL",
		"call.x { MATCH (a) RETURN a }":                          "CALL",
		"call.proc()":                                            "CALL",
		"CALL () { CREATE (n) }":                                 "CREATE",
		"CALL (CREATE) { MATCH (n) RETURN n }":                   "CREATE",
		"CALL (x) { CALL db.labels() YIELD label RETURN label }": "CALL",
		"CALL { CREATE (n) } RETURN n":                           "CREATE",
		"// bare-cr comment\rCREATE (n)":                         "CREATE",
		"// bare-cr comment\rCALL () { CREATE (n) }":             "CREATE",
		"// bare-cr comment\rCALL db.labels()":                   "CALL",
		"START DATABASE neo4j":                                   "START",
		"stop database neo4j":                                    "STOP",
		"START MATCH (n) RETURN n":                               "START",
		"LOAD CSV WITH HEADERS FROM 'x' AS row RETURN row":       "LOAD CSV",
		"MATCH/**/ (n) SET n.x = 1":                              "SET",
		"match (n) /*x*/delete n":                                "DELETE",
	}
	for stmt, want := range flagged {
		found := cypherWriteFindings(stmt)
		hit := false
		for _, f := range found {
			if f == want {
				hit = true
			}
		}
		if !hit {
			t.Errorf("cypherWriteFindings(%q) = %v, want it to include %q", stmt, found, want)
		}
	}

	// The exported face judges identically.
	if got := WriteFindings("CALL { MATCH (a) RETURN a } RETURN a"); len(got) != 0 {
		t.Errorf("WriteFindings subquery = %v, want none", got)
	}
	if got := WriteFindings("CALL () { MATCH (a) RETURN a } RETURN a"); len(got) != 0 {
		t.Errorf("WriteFindings empty-scope subquery = %v, want none", got)
	}
	if got := WriteFindings("CREATE (n)"); len(got) != 1 || got[0] != "CREATE" {
		t.Errorf("WriteFindings create = %v, want [CREATE]", got)
	}
}
