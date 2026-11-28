// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"regexp"
	"strings"
	"unicode"
)

// writeKeywords are the Cypher clauses the allowlisted statement must
// never contain: the data-write clauses, plus the schema, security and
// administration command heads (DROP INDEX/CONSTRAINT, GRANT, DENY,
// REVOKE, ALTER, RENAME, START/STOP DATABASE, TERMINATE TRANSACTIONS)
// and USE, which redirects the session to another database. LOAD CSV is
// matched as two adjacent tokens; apoc. and dbms. are matched as
// namespace prefixes of a dotted name.
var writeKeywords = map[string]bool{
	"CREATE": true, "MERGE": true, "SET": true, "DELETE": true,
	"REMOVE": true, "DETACH": true, "FOREACH": true, "CALL": true,
	"DROP": true, "USE": true, "GRANT": true, "DENY": true,
	"REVOKE": true, "ALTER": true, "RENAME": true, "START": true,
	"STOP": true, "TERMINATE": true,
}

// writeNamespaces are procedure namespaces refused by prefix.
var writeNamespaces = map[string]bool{"APOC": true, "DBMS": true}

// stripCypherLiterals blanks string literals, backtick-quoted names, and
// comments so a keyword inside them is not judged as a clause. Quoted
// content is replaced by a single space.
func stripCypherLiterals(stmt string) string {
	var b strings.Builder
	runes := []rune(stmt)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case c == '/' && i+1 < len(runes) && runes[i+1] == '/':
			for i < len(runes) && runes[i] != '\n' {
				i++
			}
			b.WriteRune(' ')
		case c == '/' && i+1 < len(runes) && runes[i+1] == '*':
			i += 2
			for i+1 < len(runes) && (runes[i] != '*' || runes[i+1] != '/') {
				i++
			}
			i++
			b.WriteRune(' ')
		case c == '\'' || c == '"' || c == '`':
			quote := c
			i++
			for i < len(runes) && runes[i] != quote {
				if runes[i] == '\\' && quote != '`' {
					i++
				}
				i++
			}
			b.WriteRune(' ')
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}

// dottedName matches an identifier chain such as apoc.cypher.run or
// f.relative_path. Only the head of a chain can be a clause keyword; later
// segments are property names (n.set, n.offset), judged not a clause.
var dottedName = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*`)

// cypherWriteFindings returns every write-capable construct in stmt: a
// whole-word clause keyword (case-insensitive), the two-token LOAD CSV,
// or an apoc./dbms. namespaced call. Substring hits inside longer words
// (OFFSET, SETTINGS, CONTAINS, RECREATE) and property names after a dot
// are not findings; a keyword used as a label or map key is, on purpose,
// because a conservative refusal costs one allowlist review.
func cypherWriteFindings(stmt string) []string {
	clean := stripCypherLiterals(stmt)
	var findings []string
	prevLoad := false
	for _, loc := range dottedName.FindAllStringIndex(clean, -1) {
		chain := clean[loc[0]:loc[1]]
		// A chain that starts right after a dot or digit is a property or
		// a number suffix, not a clause head.
		if loc[0] > 0 {
			prev := rune(clean[loc[0]-1])
			if prev == '.' || unicode.IsDigit(prev) {
				continue
			}
		}
		head := strings.ToUpper(strings.SplitN(chain, ".", 2)[0])
		switch {
		case writeNamespaces[head] && strings.Contains(chain, "."):
			findings = append(findings, strings.ToLower(head)+".")
		case writeKeywords[head]:
			findings = append(findings, head)
		case head == "CSV" && prevLoad:
			findings = append(findings, "LOAD CSV")
		}
		prevLoad = head == "LOAD"
	}
	return findings
}
