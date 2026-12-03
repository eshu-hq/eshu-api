// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// Repositories L5 PG fake wire-up (epic #69, repositories
// wave): the L5 additions to the shared L1 fake driver in
// api/repositories_pg_fakes_test.go, kept in this sibling
// file so the shared file stays under the 500-line cap. Only
// L5-added or L5-modified declarations live here; the L1-L4
// dispatch shape is untouched.

// repositoriesContextFailOrder lists the L5 context leg
// fragments for the shared failure-injection order: the
// manifest page/targets/freshness snapshot, the cold
// read-model legs, the entry-points and type-filtered entity
// reads, and the file-window/hydration reads. They append
// after the base list (order-preserved: base first, context
// last, exactly the L5 literal order), so a narrower leg
// still cannot shadow a shared table name and the degradation
// matrix keeps its per-leg isolation.
var repositoriesContextFailOrder = []string{
	"config_kind' = 'dependency'",
	"g.scope AS generation_source_scope_id",
	"WITH scoped_relationships",
	"count(DISTINCT r.target_repo_id)",
	"source_key = $1",
	"entity_type = 'Function'",
	"entity_type = ANY($2::text[])",
	"as file_count",
	"COALESCE(scope.active_generation_id",
	"delta_union_base_commit_sha",
	"btrim(content",
	"relative_path = ANY($2::text[])",
}

func init() {
	repositoriesFakeFailOrder = append(repositoriesFakeFailOrder, repositoriesContextFailOrder...)
}

// CheckNamedValue is this driver's authority: the standard
// database/sql scalar set passes through, ints widen to int64,
// and []string arrives wrapped for the slug and id-list legs.
// driver.Valuer wrappers resolve to their wire literal first
// (array.Of renders *array.StringArray for the L3 language and
// grant sets), mirroring what the live pgx driver sends.
// Named integer kinds (notably pgx.QueryExecMode, an int32 the
// manifest store passes as its exec-mode lead argument) widen
// like their underlying kind; the exec-mode slot itself is
// dropped by the manifest arms, mirroring pgx consuming it
// instead of binding it. Anything else fails closed.
func (c *repositoriesFakeConn) CheckNamedValue(nv *driver.NamedValue) error {
	if _, ok := nv.Value.(time.Time); !ok {
		if valuer, ok := nv.Value.(driver.Valuer); ok {
			resolved, err := valuer.Value()
			if err != nil {
				return fmt.Errorf("repositories pg fake: arg value: %w", err)
			}
			nv.Value = resolved
		}
	}
	switch v := nv.Value.(type) {
	case nil, string, bool, []byte, time.Time, int64, float64:
		return nil
	case int:
		nv.Value = int64(v)
		return nil
	case int32:
		nv.Value = int64(v)
		return nil
	case []string:
		nv.Value = repositoriesFakeStringList(v)
		return nil
	default:
		if n, ok := fakeNamedInt(nv.Value); ok {
			nv.Value = n
			return nil
		}
		return fmt.Errorf("repositories pg fake: unsupported arg type %T", nv.Value)
	}
}
