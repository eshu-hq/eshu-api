// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// adminTimeoutField is the core-only request field the dead-letters,
// input-invalid-facts, and poisoned-links queries require. Core's
// handlers bind it (internal/query/admin deadletters.go,
// inputinvalid.go, changedsincepoisonedlinks.go at the pinned parent),
// but the pinned apilib v0.5.1 request structs do not carry it and its
// readJSON now rejects unknown fields. These lanes validate the field
// themselves with core-identical errors, so they hand apilib the body
// without it.
const adminTimeoutField = "timeout_ms"

// stripAdminTimeoutField returns raw without every top-level member
// that encoding/json binds to timeout_ms. encoding/json matches object
// keys to struct fields case-insensitively, so "Timeout_MS" binds to
// core's TimeoutMS and is stripped too; any other member, including a
// genuinely unknown one, stays for apilib's strict decode to judge.
//
// Only a body that is exactly one JSON object is rewritten. A body that
// is not an object, or carries trailing data after the object, comes
// back unchanged, so apilib renders its canonical 400 for it (the same
// "invalid JSON" detail core's querycontract.ReadJSON renders) instead
// of the rewrite silently dropping the trailing bytes. A body without
// the field also comes back unchanged, byte for byte.
func stripAdminTimeoutField(raw []byte) []byte {
	dec := json.NewDecoder(bytes.NewReader(raw))
	var members map[string]json.RawMessage
	if err := dec.Decode(&members); err != nil || members == nil {
		return raw
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return raw
	}
	stripped := false
	for key := range members {
		if strings.EqualFold(key, adminTimeoutField) {
			delete(members, key)
			stripped = true
		}
	}
	if !stripped {
		return raw
	}
	out, err := json.Marshal(members)
	if err != nil {
		// Unreachable: every value is a RawMessage the decoder just
		// validated. Fall back to the original bytes so apilib judges
		// them rather than the lane inventing a body.
		return raw
	}
	return out
}
