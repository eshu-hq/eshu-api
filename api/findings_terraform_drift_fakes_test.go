// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	coreserve "github.com/eshu-hq/eshu/go/coreserve"

	"github.com/eshu-hq/eshu-api/internal/codeflowread"
)

const (
	terraformDriftMainScope  = "state_snapshot:s3:bucket-prod:state.tfstate"
	terraformDriftOtherScope = "state_snapshot:s3:other-prod:state.tfstate"
	terraformDriftEmptyScope = "state_snapshot:s3:empty:state.tfstate"
	terraformDriftFactKind   = "reducer_terraform_config_state_drift_finding"
)

type terraformDriftFakeRow struct {
	factID             string
	scopeID            string
	activeGenerationID string
	generationID       string
	sourceSystem       string
	factKind           string
	isTombstone        bool
	observedAt         time.Time
	payload            []byte
}

type terraformDriftPayloadMeta struct {
	Address   string `json:"address"`
	Outcome   string `json:"outcome"`
	DriftKind string `json:"drift_kind"`
}

type terraformDriftFakeDB struct {
	rows             []terraformDriftFakeRow
	err              error
	delay            time.Duration
	delayCancelAware bool
	queries          atomic.Int64
}

func terraformDriftPayload(id, addr, outcome, driftKind, backend string, conf float64) []byte {
	raw, _ := json.Marshal(map[string]any{
		"canonical_id":               "tf:" + addr,
		"candidate_id":               "cand:" + id,
		"candidate_kind":             "terraform_resource",
		"outcome":                    outcome,
		"address":                    addr,
		"drift_kind":                 driftKind,
		"backend_kind":               backend,
		"locator_hash":               "hash-" + id,
		"confidence":                 conf,
		"ambiguous_owner_candidates": []map[string]any{},
		"evidence": []map[string]any{
			{
				"id":            "ev-" + id,
				"source_system": "terraform_state",
				"evidence_type": "address_match",
				"scope_id":      terraformDriftMainScope,
				"key":           "address",
				"value":         addr,
				"confidence":    conf,
			},
		},
	})
	return raw
}

func terraformDriftSeed() *terraformDriftFakeDB {
	base := time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
	return &terraformDriftFakeDB{
		rows: []terraformDriftFakeRow{
			{
				factID: "fact-1", scopeID: terraformDriftMainScope, activeGenerationID: "gen-2",
				generationID: "gen-2", sourceSystem: "reducer", factKind: terraformDriftFactKind,
				observedAt: base, payload: terraformDriftPayload("1", "aws_s3_bucket.logs", "exact", "attribute_mismatch", "s3", 0.98),
			},
			{
				factID: "fact-2", scopeID: terraformDriftMainScope, activeGenerationID: "gen-2",
				generationID: "gen-2", sourceSystem: "reducer", factKind: terraformDriftFactKind,
				observedAt: base.Add(-1 * time.Minute), payload: terraformDriftPayload("2", "aws_iam_role.app", "ambiguous", "missing_in_state", "s3", 0.62),
			},
			{
				factID: "fact-3", scopeID: terraformDriftMainScope, activeGenerationID: "gen-2",
				generationID: "gen-2", sourceSystem: "reducer", factKind: terraformDriftFactKind,
				observedAt: base.Add(-2 * time.Minute), payload: terraformDriftPayload("3", "aws_kms_key.orphan", "unresolved", "unmanaged_resource", "s3", 0.25),
			},
			{
				factID: "fact-superseded", scopeID: terraformDriftMainScope, activeGenerationID: "gen-2",
				generationID: "gen-1", sourceSystem: "reducer", factKind: terraformDriftFactKind,
				observedAt: base.Add(time.Minute), payload: terraformDriftPayload("old", "aws_s3_bucket.old", "exact", "attribute_mismatch", "s3", 0.9),
			},
			{
				factID: "fact-tombstone", scopeID: terraformDriftMainScope, activeGenerationID: "gen-2",
				generationID: "gen-2", sourceSystem: "reducer", factKind: terraformDriftFactKind, isTombstone: true,
				observedAt: base.Add(time.Minute), payload: terraformDriftPayload("dead", "aws_s3_bucket.dead", "exact", "attribute_mismatch", "s3", 0.9),
			},
			{
				factID: "fact-other", scopeID: terraformDriftOtherScope, activeGenerationID: "gen-1",
				generationID: "gen-1", sourceSystem: "reducer", factKind: terraformDriftFactKind,
				observedAt: base, payload: terraformDriftPayload("other", "aws_vpc.main", "derived", "state_only", "gcs", 0.8),
			},
		},
	}
}

func (d *terraformDriftFakeDB) Connect(context.Context) (driver.Conn, error) {
	return terraformDriftFakeConn{d: d}, nil
}
func (d *terraformDriftFakeDB) Driver() driver.Driver { return terraformDriftFakeDriver{d: d} }

type terraformDriftFakeDriver struct{ d *terraformDriftFakeDB }

func (f terraformDriftFakeDriver) Open(string) (driver.Conn, error) {
	return terraformDriftFakeConn(f), nil
}

type terraformDriftFakeConn struct{ d *terraformDriftFakeDB }

func (terraformDriftFakeConn) Prepare(string) (driver.Stmt, error) {
	return nil, errors.New("no prepare")
}
func (terraformDriftFakeConn) Close() error              { return nil }
func (terraformDriftFakeConn) Begin() (driver.Tx, error) { return nil, errors.New("no transactions") }
func (terraformDriftFakeConn) CheckNamedValue(*driver.NamedValue) error {
	return nil
}

func (terraformDriftFakeConn) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return nil, errors.New("no writes permitted on findingsread")
}

func (c terraformDriftFakeConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.d.queries.Add(1)
	if c.d.delay > 0 {
		if c.d.delayCancelAware {
			select {
			case <-time.After(c.d.delay):
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		} else {
			time.Sleep(c.d.delay)
		}
	}
	if c.d.err != nil {
		return nil, c.d.err
	}
	if len(args) < 2 {
		return nil, errors.New("unexpected query args")
	}
	factKind, _ := args[0].Value.(string)
	scopeID, _ := args[1].Value.(string)
	idx := 2

	var address, outcome string
	if strings.Contains(query, "fact.payload->>'address' = ") {
		address, _ = args[idx].Value.(string)
		idx++
	}
	if strings.Contains(query, "fact.payload->>'outcome' = ") {
		outcome, _ = args[idx].Value.(string)
		idx++
	}
	var driftKinds map[string]bool
	if marker := "fact.payload->>'drift_kind' IN ("; strings.Contains(query, marker) {
		start := strings.Index(query, marker) + len(marker)
		end := strings.IndexByte(query[start:], ')')
		n := strings.Count(query[start:start+end], ",") + 1
		driftKinds = make(map[string]bool, n)
		for range n {
			k, _ := args[idx].Value.(string)
			driftKinds[k] = true
			idx++
		}
	}

	var matched []terraformDriftFakeRow
	for _, r := range c.d.rows {
		if r.factKind != factKind || r.isTombstone || r.generationID != r.activeGenerationID || r.scopeID != scopeID {
			continue
		}
		var meta terraformDriftPayloadMeta
		_ = json.Unmarshal(r.payload, &meta)
		if address != "" && meta.Address != address {
			continue
		}
		if outcome != "" && meta.Outcome != outcome {
			continue
		}
		if len(driftKinds) > 0 && !driftKinds[meta.DriftKind] {
			continue
		}
		matched = append(matched, r)
	}
	slices.SortFunc(matched, func(a, b terraformDriftFakeRow) int {
		if !a.observedAt.Equal(b.observedAt) {
			if a.observedAt.After(b.observedAt) {
				return -1
			}
			return 1
		}
		return strings.Compare(a.factID, b.factID)
	})

	if strings.Contains(query, "COUNT(*)") {
		return &terraformDriftFakeRows{
			cols: []string{"count"},
			data: [][]driver.Value{{int64(len(matched))}},
		}, nil
	}

	limit := fakeDriverInt(args[idx].Value)
	offset := fakeDriverInt(args[idx+1].Value)
	if offset > len(matched) {
		matched = nil
	} else {
		matched = matched[offset:]
	}
	if limit >= 0 && limit < len(matched) {
		matched = matched[:limit]
	}

	data := make([][]driver.Value, 0, len(matched))
	for _, r := range matched {
		data = append(data, []driver.Value{
			r.factID, r.scopeID, r.generationID, r.sourceSystem, r.observedAt, r.payload,
		})
	}
	return &terraformDriftFakeRows{
		cols: []string{"fact_id", "scope_id", "generation_id", "source_system", "observed_at", "payload"},
		data: data,
	}, nil
}

func fakeDriverInt(v driver.Value) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	default:
		return 0
	}
}

type terraformDriftFakeRows struct {
	cols []string
	data [][]driver.Value
	idx  int
}

func (r *terraformDriftFakeRows) Columns() []string { return r.cols }
func (*terraformDriftFakeRows) Close() error        { return nil }
func (r *terraformDriftFakeRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.data) {
		return io.EOF
	}
	copy(dest, r.data[r.idx])
	r.idx++
	return nil
}

func terraformDriftSQLDB(t testing.TB, fake *terraformDriftFakeDB) *sql.DB {
	t.Helper()
	db := sql.OpenDB(codeflowread.WrapConnectorWithName(fake, "findings read"))
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func terraformDriftMux(t testing.TB, db *sql.DB) http.Handler {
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

func terraformDriftSeededMux(t testing.TB, fake *terraformDriftFakeDB) http.Handler {
	t.Helper()
	return terraformDriftMux(t, terraformDriftSQLDB(t, fake))
}

func terraformDriftServer(t testing.TB, library http.Handler, dbReady, graphReady bool) (*Server, http.Handler, *stubCore, *CoreCallCounter) {
	t.Helper()
	core := &stubCore{status: http.StatusOK, body: `{"relayed":true}`}
	mux := http.NewServeMux()
	mux.Handle("/", core.handler())
	upstream := newLingerServer(t, mux)
	t.Cleanup(upstream.Close)
	srv := NewServer(upstream.URL, skeletonTestKey).
		WithFindingsFlags(FindingsFlags{TerraformDrift: true}).
		WithFindingsLibrary(library).WithFindingsDBReady(dbReady).WithFindingsGraphReady(graphReady)
	counter := InstallCoreCallCounter(srv)
	return srv, srv.Handler(DefaultV0Sunset), core, counter
}

func terraformDriftRequest(target, accept, body string, headers map[string]string) *http.Request {
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, target, r)
	req.Header.Set("Authorization", "Bearer "+skeletonTestKey)
	req.Header.Set("X-Correlation-Id", "terraform-drift-test")
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req
}

func serveTerraformDrift(handler http.Handler, target, accept, body string, headers map[string]string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, terraformDriftRequest(target, accept, body, headers))
	return rec
}

type terraformDriftInput struct {
	name          string
	target        string
	body          string
	wantStatus    int
	wantScopeID   string
	wantTotal     int
	wantIDs       []string
	wantTruncated bool
	wantNextOff   int
	wantErrDetail string
}

type terraformDriftOKPayload struct {
	ScopeID       string `json:"scope_id"`
	DriftFindings []struct {
		FactID string `json:"fact_id"`
	} `json:"drift_findings"`
	FindingsCount      int    `json:"findings_count"`
	TotalFindingsCount int    `json:"total_findings_count"`
	Truncated          bool   `json:"truncated"`
	NextOffset         *int   `json:"next_offset"`
	TruthBasis         string `json:"truth_basis"`
}

func assertTerraformDriftAnswer(t *testing.T, name, accept string, in terraformDriftInput, rec *httptest.ResponseRecorder) {
	t.Helper()
	if in.wantStatus == 0 || rec.Code != in.wantStatus {
		t.Fatalf("%s: status = %d body=%q, want %d", name, rec.Code, rec.Body.String(), in.wantStatus)
	}
	gotDep, gotSun := rec.Header().Get("Deprecation"), rec.Header().Get("Sunset")
	if strings.HasPrefix(in.target, "/api/v1/") {
		if gotDep != "" || gotSun != "" {
			t.Errorf("%s: v1 headers Deprecation=%q Sunset=%q, want empty", name, gotDep, gotSun)
		}
	} else if gotDep != "true" || gotSun != DefaultV0Sunset {
		t.Errorf("%s: v0 headers Deprecation=%q Sunset=%q, want true and %q", name, gotDep, gotSun, DefaultV0Sunset)
	}
	switch in.wantStatus {
	case http.StatusOK:
		assertTerraformDriftOKBody(t, name, accept, in, rec.Body.Bytes())
	case http.StatusBadRequest, http.StatusInternalServerError:
		var errBody struct{ Error, Detail string }
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("%s: decode error JSON %q: %v", name, rec.Body.String(), err)
		}
		if errBody.Error != http.StatusText(in.wantStatus) {
			t.Errorf("%s: error = %q, want %q", name, errBody.Error, http.StatusText(in.wantStatus))
		}
		if in.wantErrDetail == "" || !strings.Contains(errBody.Detail, in.wantErrDetail) {
			t.Errorf("%s: detail = %q, want substring %q", name, errBody.Detail, in.wantErrDetail)
		}
	}
}

func assertTerraformDriftOKBody(t *testing.T, name, accept string, in terraformDriftInput, raw []byte) {
	t.Helper()
	var payload terraformDriftOKPayload
	if accept == EnvelopeMIME {
		var env struct {
			Data  terraformDriftOKPayload `json:"data"`
			Truth *struct{ Basis string } `json:"truth"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s: decode envelope JSON %q: %v", name, string(raw), err)
		}
		if env.Truth == nil || env.Truth.Basis != "semantic_facts" {
			t.Errorf("%s: envelope truth = %+v, want basis=semantic_facts", name, env.Truth)
		}
		payload = env.Data
	} else if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("%s: decode JSON %q: %v", name, string(raw), err)
	}
	if in.wantScopeID != "" && payload.ScopeID != in.wantScopeID {
		t.Errorf("%s: scope_id = %q, want %q", name, payload.ScopeID, in.wantScopeID)
	}
	if payload.TotalFindingsCount != in.wantTotal || payload.FindingsCount != len(in.wantIDs) || len(payload.DriftFindings) != len(in.wantIDs) {
		t.Fatalf("%s: total=%d count=%d len=%d, want total=%d len=%d", name, payload.TotalFindingsCount, payload.FindingsCount, len(payload.DriftFindings), in.wantTotal, len(in.wantIDs))
	}
	gotIDs := make([]string, len(payload.DriftFindings))
	for i, f := range payload.DriftFindings {
		gotIDs[i] = f.FactID
	}
	if !slices.Equal(gotIDs, in.wantIDs) {
		t.Errorf("%s: drift_findings IDs = %v, want %v", name, gotIDs, in.wantIDs)
	}
	if payload.Truncated != in.wantTruncated {
		t.Errorf("%s: truncated = %v, want %v", name, payload.Truncated, in.wantTruncated)
	}
	if in.wantTruncated && (payload.NextOffset == nil || *payload.NextOffset != in.wantNextOff) {
		t.Errorf("%s: next_offset = %v, want %d", name, payload.NextOffset, in.wantNextOff)
	} else if !in.wantTruncated && payload.NextOffset != nil {
		t.Errorf("%s: next_offset = %d, want nil", name, *payload.NextOffset)
	}
	if payload.TruthBasis != "materialized_reducer_rows" {
		t.Errorf("%s: truth_basis = %q, want materialized_reducer_rows", name, payload.TruthBasis)
	}
}

func runTerraformDriftDifferential(t *testing.T, label string, library http.Handler, inputs []terraformDriftInput) {
	t.Helper()
	srv, handler, _, onCounter := terraformDriftServer(t, library, true, false)
	standalone := deprecationHeadersMiddleware(
		v1PrefixAliasMiddleware(srv.instrumented(viaNative, library)), DefaultV0Sunset)

	coreHits := &countingLibrary{body: "unused"}
	coreOrigin := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		coreHits.calls.Add(1)
		library.ServeHTTP(w, r)
	})
	coreServer := newLingerServer(t, coreOrigin)
	t.Cleanup(coreServer.Close)
	fwd := NewServer(coreServer.URL, skeletonTestKey).WithFindingsLibrary(library).WithFindingsDBReady(true)
	fwdHandler := fwd.Handler(DefaultV0Sunset)

	for _, in := range inputs {
		for _, accept := range []string{"", EnvelopeMIME} {
			name := label + "/" + in.name + "/accept=" + accept
			want := serveTerraformDrift(standalone, in.target, accept, in.body, nil)
			got := serveTerraformDrift(handler, in.target, accept, in.body, nil)
			assertTerraformDriftAnswer(t, name, accept, in, got)
			assertRepositoriesParity(t, name+"/standalone", got, want)

			fwd.WithFindingsFlags(FindingsFlags{})
			before := coreHits.callCount()
			off := serveTerraformDrift(fwdHandler, in.target, accept, in.body, nil)
			if hits := coreHits.callCount(); hits != before+1 {
				t.Errorf("%s: OFF leg core-origin hits %d -> %d, want +1 forward", name, before, hits)
			}
			fwd.WithFindingsFlags(FindingsFlags{TerraformDrift: true})
			on := serveTerraformDrift(fwdHandler, in.target, accept, in.body, nil)
			if hits := coreHits.callCount() - (before + 1); hits != 0 {
				t.Errorf("%s: ON leg core-origin hits = %d, want 0", name, hits)
			}
			assertRepositoriesParity(t, name+"/off-forward", on, off)
		}
	}
	onCounter.AssertZero(t, "terraform drift differential "+label)
}
