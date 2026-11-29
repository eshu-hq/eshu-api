// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import "strings"

// literalBinding binds a literal env value. The kubelet expands $(NAME)
// references in a non-empty literal against envFrom, earlier env entries and
// the service-link variables (makeEnvironmentVariables with
// expansion.Expand and MappingFuncFor(tmpEnv, serviceEnv)). The preflight
// does not expand: a literal holding a reference has an unknown value, and
// value keeps only the fixed text that survives any expansion.
func literalBinding(raw string) binding {
	if raw == "" {
		return binding{presence: present, source: SourceLiteral, valueKnown: true}
	}
	fixed, refs := fixedText(raw)
	if !refs {
		return binding{presence: present, source: SourceLiteral, value: fixed, valueKnown: true}
	}
	return binding{presence: present, source: SourceLiteral, value: fixed, expands: true}
}

// fixedText walks s as the kubelet's expansion.Expand does. It returns the
// text outside $(NAME) references, with "$$" read as "$" and an unclosed
// "$(" kept, and whether s holds a reference.
func fixedText(s string) (string, bool) {
	var b strings.Builder
	refs := false
	for i := 0; i < len(s); i++ {
		if s[i] != '$' || i+1 == len(s) {
			b.WriteByte(s[i])
			continue
		}
		switch s[i+1] {
		case '$':
			b.WriteByte('$')
			i++
		case '(':
			if end := strings.IndexByte(s[i+2:], ')'); end >= 0 {
				refs = true
				i += end + 2
				continue
			}
			b.WriteString("$(")
			i++
		default:
			b.WriteByte('$')
		}
	}
	return b.String(), refs
}
