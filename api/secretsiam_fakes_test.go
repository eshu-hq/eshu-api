// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

// Hermetic fixtures for the secrets/IAM lane (findings drive PR1,
// census docs/decisions/secrets-iam-census.md): a scripted database
// that answers the four list statements with (fact_id, payload) rows
// per fact kind, honoring only the bound LIMIT, and the pinned
// coreserve library mux over it with the boot's deployment values.
// The fake does not evaluate the SQL predicates: both parity legs run
// the same library over the same fake, so byte parity holds whatever
// the filter, and the real predicate semantics are the live proof's
// job (cmd/eshu-api TestFindingsReaderLive).

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

// Census fact kinds of the four flipped list routes.
const (
	secretsIAMTrustChainKind  = "reducer_secrets_iam_identity_trust_chain"
	secretsIAMObservationKind = "reducer_secrets_iam_privilege_posture_observation"
	secretsIAMAccessPathKind  = "reducer_secrets_iam_secret_access_path"
	secretsIAMPostureGapKind  = "reducer_secrets_iam_posture_gap"
)

// secretsIAMFakeRow is one (fact_id, payload) answer row.
type secretsIAMFakeRow struct {
	id      string
	payload string
}

// secretsIAMFakeDB is the scripted database behind the library mux.
type secretsIAMFakeDB struct {
	rows map[string][]secretsIAMFakeRow
	// summary answers the posture-summary GROUP BY statements, keyed
	// by fact kind and bucket field (secretsIAMSummaryKey).
	summary map[string][]secretsIAMBucket
	fail    bool
	queries atomic.Int64
}

// secretsIAMSeed is the shaped world: three rows per kind (so a
// limit of 1 or 2 truncates and sets next_cursor), every payload
// field the handlers project, and non-empty evidence lists.
func secretsIAMSeed() *secretsIAMFakeDB {
	return &secretsIAMFakeDB{rows: map[string][]secretsIAMFakeRow{
		secretsIAMTrustChainKind: {
			{"chain-a", `{"state":"exact","workload_object_id":"wl-1","service_account_join_key":"sa-1","iam_role_fingerprint":"role-1","confidence":"high","evidence_fact_ids":["f1","f2"]}`},
			{"chain-b", `{"state":"partial","workload_object_id":"wl-2","service_account_join_key":"sa-2","iam_role_fingerprint":"role-2"}`},
			{"chain-c", `{"state":"exact","workload_object_id":"wl-3"}`},
		},
		secretsIAMObservationKind: {
			{"obs-a", `{"risk_type":"external_trust","severity":"high","state":"open","confidence":"medium","subject_fingerprint":"subj-1","reason":"no sts:ExternalId","evidence_fact_ids":["f3"]}`},
			{"obs-b", `{"risk_type":"wildcard","severity":"low","state":"open"}`},
			{"obs-c", `{"risk_type":"wildcard","severity":"medium","state":"resolved"}`},
		},
		secretsIAMAccessPathKind: {
			{"path-a", `{"chain_id":"chain-a","vault_mount_join_key":"kv-1","state":"exact","policy_name":"read-all","evidence_fact_ids":["f4","f5"]}`},
			{"path-b", `{"chain_id":"chain-b","vault_mount_join_key":"kv-2","state":"partial"}`},
			{"path-c", `{"chain_id":"chain-a","state":"exact"}`},
		},
		secretsIAMPostureGapKind: {
			{"gap-a", `{"gap_type":"missing_binding","service_account_join_key":"sa-1","state":"open","reason":"no role","evidence_fact_ids":["f6"]}`},
			{"gap-b", `{"gap_type":"stale_role","state":"open"}`},
			{"gap-c", `{"gap_type":"missing_binding","state":"closed"}`},
		},
	}}
}

// secretsIAMMalformedSeed answers one undecodable payload per kind,
// so every list route takes its decode-failure 500.
func secretsIAMMalformedSeed() *secretsIAMFakeDB {
	db := &secretsIAMFakeDB{rows: map[string][]secretsIAMFakeRow{}}
	for _, kind := range []string{secretsIAMTrustChainKind, secretsIAMObservationKind, secretsIAMAccessPathKind, secretsIAMPostureGapKind} {
		db.rows[kind] = []secretsIAMFakeRow{{"bad-1", `{not json`}}
	}
	return db
}

// Connect implements driver.Connector.
func (d *secretsIAMFakeDB) Connect(context.Context) (driver.Conn, error) {
	return secretsIAMFakeConn{d: d}, nil
}

// Driver implements driver.Connector.
func (d *secretsIAMFakeDB) Driver() driver.Driver { return secretsIAMFakeDriver{d: d} }

type secretsIAMFakeDriver struct{ d *secretsIAMFakeDB }

func (f secretsIAMFakeDriver) Open(string) (driver.Conn, error) { return secretsIAMFakeConn(f), nil }

type secretsIAMFakeConn struct{ d *secretsIAMFakeDB }

func (secretsIAMFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("secrets fake: no prepare")
}
func (secretsIAMFakeConn) Close() error { return nil }
func (secretsIAMFakeConn) Begin() (driver.Tx, error) {
	return nil, errors.New("secrets fake: no transactions")
}
func (secretsIAMFakeConn) CheckNamedValue(*driver.NamedValue) error { return nil }

// QueryContext answers the bound fact kind's rows, truncated to the
// bound LIMIT (the last argument, the caller's limit plus one).
func (c secretsIAMFakeConn) QueryContext(_ context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.fail {
		return nil, errors.New("secrets fake: relation fact_records is unavailable on host internal-db-7")
	}
	if len(args) == 0 {
		return nil, errors.New("secrets fake: no fact kind bound")
	}
	kind, _ := args[0].Value.(string)
	if isSecretsIAMSummaryQuery(query) {
		return c.d.bucketRows(kind, query), nil
	}
	rows := c.d.rows[kind]
	if limit, ok := args[len(args)-1].Value.(int64); ok && int(limit) < len(rows) {
		rows = rows[:limit]
	}
	return &secretsIAMFakeRows{kind: kind, rows: rows}, nil
}

type secretsIAMFakeRows struct {
	kind string
	rows []secretsIAMFakeRow
	next int
}

func (r *secretsIAMFakeRows) Columns() []string {
	switch r.kind {
	case secretsIAMTrustChainKind:
		return []string{"fact_id", "payload", "vault_role_name", "vault_mount_path", "vault_policy_names"}
	case secretsIAMAccessPathKind:
		return []string{"fact_id", "payload", "vault_cluster_id", "vault_namespace", "vault_mount_path", "vault_policy_name", "kv_path"}
	default:
		return []string{"fact_id", "payload"}
	}
}
func (*secretsIAMFakeRows) Close() error { return nil }
func (r *secretsIAMFakeRows) Next(dest []driver.Value) error {
	if r.next >= len(r.rows) {
		return io.EOF
	}
	dest[0] = r.rows[r.next].id
	dest[1] = []byte(r.rows[r.next].payload)
	switch r.kind {
	case secretsIAMTrustChainKind:
		dest[2] = ""
		dest[3] = ""
		dest[4] = "{}"
	case secretsIAMAccessPathKind:
		dest[2] = ""
		dest[3] = ""
		dest[4] = ""
		dest[5] = ""
		dest[6] = ""
	}
	r.next++
	return nil
}

// secretsIAMSQLDB opens fake behind the production span connector
// (codeflowread's shape, labeled exactly as findingsread.Open labels
// it), so local serves emit the lane's "findings read" spans.
func secretsIAMSQLDB(t testing.TB, fake *secretsIAMFakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(fake, "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// secretsIAMMux builds the pinned library mux over db with the boot's
// deployment values (production profile, neo4j backend, nil graph,
// nil governance audit).
func secretsIAMMux(t testing.TB, db *sql.DB) http.Handler {
	t.Helper()
	mux, err := coreserve.NewCoreServeMux(coreserve.CoreServeDeps{
		DB:                        db,
		APIKey:                    skeletonTestKey,
		AuthEnforcementConfigured: true,
		Profile:                   coreserve.QueryProfile("production"),
		GraphBackend:              coreserve.GraphBackend("neo4j"),
	})
	if err != nil {
		t.Fatalf("NewCoreServeMux: %v", err)
	}
	return mux
}

// secretsIAMSeededMux is the library mux over fake.
func secretsIAMSeededMux(t testing.TB, fake *secretsIAMFakeDB) http.Handler {
	t.Helper()
	return secretsIAMMux(t, secretsIAMSQLDB(t, fake))
}

// secretsIAMServer builds a dest server with the secrets/IAM flag ON
// over library, a live stub core, and a counting transport. ready sets
// both store readinesses; secretsIAMSummaryServer splits them.
func secretsIAMServer(t testing.TB, library http.Handler, dbReady bool) (*Server, http.Handler, *stubCore) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(skeletonTestKey).
		WithFindingsFlags(FindingsFlags{SecretsIAM: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(dbReady).WithFindingsGraphReady(dbReady)
	return srv, srv.Handler(DefaultV0Sunset), core
}
