// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import (
	"bytes"
	"fmt"
	"io"
	"text/tabwriter"
)

// Result is the outcome of one preflight row.
type Result string

// The three row outcomes. Only Pass lets the preflight exit zero.
const (
	Pass    Result = "PASS"
	Fail    Result = "FAIL"
	Unknown Result = "UNKNOWN"
)

// Sides of the comparison: the core-api workload and the eshu-api (dest)
// workload.
const (
	SideCore = "core"
	SideDest = "dest"
)

// Check identifiers, one per matrix row of the #525 ruling.
const (
	// CheckResourceURI (a): ESHU_AUTH_RESOURCE_URI absent on both sides.
	CheckResourceURI = "resource_uri"
	// CheckScopedTokensFile (b): ESHU_SCOPED_TOKENS_FILE parity, the path
	// and the volume source behind it.
	CheckScopedTokensFile = "scoped_tokens_file"
	// CheckAPIKey (c): ESHU_API_KEY on dest as a non-empty literal or a
	// secretKeyRef.
	CheckAPIKey = "api_key"
	// CheckFlagDSNs (d): a truthy ESHU_API_AUTH_COMPUTE needs the G1 reader
	// DSN, both G2 DSNs, the G3 admin_read DSN, the G4 session_write DSN,
	// the G5a identity_login DSN, the G5b identity_write DSN, the G6a
	// admin_write DSN, the G6b provider_write DSN, the G6c provider_read
	// DSN and the G7a saml_login DSN.
	CheckFlagDSNs = "flag_dsns"
	// CheckEgressPolicy (g): the G6d provider_probe and G7b oauth_login
	// DSNs (eshu-hq/eshu-api#619) need a restrictive egress NetworkPolicy
	// selecting the dest workload.
	CheckEgressPolicy = "egress_policy"
	// CheckEnvFrom (f): an envFrom source the render cannot resolve.
	CheckEnvFrom = "env_from"
)

// Source kinds a row can report. They name where a variable comes from,
// never what it holds.
const (
	SourceAbsent           = "absent"
	SourceLiteral          = "literal"
	SourceSecretKeyRef     = "secretKeyRef"
	SourceConfigMapKeyRef  = "configMapKeyRef"
	SourceEnvFrom          = "envFrom"
	SourceFieldRef         = "fieldRef"
	SourceResourceFieldRef = "resourceFieldRef"
	SourceValueFrom        = "valueFrom"
)

// Row is one line of the preflight report. Every field is drawn from a
// closed vocabulary or a fixed variable name: no row carries a value, a
// namespace, an object name, an image, or a host.
type Row struct {
	Check    string
	Variable string
	Side     string
	Source   string
	Result   Result
	Reason   string
}

// Report is the full preflight answer.
type Report struct {
	Rows []Row
}

// Verdict folds the rows: FAIL when any row fails, else UNKNOWN when any
// row is unknown, else PASS. A report with no rows proved nothing and is
// UNKNOWN.
func (r Report) Verdict() Result {
	if len(r.Rows) == 0 {
		return Unknown
	}
	verdict := Pass
	for _, row := range r.Rows {
		switch row.Result {
		case Fail:
			return Fail
		case Unknown:
			verdict = Unknown
		}
	}
	return verdict
}

// WriteText writes the report as an aligned table followed by a verdict
// line.
func (r Report) WriteText(w io.Writer) error {
	// The table is laid out in memory (a bytes.Buffer never fails), so the
	// one write to w carries the only error. The tabwriter and Fprint
	// writes below target that in-memory buffer, so their errors are
	// unreachable and discarded.
	var buf bytes.Buffer
	tw := tabwriter.NewWriter(&buf, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "CHECK\tVARIABLE\tSIDE\tSOURCE\tRESULT\tREASON")
	for _, row := range r.Rows {
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n",
			row.Check, row.Variable, row.Side, row.Source, row.Result, row.Reason)
	}
	_ = tw.Flush()
	_, _ = fmt.Fprintf(&buf, "verdict: %s\n", r.Verdict())
	_, err := w.Write(buf.Bytes())
	return err
}
