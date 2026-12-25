// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package coverage

import "strings"

// parseAWSScopeID parses a canonical 3-part or 4-part AWS collector scope id
// ("aws:<account>:<region>" or "aws:<account>:<region>:<slice>").
func parseAWSScopeID(scopeID string) (accountID, region, slice string, ok bool) {
	parts := strings.Split(scopeID, ":")
	if (len(parts) != 3 && len(parts) != 4) || parts[0] != "aws" || parts[1] == "" || parts[2] == "" {
		return "", "", "", false
	}
	if len(parts) == 4 {
		if parts[3] == "" {
			return "", "", "", false
		}
		return parts[1], parts[2], parts[3], true
	}
	return parts[1], parts[2], "", true
}
