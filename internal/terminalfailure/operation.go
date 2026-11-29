// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package terminalfailure

import "strings"

// maxFailureOperationLength caps a failure operation token (core
// go/internal/status/collector/terminal_failure.go).
const maxFailureOperationLength = 48

// BoundedFailureOperation returns operation when it is a short lowercase
// snake_case token and UnknownFailureToken otherwise. It rejects URLs,
// headers, sentences, and anything else that could carry provider text.
// The body equals core (TestBoundingFunctionsMatchUpstream).
func BoundedFailureOperation(operation string) string {
	operation = strings.TrimSpace(operation)
	if operation == "" || len(operation) > maxFailureOperationLength {
		return UnknownFailureToken
	}
	for _, r := range operation {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '_':
		default:
			return UnknownFailureToken
		}
	}
	return operation
}
