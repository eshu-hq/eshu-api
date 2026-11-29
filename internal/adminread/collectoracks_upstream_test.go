// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package adminread

import (
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

// acksUpstreamStore is the pinned core acknowledgement store at eshu
// 826eb8b9d2 (gated by scripts/parity.d/admin-321-collector-acks.sh).
const acksUpstreamStore = "../../contracts/upstream/collector_terminal_failure_ack.go"

// TestCollectorAcksSQLMatchesUpstream requires the list statement and
// both limits to equal core's constants byte for byte.
func TestCollectorAcksSQLMatchesUpstream(t *testing.T) {
	t.Parallel()

	core := upstreamConsts(t, acksUpstreamStore)
	for name, local := range map[string]string{
		"terminalFailureAckListQuery":        terminalFailureAckListQuery,
		"defaultTerminalFailureAckListLimit": strconv.Itoa(defaultTerminalFailureAckListLimit),
		"maxTerminalFailureAckListLimit":     strconv.Itoa(maxTerminalFailureAckListLimit),
	} {
		want, ok := core[name]
		if !ok {
			t.Errorf("core copy has no constant %s", name)
			continue
		}
		if local != want {
			t.Errorf("%s drifted from core:\n got %q\nwant %q", name, local, want)
		}
	}
}

// TestCollectorAcksGrantsMatchUpstream requires the acknowledgement
// grant to name exactly the ten columns of core's pinned select list
// (COALESCE unwrapped), the instance grant to name exactly S3's four
// columns, neither to name actor_id_hash or configuration, the package
// doc to carry both statements, and S3's text to stay pinned.
func TestCollectorAcksGrantsMatchUpstream(t *testing.T) {
	t.Parallel()

	list := upstreamConsts(t, acksUpstreamStore)["terminalFailureAckListQuery"]
	selectList := list[strings.Index(list, "SELECT")+len("SELECT") : strings.Index(list, "FROM collector_terminal_failure_acknowledgements")]
	var columns []string
	for _, column := range strings.Split(selectList, ",") {
		// COALESCE(correlation_id, '') splits into its column and "'')".
		column = strings.TrimPrefix(strings.TrimSpace(column), "COALESCE(")
		if column == "'')" {
			continue
		}
		columns = append(columns, column)
	}
	if len(columns) != 10 {
		t.Fatalf("core select list columns = %q, want ten", columns)
	}
	want := []string{
		"GRANT SELECT (" + strings.Join(columns, ", ") + ") ON collector_terminal_failure_acknowledgements TO eshu_api_admin_read",
		"GRANT SELECT (instance_id, collector_kind, extension_hosted, projection_current) ON collector_instances TO eshu_api_admin_read",
	}
	if len(CollectorAcksGrants) != len(want) {
		t.Fatalf("CollectorAcksGrants = %q, want %q", CollectorAcksGrants, want)
	}
	for i := range want {
		if CollectorAcksGrants[i] != want[i] {
			t.Errorf("grant %d = %q\nwant %q", i, CollectorAcksGrants[i], want[i])
		}
	}
	wantS3 := "SELECT instance_id, collector_kind, extension_hosted, projection_current\n" +
		"FROM collector_instances\n" +
		"WHERE instance_id = ANY($1::text[])"
	if ackInstanceProjectionQuery != wantS3 {
		t.Errorf("ackInstanceProjectionQuery = %q, want %q", ackInstanceProjectionQuery, wantS3)
	}
	for _, grant := range CollectorAcksGrants {
		for _, column := range []string{"actor_id_hash", "configuration", "enabled", "deactivated_at", "scan_interval_ns", "projection_source_sha256", "projection_version"} {
			if strings.Contains(grant, column) {
				t.Errorf("grant %q names %s", grant, column)
			}
		}
	}

	file, err := parser.ParseFile(token.NewFileSet(), "adminread.go", nil, parser.ParseComments|parser.PackageClauseOnly)
	if err != nil {
		t.Fatal(err)
	}
	doc := collapse(file.Doc.Text())
	for _, grant := range CollectorAcksGrants {
		if !strings.Contains(doc, grant+";") {
			t.Errorf("package doc does not carry %q", grant)
		}
	}
}
