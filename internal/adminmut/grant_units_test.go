// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminmut_test

import (
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/adminmut"
)

// grantUnit is one removable unit of a manifest: a column of a table row, or
// a whole schema or table-level DELETE row (column empty).
type grantUnit struct {
	row    int
	column string
}

func (u grantUnit) label(grants []adminmut.Grant) string {
	g := grants[u.row]
	switch {
	case g.Kind == adminmut.ObjectSchema:
		return fmt.Sprintf("%s schema %s", g.Privilege, g.Schema)
	case len(g.Columns) == 0:
		return fmt.Sprintf("%s %s.%s", g.Privilege, g.Schema, g.Table)
	}
	return fmt.Sprintf("%s %s.%s(%s)", g.Privilege, g.Schema, g.Table, u.column)
}

// columnUnits returns one unit per column of each table row, and one unit
// for each row that names no columns: a schema row or a table-level DELETE.
func columnUnits(grants []adminmut.Grant) []grantUnit {
	var units []grantUnit
	for i, g := range grants {
		if len(g.Columns) == 0 {
			units = append(units, grantUnit{row: i})
			continue
		}
		for _, c := range g.Columns {
			units = append(units, grantUnit{row: i, column: c})
		}
	}
	return units
}
