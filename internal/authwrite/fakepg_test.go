// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package authwrite

import (
	"io"
	"maps"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
)

// fakePG is a minimal PostgreSQL wire server on pgproto3. It answers the
// startup handshake, reports is_superuser, and answers the two pin probes
// from configurable values. It records each user's startup parameters.
// It listens on a unix socket so the tests spend
// no ephemeral TCP ports. It counts accepts and queries so tests can
// prove laziness and that the superuser refusal costs no query.
type fakePG struct {
	ln       net.Listener
	dir      string // socket directory, the DSN host
	accepts  atomic.Int64
	queries  atomic.Int64
	recovery string // answer to the recovery probe: "t" or "f"
	readOnly string // answer to the read-only probe: "on" or "off"
	super    string // is_superuser parameter value; "" omits the parameter
	authCode string // when set, refuse the startup with this SQLSTATE
	silent   bool   // accept and never answer

	mu       sync.Mutex
	startups map[string]map[string]string // startup parameters by startup user
}

// startupFor returns a copy of the last startup parameters the server
// received from user, or nil when user never connected.
func (f *fakePG) startupFor(user string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.startups[user])
}

func (f *fakePG) recordStartup(params map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.startups == nil {
		f.startups = map[string]map[string]string{}
	}
	f.startups[params["user"]] = maps.Clone(params)
}

// newFakePG starts the server. opts run before the first accept, so tests
// never write the fields while a connection goroutine reads them.
func newFakePG(t *testing.T, recovery, readOnly, super string, opts ...func(*fakePG)) *fakePG {
	t.Helper()
	dir, err := os.MkdirTemp("", "pgw")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, ".s.PGSQL.5432"))
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	f := &fakePG{ln: ln, dir: dir, recovery: recovery, readOnly: readOnly, super: super}
	t.Cleanup(func() { _ = ln.Close() })
	for _, opt := range opts {
		opt(f)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			f.accepts.Add(1)
			go f.serve(c)
		}
	}()
	return f
}

// host is the DSN host (the socket directory).
func (f *fakePG) host() string { return f.dir }

func (f *fakePG) serve(c net.Conn) {
	defer func() { _ = c.Close() }()
	if f.silent {
		_, _ = io.Copy(io.Discard, c) // hold the connection until the client gives up
		return
	}
	be := pgproto3.NewBackend(c, c)
	for {
		m, err := be.ReceiveStartupMessage()
		if err != nil {
			return
		}
		switch sm := m.(type) {
		case *pgproto3.SSLRequest, *pgproto3.GSSEncRequest:
			if _, err := c.Write([]byte("N")); err != nil {
				return
			}
			continue
		case *pgproto3.StartupMessage:
			f.recordStartup(sm.Parameters)
		}
		break
	}
	if f.authCode != "" {
		be.Send(&pgproto3.ErrorResponse{Severity: "FATAL", Code: f.authCode, Message: "auth refused"})
		_ = be.Flush()
		return
	}
	be.Send(&pgproto3.AuthenticationOk{})
	if f.super != "" {
		be.Send(&pgproto3.ParameterStatus{Name: "is_superuser", Value: f.super})
	}
	be.Send(&pgproto3.BackendKeyData{ProcessID: 1, SecretKey: []byte{0, 0, 0, 1}})
	be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	if err := be.Flush(); err != nil {
		return
	}
	for {
		m, err := be.Receive()
		if err != nil {
			return
		}
		q, ok := m.(*pgproto3.Query)
		if !ok {
			return
		}
		f.queries.Add(1)
		val := "1"
		switch {
		case strings.Contains(q.String, "pg_is_in_recovery"):
			val = f.recovery
		case strings.Contains(q.String, "transaction_read_only"):
			val = f.readOnly
		}
		be.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{
			{Name: []byte("c"), DataTypeOID: 25, DataTypeSize: -1, TypeModifier: -1},
		}})
		be.Send(&pgproto3.DataRow{Values: [][]byte{[]byte(val)}})
		be.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
		be.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		if err := be.Flush(); err != nil {
			return
		}
	}
}

func withAuthCode(code string) func(*fakePG) { return func(f *fakePG) { f.authCode = code } }

func withSilent(f *fakePG) { f.silent = true }
