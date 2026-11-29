// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
)

// Pools retains each pool's connector, and the connector retains the
// parsed pgx configuration, which carries the DSN password. The
// renderings below name only pools and connection ceilings, so no fmt
// verb, JSON encoder, or slog handler can print a credential, user,
// host, or database. Value receivers cover both Pools and *Pools.

// String renders the held pools and their connection ceilings.
func (p Pools) String() string {
	var b strings.Builder
	b.WriteString("authwrite.Pools{")
	first := true
	for _, pool := range order {
		if _, ok := p.dbs[pool]; !ok {
			continue
		}
		if !first {
			b.WriteByte(' ')
		}
		first = false
		fmt.Fprintf(&b, "%s:max_conns=%d", pool, p.maxes[pool])
	}
	b.WriteByte('}')
	return b.String()
}

// GoString keeps %#v from printing the retained connectors.
func (p Pools) GoString() string { return p.String() }

// LogValue keeps slog from printing the retained connectors.
func (p Pools) LogValue() slog.Value {
	attrs := make([]slog.Attr, 0, len(p.dbs))
	for _, pool := range order {
		if _, ok := p.dbs[pool]; ok {
			attrs = append(attrs, slog.Group(string(pool), slog.Int("max_conns", p.maxes[pool])))
		}
	}
	return slog.GroupValue(attrs...)
}

// MarshalJSON keeps encoding/json from reaching the retained connectors.
// It emits the same pool-and-ceiling shape as LogValue.
func (p Pools) MarshalJSON() ([]byte, error) {
	type ceiling struct {
		MaxConns int `json:"max_conns"`
	}
	out := make(map[string]ceiling, len(p.dbs))
	for _, pool := range order {
		if _, ok := p.dbs[pool]; ok {
			out[string(pool)] = ceiling{MaxConns: p.maxes[pool]}
		}
	}
	return json.Marshal(out)
}
