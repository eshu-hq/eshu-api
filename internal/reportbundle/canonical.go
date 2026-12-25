// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package reportbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
)

const canonicalDefaultIndent = "  "

// canonicalizeValue returns the deterministic indented JSON serialization of an
// already-decoded JSON value with sorted object keys and no HTML escaping,
// matching replay.CanonicalizeValue(value, replay.CanonicalOptions{}).
func canonicalizeValue(value any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", canonicalDefaultIndent)
	if err := enc.Encode(value); err != nil {
		return nil, fmt.Errorf("marshal canonical document: %w", err)
	}
	return append(bytes.TrimRight(buf.Bytes(), "\n"), '\n'), nil
}
