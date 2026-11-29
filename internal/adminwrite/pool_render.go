// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminwrite

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// Pools retains each operation's connector (and the audit pool's), and the connector retains the
// parsed pgx configuration, which carries the DSN password. The renderings
// below name only operations and connection ceilings, so no fmt verb, JSON
// encoder, or slog handler can print a credential, user, host, or database.
// Value receivers cover both Pools and *Pools.

// String renders the held operations and their connection ceilings.
func (p Pools) String() string {
	var b strings.Builder
	b.WriteString("adminwrite.Pools{")
	first := true
	for _, op := range operations {
		if _, ok := p.dbs[op]; !ok {
			continue
		}
		if !first {
			b.WriteByte(' ')
		}
		first = false
		fmt.Fprintf(&b, "%s:max_conns=%d", op, p.maxes[op])
	}
	if p.audit != nil {
		if !first {
			b.WriteByte(' ')
		}
		fmt.Fprintf(&b, "%s:max_conns=%d", auditPool, p.auditMax)
	}
	b.WriteByte('}')
	return b.String()
}

// GoString keeps %#v from printing the retained connectors.
func (p Pools) GoString() string { return p.String() }

// LogValue keeps slog from printing the retained connectors.
func (p Pools) LogValue() slog.Value {
	attrs := make([]slog.Attr, 0, len(p.dbs))
	for _, op := range operations {
		if _, ok := p.dbs[op]; ok {
			attrs = append(attrs, slog.Group(string(op), slog.Int("max_conns", p.maxes[op])))
		}
	}
	if p.audit != nil {
		attrs = append(attrs, slog.Group(string(auditPool), slog.Int("max_conns", p.auditMax)))
	}
	return slog.GroupValue(attrs...)
}

// MarshalJSON keeps encoding/json from reaching the retained connectors.
// It emits the same operation-and-ceiling shape as LogValue.
func (p Pools) MarshalJSON() ([]byte, error) {
	type ceiling struct {
		MaxConns int `json:"max_conns"`
	}
	out := make(map[string]ceiling, len(p.dbs))
	for _, op := range operations {
		if _, ok := p.dbs[op]; ok {
			out[string(op)] = ceiling{MaxConns: p.maxes[op]}
		}
	}
	if p.audit != nil {
		out[string(auditPool)] = ceiling{MaxConns: p.auditMax}
	}
	return json.Marshal(out)
}
