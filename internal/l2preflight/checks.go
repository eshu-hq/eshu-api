// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import "errors"

// The variables the matrix reads. They mirror the cohesive pool
// constants (pgpools.ReadDSNEnv, pgpools.AuthWriteDSNEnv,
// pgpools.AuditWriteDSNEnv, and the cmd/eshu-api names); the package
// keeps its own copies so the preflight binary links only the
// standard library, and TestPreflightNamesMatchTheBoot pins them.
const (
	envResourceURI   = "ESHU_AUTH_RESOURCE_URI"
	envScopedTokens  = "ESHU_SCOPED_TOKENS_FILE"
	envAPIKey        = "ESHU_API_KEY"
	envReadDSN       = "ESHU_API_READ_DSN"
	envAuthWriteDSN  = "ESHU_API_AUTH_WRITE_DSN"
	envAuditWriteDSN = "ESHU_API_AUDIT_WRITE_DSN"
)

// authDSNs are the cohesive DSNs auth serving requires together
// (#889): the read pool and the auth writer pool. Configuring either
// requires both; each lane whose pool is unset answers its routes
// with the local 503, so partial wiring is a FAIL. Both must also be
// primary-pinned; the boot's pool pin refuses a standby on connect
// (pgpools.Open), and the preflight never reads a DSN's value, so it
// checks presence only. The SAML environment note of the retired
// per-lane pools still holds: the satellite must carry the same SAML
// environment as core or the SAML answers diverge, and a malformed
// SAML environment refuses the flag-on boot.
var authDSNs = []string{envReadDSN, envAuthWriteDSN}

// Check runs the #525 preflight matrix over render for the core-api
// workload core and the eshu-api workload dest. It returns an error only
// when a target cannot be found; every finding is a Row.
func Check(render *Render, core, dest Target) (Report, error) {
	if render == nil {
		return Report{}, errors.New("l2preflight: no render")
	}
	c, err := render.resolve(SideCore, core)
	if err != nil {
		return Report{}, err
	}
	d, err := render.resolve(SideDest, dest)
	if err != nil {
		return Report{}, err
	}
	var rows []Row
	rows = append(rows, render.checkResourceURI(c), render.checkResourceURI(d))
	rows = append(rows, render.checkScopedTokens(c, d)...)
	rows = append(rows, render.checkAPIKey(d))
	rows = append(rows, render.checkAuthDSNs(d)...)
	rows = append(rows, render.checkEgressPolicy(d)...)
	rows = append(rows, render.checkEnvFrom(c)...)
	rows = append(rows, render.checkEnvFrom(d)...)
	return Report{Rows: rows}, nil
}

func row(check, variable string, s side, b binding, result Result, reason string) Row {
	return Row{Check: check, Variable: variable, Side: s.label, Source: b.source, Result: result, Reason: reason}
}

// checkResourceURI (a): any definition fails, an empty one included; the
// render cannot rule out a later expansion and the ruling asks for absence.
func (r *Render) checkResourceURI(s side) Row {
	b := r.lookup(s, envResourceURI)
	switch b.presence {
	case absent:
		return row(CheckResourceURI, envResourceURI, s, b, Pass, "absent")
	case present:
		return row(CheckResourceURI, envResourceURI, s, b, Fail, "defined")
	default:
		return row(CheckResourceURI, envResourceURI, s, b, Unknown, "presence_unknown")
	}
}

// checkAPIKey (c): the dest key must be a non-empty literal or a required
// secretKeyRef.
func (r *Render) checkAPIKey(d side) Row {
	b := r.lookup(d, envAPIKey)
	switch {
	case b.source == SourceConfigMapKeyRef && b.presence != absent:
		// A key from a ConfigMap is never acceptable, resolved or not.
		return row(CheckAPIKey, envAPIKey, d, b, Fail, "not_literal_or_secret")
	case b.presence == presenceUnknown:
		return row(CheckAPIKey, envAPIKey, d, b, Unknown, "presence_unknown")
	case b.presence == absent:
		return row(CheckAPIKey, envAPIKey, d, b, Fail, "absent")
	case b.source == SourceSecretKeyRef:
		return row(CheckAPIKey, envAPIKey, d, b, Pass, "secret")
	case b.source == SourceLiteral && b.set() == yes:
		return row(CheckAPIKey, envAPIKey, d, b, Pass, "non_empty_literal")
	case b.source == SourceLiteral && b.set() == maybe:
		return row(CheckAPIKey, envAPIKey, d, b, Unknown, "value_unknown")
	case b.source == SourceLiteral:
		return row(CheckAPIKey, envAPIKey, d, b, Fail, "empty_literal")
	default:
		return row(CheckAPIKey, envAPIKey, d, b, Fail, "not_literal_or_secret")
	}
}

// checkAuthDSNs (d): one row per cohesive DSN plus one for the
// optional audit DSN. When none is configured (all definitively
// absent or empty, audit included), the required rows pass with
// "all_absent" and the audit row passes with "optional_absent". Once
// any of the three is set, both required DSNs must be set (partial
// wiring fails closed) while the audit DSN stays optional: absent
// passes, set passes, undecidable is UNKNOWN. When nothing is
// confirmed set but something cannot be decided, rows stay UNKNOWN.
func (r *Render) checkAuthDSNs(d side) []Row {
	names := append(append([]string{}, authDSNs...), envAuditWriteDSN)
	bindings := make([]binding, len(names))
	anySet, anyUnknown := false, false
	for i, name := range names {
		b := r.lookup(d, name)
		bindings[i] = b
		switch b.set() {
		case yes:
			anySet = true
		case maybe:
			anyUnknown = true
		}
	}
	rows := make([]Row, 0, len(names))
	for i, name := range names {
		b := bindings[i]
		if name == envAuditWriteDSN && !anyUnknown && b.set() != maybe {
			// The audit pool is optional in every decided state.
			if b.set() == yes {
				rows = append(rows, row(CheckAuthDSNs, name, d, b, Pass, "set"))
			} else {
				rows = append(rows, row(CheckAuthDSNs, name, d, b, Pass, "optional_absent"))
			}
			continue
		}
		switch {
		case anySet:
			if name == envAuditWriteDSN && b.set() == no {
				rows = append(rows, row(CheckAuthDSNs, name, d, b, Pass, "optional_absent"))
			} else {
				rows = append(rows, setRow(CheckAuthDSNs, name, d, b))
			}
		case anyUnknown:
			if b.set() == maybe {
				rows = append(rows, row(CheckAuthDSNs, name, d, b, Unknown, "presence_unknown"))
			} else {
				rows = append(rows, row(CheckAuthDSNs, name, d, b, Unknown, "auth_dsns_unknown"))
			}
		default:
			rows = append(rows, row(CheckAuthDSNs, name, d, b, Pass, "all_absent"))
		}
	}
	return rows
}

func setRow(check, name string, s side, b binding) Row {
	switch b.set() {
	case yes:
		return row(check, name, s, b, Pass, "set")
	case no:
		return row(check, name, s, b, Fail, "unset_or_empty")
	default:
		return row(check, name, s, b, Unknown, "presence_unknown")
	}
}

// checkEnvFrom (f): every envFrom source the render cannot resolve is its
// own UNKNOWN row, so a hidden source is never read as proof of absence.
func (r *Render) checkEnvFrom(s side) []Row {
	var rows []Row
	for _, reason := range r.unresolvedEnvFrom(s) {
		rows = append(rows, Row{Check: CheckEnvFrom, Variable: "-", Side: s.label, Source: SourceEnvFrom, Result: Unknown, Reason: reason})
	}
	return rows
}
