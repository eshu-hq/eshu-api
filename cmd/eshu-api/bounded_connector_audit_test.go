// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-api/internal/pgpools"
	"github.com/eshu-hq/eshu-api/internal/pgstore/boundederr"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
)

func startFakePGWireServer(t *testing.T, reject *pgproto3.ErrorResponse) *pgx.ConnConfig {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go serveFakePGWire(conn, reject)
		}
	}()

	cfg, err := pgx.ParseConfig("postgres://u@" + ln.Addr().String() + "/d?sslmode=disable&connect_timeout=5")
	if err != nil {
		t.Fatalf("ParseConfig() error = %v", err)
	}
	return cfg
}

func serveFakePGWire(raw net.Conn, reject *pgproto3.ErrorResponse) {
	defer func() { _ = raw.Close() }()
	backend := pgproto3.NewBackend(raw, raw)
	if _, err := backend.ReceiveStartupMessage(); err != nil {
		return
	}
	backend.Send(&pgproto3.AuthenticationOk{})
	backend.Send(&pgproto3.ParameterStatus{Name: "is_superuser", Value: "off"})
	backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
	failed := false
	for backend.Flush() == nil {
		msg, err := backend.Receive()
		if err != nil {
			return
		}
		switch m := msg.(type) {
		case *pgproto3.Query:
			val := "1"
			switch {
			case strings.Contains(m.String, "pg_is_in_recovery"):
				val = "f"
			case strings.Contains(m.String, "transaction_read_only"):
				val = "off"
			}
			backend.Send(&pgproto3.RowDescription{Fields: []pgproto3.FieldDescription{
				{Name: []byte("c"), DataTypeOID: pgtype.TextOID, DataTypeSize: -1, TypeModifier: -1},
			}})
			backend.Send(&pgproto3.DataRow{Values: [][]byte{[]byte(val)}})
			backend.Send(&pgproto3.CommandComplete{CommandTag: []byte("SELECT 1")})
			backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		case *pgproto3.Parse:
			if reject != nil {
				failed = true
				backend.Send(reject)
				continue
			}
			backend.Send(&pgproto3.ParseComplete{})
		case *pgproto3.Describe:
			if !failed {
				backend.Send(&pgproto3.ParameterDescription{ParameterOIDs: []uint32{pgtype.Int4OID}})
				backend.Send(&pgproto3.NoData{})
			}
		case *pgproto3.Bind:
			if !failed {
				failed = true
				backend.Send(&pgproto3.ErrorResponse{Severity: "ERROR", Code: "XX000", Message: "unexpected bind"})
			}
		case *pgproto3.Sync:
			failed = false
			backend.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
		case *pgproto3.Terminate:
			return
		}
	}
}

// TestBoundedConnectorWithholdsRequestValuesInLogs pins #717 and #718 together:
// boundederr.NewConnector (shipped by openPGPools in pgpools_boot.go) never
// emits bound SQL parameter/request canary values in operator error logs on
// encode or class-22 failures, and falls back cleanly to the JSON slog.Default
// configured by initDefaultLogger.
func TestBoundedConnectorWithholdsRequestValuesInLogs(t *testing.T) {
	const requestCanary = "req-canary-secret-value-717"

	prev := slog.Default()
	t.Cleanup(func() { slog.SetDefault(prev) })

	var defaultBuf bytes.Buffer
	initDefaultLogger(&defaultBuf)

	t.Run("encode_failure_sanitized_through_default_json_logger", func(t *testing.T) {
		cfg := startFakePGWireServer(t, nil)
		db := sql.OpenDB(boundederr.NewConnector(stdlib.GetConnector(*cfg), boundederr.WithLogger(nil)))
		defer func() { _ = db.Close() }()

		rows, err := db.QueryContext(context.Background(), "SELECT 1 WHERE $1::int4 > 0", []string{requestCanary})
		if rows != nil {
			_ = rows.Close()
		}
		if err == nil {
			t.Fatal("QueryContext() error = nil, want encode failure")
		}
		if strings.Contains(err.Error(), requestCanary) {
			t.Fatalf("client error %q leaked request canary", err.Error())
		}
		logged := defaultBuf.String()
		if strings.Contains(logged, requestCanary) {
			t.Fatalf("operator log %q leaked request canary", logged)
		}
		if !strings.Contains(logged, `"postgres.store.error"`) || !strings.Contains(logged, "driver error text withheld") {
			t.Fatalf("operator log = %q, want JSON postgres.store.error with withheld driver text", logged)
		}
		var rec map[string]any
		if uErr := json.Unmarshal(bytes.TrimSpace(defaultBuf.Bytes()), &rec); uErr != nil {
			t.Fatalf("default logger output %q is not valid JSON: %v", logged, uErr)
		}
	})

	t.Run("sqlstate_22P02_withholds_request_value", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		cfg := startFakePGWireServer(t, &pgproto3.ErrorResponse{
			Severity: "ERROR",
			Code:     "22P02",
			Message:  `invalid input syntax for type uuid: "` + requestCanary + `"`,
		})
		db := sql.OpenDB(boundederr.NewConnector(stdlib.GetConnector(*cfg), boundederr.WithLogger(logger)))
		defer func() { _ = db.Close() }()

		_, err := db.ExecContext(context.Background(), "SELECT $1::text::uuid", requestCanary)
		if err == nil {
			t.Fatal("ExecContext() error = nil, want SQLSTATE 22P02 failure")
		}
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || !strings.Contains(pgErr.Message, requestCanary) {
			t.Fatalf("control: underlying PgError %v missing echoed canary", pgErr)
		}
		if strings.Contains(err.Error(), requestCanary) {
			t.Fatalf("client error %q leaked request canary", err.Error())
		}
		logged := buf.String()
		if strings.Contains(logged, requestCanary) || strings.Contains(logged, "invalid input syntax") {
			t.Fatalf("operator log %q leaked SQL parameter/driver text", logged)
		}
		if !strings.Contains(logged, `"postgres.store.error"`) || !strings.Contains(logged, "data exception message withheld") {
			t.Fatalf("operator log = %q, want JSON postgres.store.error with withheld class-22 text", logged)
		}
	})

	t.Run("pgpools_open_production_stack_withholds_request_values", func(t *testing.T) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
		pgErrCfg := startFakePGWireServer(t, &pgproto3.ErrorResponse{
			Severity: "ERROR",
			Code:     "22P02",
			Message:  `invalid input syntax for type uuid: "` + requestCanary + `"`,
		})
		pgEncCfg := startFakePGWireServer(t, nil)
		sessDSN := strings.Replace(pgErrCfg.ConnString(), "postgres://u@", "postgres://sess717@", 1)
		audDSN := strings.Replace(pgEncCfg.ConnString(), "postgres://u@", "postgres://aud717@", 1)
		pgCfg, err := pgpools.LoadConfig(bootEnv(map[string]string{
			pgpools.AuthWriteDSNEnv:  sessDSN,
			pgpools.AuditWriteDSNEnv: audDSN,
		}))
		if err != nil {
			t.Fatalf("pgpools.LoadConfig() error = %v", err)
		}
		pools, err := pgpools.Open(pgCfg, pgpools.OpenOptions{
			Connector: func(inner driver.Connector) driver.Connector {
				return boundederr.NewConnector(inner, boundederr.WithLogger(logger))
			},
		})
		if err != nil {
			t.Fatalf("pgpools.Open() error = %v", err)
		}
		defer func() { _ = pools.Close() }()

		sessDB, ok := pools.DB(pgpools.AuthWrite)
		if !ok {
			t.Fatal("missing session pool from pgpools.Open")
		}
		audDB, ok := pools.DB(pgpools.AuditWrite)
		if !ok {
			t.Fatal("missing audit pool from pgpools.Open")
		}
		_, err = sessDB.ExecContext(context.Background(), "SELECT $1::text::uuid", requestCanary)
		if err == nil {
			t.Fatal("ExecContext() via pgpools.Open error = nil, want 22P02 failure")
		}
		if strings.Contains(err.Error(), requestCanary) {
			t.Fatalf("client error %q leaked request canary", err.Error())
		}
		rows, encErr := audDB.QueryContext(context.Background(), "SELECT 1 WHERE $1::int4 > 0", []string{requestCanary})
		if rows != nil {
			_ = rows.Close()
		}
		if encErr == nil {
			t.Fatal("QueryContext() via pgpools.Open error = nil, want encode failure")
		}
		if strings.Contains(encErr.Error(), requestCanary) {
			t.Fatalf("encode client error %q leaked request canary", encErr.Error())
		}
		logged := buf.String()
		if strings.Contains(logged, requestCanary) || strings.Contains(logged, "invalid input syntax") {
			t.Fatalf("pgpools.Open operator log %q leaked SQL parameter/driver text", logged)
		}
		if !strings.Contains(logged, `"postgres.store.error"`) || !strings.Contains(logged, "data exception message withheld") || !strings.Contains(logged, "driver error text withheld") {
			t.Fatalf("pgpools.Open log = %q, want sanitized postgres.store.error for 22P02 and encode", logged)
		}
	})
}
