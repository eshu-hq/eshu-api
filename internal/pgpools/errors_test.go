// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package pgpools

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"syscall"
)

var errOther = errors.New("driver refused")

var netDNSError = net.DNSError{Err: "no such host", Name: "db.invalid", IsNotFound: true}

// refusedErr builds the typed ECONNREFUSED chain a refused dial
// carries, as net produces it.
func refusedErr() error {
	return fmt.Errorf("dial: %w", &net.OpError{Op: "dial", Net: "tcp", Err: &os.SyscallError{Syscall: "connect", Err: syscall.ECONNREFUSED}})
}

type failConnector struct{ err error }

func (c failConnector) Connect(context.Context) (driver.Conn, error) { return nil, c.err }
func (c failConnector) Driver() driver.Driver                        { return failDriver{} }

type failDriver struct{}

func (failDriver) Open(string) (driver.Conn, error) { return nil, errors.New("connector only") }
