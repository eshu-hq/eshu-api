// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"database/sql/driver"
	"errors"
	"io"
)

type scriptedDriver struct{}

func (scriptedDriver) Open(string) (driver.Conn, error) {
	return nil, errors.New("connector only")
}

type scriptedRows struct{ done bool }

func (r *scriptedRows) Columns() []string { return []string{"x"} }
func (r *scriptedRows) Close() error      { return nil }
func (r *scriptedRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}
