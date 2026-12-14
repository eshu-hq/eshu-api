// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package graphread

import (
	"regexp"
	"strings"
	"unicode"
)

// Production write-token scanner for the general QueryRunner (arbiter
// ruling Q1.3 on the impact L1 adapter). It is the test-time scan of
// the delta allowlist (formerly cypher_scan_test.go) promoted to a
// runtime gate: QueryRunner runs it on every statement before any
// session opens, so on Community Edition (no roles) it is the only
// in-process write barrier for that runner. It fails closed: a
// conservative refusal costs one reviewed scanner correction, never
// a silent write.
//
// Three corrections over the naive promotion, proven against the
// pinned impact, ecosystem, and entities corpora (query_runner_test.go,
// ecosystem_test.go, cypher_scan_test.go):
//
//   - CALL {, Cypher 5 empty-scope CALL () {, and Cypher 5 variable-scope
//     CALL (a, b) { (subqueries) are allowed; CALL <proc>, CALL (*) {, and
//     a scope list holding anything but plain identifiers are refused.
//     Banning CALL outright would reject the pilot's own sql-table
//     statement, anchor unions, and entity context subqueries. The
//     variable-scope form is the importing CALL { WITH a, b ... } spelled
//     the Cypher 5 way; the pinned core infra relationships read (since
//     coreserve v0.9.22), code chain, and code relationship resolution
//     use it. A subquery body is still scanned token by token, so a write
//     inside any of the three forms is still a finding.
//   - Relationship pattern variable bindings of the form [call:TYPE]
//     (immediately preceded by '[' and followed by ':') are allowed;
//     both graphSummaryNeo4jDegreeCypher and CallGraphMetricsEdgesCypher
//     bind -[call:CALLS]->, whereas a procedure CALL clause never sits
//     between '[' and ':'.
//   - START/STOP are findings only as the statement head or before
//     DATABASE (START/STOP DATABASE). As head-tokens-anywhere they
//     false-positive on the legit variable (start:Label ...) the
//     entity-map traversal binds.

// writeKeywords are the Cypher clauses a read statement must never
// contain: the data-write clauses, plus the schema, security and
// administration command heads (DROP INDEX/CONSTRAINT, GRANT, DENY,
// REVOKE, ALTER, RENAME, TERMINATE TRANSACTIONS) and USE, which
// redirects the session to another database. LOAD CSV is matched as
// two adjacent tokens; apoc. and dbms. are matched as namespace
// prefixes of a dotted name. CALL, START, and STOP are judged by
// position instead (see cypherWriteFindings).
var writeKeywords = map[string]bool{
	"CREATE": true, "MERGE": true, "SET": true, "DELETE": true,
	"REMOVE": true, "DETACH": true, "FOREACH": true,
	"DROP": true, "USE": true, "GRANT": true, "DENY": true,
	"REVOKE": true, "ALTER": true, "RENAME": true,
	"TERMINATE": true,
}

// writeNamespaces are procedure namespaces refused by prefix.
var writeNamespaces = map[string]bool{"APOC": true, "DBMS": true}

// stripCypherLiterals blanks string literals, backtick-quoted names, and
// comments so a keyword inside them is not judged as a clause. Comments
// become a single space; quoted strings and backticked names become
// " _ " so token boundaries stay separated and CALL (`x`) { never
// collapses into CALL () {.
func stripCypherLiterals(stmt string) string {
	var b strings.Builder
	runes := []rune(stmt)
	for i := 0; i < len(runes); i++ {
		c := runes[i]
		switch {
		case c == '/' && i+1 < len(runes) && runes[i+1] == '/':
			for i < len(runes) && runes[i] != '\n' && runes[i] != '\r' {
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
			b.WriteString(" _ ")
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

// scanToken is one judged identifier chain in the stripped statement:
// its full chain text, its upper-cased head, and its byte span
// [start, end) in the stripped text.
type scanToken struct {
	chain string
	head  string
	start int
	end   int
}

// scanTokens returns the judged tokens of the stripped statement in
// order. A chain that starts right after a dot or digit is a property
// or a number suffix, not a clause head, and is skipped.
func scanTokens(clean string) []scanToken {
	var tokens []scanToken
	for _, loc := range dottedName.FindAllStringIndex(clean, -1) {
		if loc[0] > 0 {
			prev := rune(clean[loc[0]-1])
			if prev == '.' || unicode.IsDigit(prev) {
				continue
			}
		}
		chain := clean[loc[0]:loc[1]]
		tokens = append(tokens, scanToken{
			chain: chain,
			head:  strings.ToUpper(strings.SplitN(chain, ".", 2)[0]),
			start: loc[0],
			end:   loc[1],
		})
	}
	return tokens
}

// cypherWriteFindings returns every write-capable construct in stmt: a
// whole-word clause keyword (case-insensitive), a procedure CALL, a
// statement-head or DATABASE-prefixed START/STOP, the two-token LOAD
// CSV, or an apoc./dbms. namespaced call. Substring hits inside longer
// words (OFFSET, SETTINGS, CONTAINS, RECREATE) and property names after
// a dot are not findings; a keyword used as a label or map key is, on
// purpose, because a conservative refusal costs one scanner review.
func cypherWriteFindings(stmt string) []string {
	clean := stripCypherLiterals(stmt)
	tokens := scanTokens(clean)
	var findings []string
	prevLoad := false
	for i, tok := range tokens {
		switch {
		case writeNamespaces[tok.head] && strings.Contains(tok.chain, "."):
			findings = append(findings, strings.ToLower(tok.head)+".")
		case tok.head == "CALL":
			if strings.Contains(tok.chain, ".") || (!callIsSubquery(clean, tok.end) && !callIsRelPatternBinding(clean, tok.start, tok.end)) {
				findings = append(findings, "CALL")
			}
		case tok.head == "START" || tok.head == "STOP":
			if i == 0 || nextHeadIs(tokens, i, "DATABASE") {
				findings = append(findings, tok.head)
			}
		case writeKeywords[tok.head]:
			findings = append(findings, tok.head)
		case tok.head == "CSV" && prevLoad:
			findings = append(findings, "LOAD CSV")
		}
		prevLoad = tok.head == "LOAD"
	}
	return findings
}

func skipCypherSpaces(clean string, i int) int {
	for i < len(clean) {
		switch clean[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

// callIsSubquery reports whether the CALL token ending at end is a
// subquery call: `CALL {`, Cypher 5 empty-scope `CALL () {`, or Cypher 5
// variable-scope `CALL (a, b) {` (with optional whitespace or stripped
// comments between tokens). The scope list must be plain identifiers
// separated by single commas; `*`, a dotted name, or a stripped literal
// (which stripCypherLiterals leaves as a lone `_`) is not a subquery.
func callIsSubquery(clean string, end int) bool {
	i := skipCypherSpaces(clean, end)
	if i >= len(clean) {
		return false
	}
	if clean[i] == '{' {
		return true
	}
	if clean[i] != '(' {
		return false
	}
	i, ok := skipCallScopeList(clean, skipCypherSpaces(clean, i+1))
	if !ok {
		return false
	}
	i = skipCypherSpaces(clean, i)
	return i < len(clean) && clean[i] == '{'
}

// skipCallScopeList consumes a CALL scope list that starts at i (just
// past the opening parenthesis and any spaces) through its closing
// parenthesis. It returns the index after the ')' and whether the list
// was empty or held only plain identifiers separated by commas.
func skipCallScopeList(clean string, i int) (int, bool) {
	if i < len(clean) && clean[i] == ')' {
		return i + 1, true
	}
	for {
		next := skipScopeIdentifier(clean, i)
		if next == i || clean[i:next] == "_" {
			return i, false
		}
		i = skipCypherSpaces(clean, next)
		if i >= len(clean) {
			return i, false
		}
		switch clean[i] {
		case ')':
			return i + 1, true
		case ',':
			i = skipCypherSpaces(clean, i+1)
		default:
			return i, false
		}
	}
}

// skipScopeIdentifier returns the index after the plain identifier
// ([A-Za-z_][A-Za-z0-9_]*) starting at i, or i when none starts there.
func skipScopeIdentifier(clean string, i int) int {
	j := i
	for j < len(clean) {
		c := clean[j]
		isLetter := c == '_' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
		if !isLetter && (j == i || c < '0' || c > '9') {
			break
		}
		j++
	}
	return j
}

// callIsRelPatternBinding reports whether the CALL token spanning
// [start, end) is a Cypher relationship pattern variable binding such
// as -[call:CALLS]->: preceded by '[' and followed by ':' (ignoring
// ASCII whitespace). A procedure CALL clause never sits between '['
// and ':'.
func callIsRelPatternBinding(clean string, start, end int) bool {
	return prevNonSpaceByte(clean, start) == '[' && nextNonSpaceByte(clean, end) == ':'
}

func prevNonSpaceByte(s string, pos int) byte {
	for i := pos - 1; i >= 0; i-- {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			return s[i]
		}
	}
	return 0
}

func nextNonSpaceByte(s string, pos int) byte {
	i := skipCypherSpaces(s, pos)
	if i >= len(s) {
		return 0
	}
	return s[i]
}

// nextHeadIs reports whether the token after index i has head want.
func nextHeadIs(tokens []scanToken, i int, want string) bool {
	return i+1 < len(tokens) && tokens[i+1].head == want
}

// WriteFindings is the exported face of the production scanner: the
// recorded-statement corpus in the api package asserts zero
// findings for every statement it records from the pinned impact
// handlers across all 13 operations — shaped, shared-key probes
// including the data-conditional legs the shaped rows unlock — so
// the scanner is proven against leaves that flip later, not just
// the pilot. Statements behind PG-first legs and scoped-caller
// variants render nothing in that corpus and sit outside the
// proof; the census Proof section names the closures.
func WriteFindings(stmt string) []string { return cypherWriteFindings(stmt) }
