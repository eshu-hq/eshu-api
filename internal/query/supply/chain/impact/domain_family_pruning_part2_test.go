// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"regexp"
	"strings"
	"testing"

	facts "github.com/eshu-hq/eshu-api/internal/factmeta"
)

var (
	factRecordsTableRefPattern = regexp.MustCompile(`(?i)\b(?:FROM|JOIN)\s+fact_records(?:\s+AS\s+([a-z_][a-z0-9_]*))?\b`)
	inlineFactKindEqPattern    = regexp.MustCompile(`([a-z_][a-z0-9_]*\.)?fact_kind\s*=\s*'([a-zA-Z0-9_.-]+)'`)
	inlineFactKindListPattern  = regexp.MustCompile(`(?s)([a-z_][a-z0-9_]*\.)?fact_kind\s+(?:IN\s*\(|=\s*ANY\s*\(\s*ARRAY\s*\[)([^)\]]+)[\)\]]`)
	quotedLiteralPattern       = regexp.MustCompile(`'([a-zA-Z0-9_.-]+)'`)
)

// extractFactRecordsPruningSites locates every FROM/JOIN fact_records site in
// sql, looks within its local query clause window (up to the next UNION ALL,
// CTE boundary, or semicolon) for `<alias>.domain_family = '<family>'` (or
// unaliased `domain_family = '<family>'`), and verifies that every inline
// fact_kind literal scoped to that alias resolves via
// facts.DomainFamilyForFactKind to that exact domain_family.
func extractFactRecordsPruningSites(t *testing.T, sqlText string) (map[string][]string, int) {
	t.Helper()

	matches := factRecordsTableRefPattern.FindAllStringSubmatchIndex(sqlText, -1)
	sites := make(map[string][]string)
	unpruned := 0

	for i, loc := range matches {
		alias := ""
		if loc[2] >= 0 && loc[3] >= 0 {
			alias = sqlText[loc[2]:loc[3]]
		}
		// Bound the local window to the next FROM/JOIN fact_records of the same
		// alias, next UNION ALL, next "),", or end of text. Note that a query
		// can JOIN fact_records twice (e.g. document + component, or source +
		// override) before the WHERE clause, so only cut on a same-alias ref,
		// UNION ALL, CTE boundary, or semicolon.
		windowEnd := len(sqlText)
		if idx := strings.Index(sqlText[loc[1]:], "\nUNION ALL"); idx >= 0 {
			windowEnd = min(windowEnd, loc[1]+idx)
		}
		if idx := strings.Index(sqlText[loc[1]:], ";"); idx >= 0 {
			windowEnd = min(windowEnd, loc[1]+idx)
		}
		if idx := strings.Index(sqlText[loc[1]:], "\n),"); idx >= 0 {
			windowEnd = min(windowEnd, loc[1]+idx)
		}
		for j := i + 1; j < len(matches); j++ {
			nextAlias := ""
			if matches[j][2] >= 0 && matches[j][3] >= 0 {
				nextAlias = sqlText[matches[j][2]:matches[j][3]]
			}
			if nextAlias == alias {
				windowEnd = min(windowEnd, matches[j][0])
				break
			}
		}
		window := sqlText[loc[1]:windowEnd]

		dfPattern := domainFamilyPredicatePattern(alias)
		dfMatch := dfPattern.FindStringSubmatch(window)
		if dfMatch == nil {
			unpruned++
			continue
		}
		family := dfMatch[1]
		sites[alias] = append(sites[alias], family)

		// Verify every inline fact_kind literal belonging to this alias maps to
		// the declared domain_family via facts.DomainFamilyForFactKind.
		wantPrefix := ""
		if alias != "" {
			wantPrefix = alias + "."
		}
		for _, km := range inlineFactKindEqPattern.FindAllStringSubmatch(window, -1) {
			if km[1] != wantPrefix {
				continue
			}
			kind := km[2]
			resolved, err := facts.DomainFamilyForFactKind(kind)
			if err != nil {
				t.Errorf("alias %q: inline fact_kind %q failed DomainFamilyForFactKind: %v", alias, kind, err)
				continue
			}
			if resolved != family {
				t.Errorf("alias %q: inline fact_kind %q resolves to %q, but SQL has domain_family = %q", alias, kind, resolved, family)
			}
		}
		for _, lm := range inlineFactKindListPattern.FindAllStringSubmatch(window, -1) {
			if lm[1] != wantPrefix {
				continue
			}
			for _, qm := range quotedLiteralPattern.FindAllStringSubmatch(lm[2], -1) {
				kind := qm[1]
				resolved, err := facts.DomainFamilyForFactKind(kind)
				if err != nil {
					t.Errorf("alias %q: inline fact_kind %q in list failed DomainFamilyForFactKind: %v", alias, kind, err)
					continue
				}
				if resolved != family {
					t.Errorf("alias %q: inline fact_kind %q in list resolves to %q, but SQL has domain_family = %q", alias, kind, resolved, family)
				}
			}
		}
	}

	return sites, unpruned
}

func domainFamilyPredicatePattern(alias string) *regexp.Regexp {
	if alias == "" {
		return regexp.MustCompile(`\bdomain_family\s*=\s*'([a-z_]+)'`)
	}
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(alias) + `\.domain_family\s*=\s*'([a-z_]+)'`)
}

func concatKindSlices(slicesList ...[]string) []string {
	var out []string
	for _, s := range slicesList {
		out = append(out, s...)
	}
	return out
}

func stripSQLLineComments(sql string) string {
	var kept []string
	for _, line := range strings.Split(sql, "\n") {
		if cut := strings.Index(line, "--"); cut >= 0 {
			line = strings.TrimRight(line[:cut], " \t")
			if line == "" {
				continue
			}
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}
