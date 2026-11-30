// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package l2preflight

import "errors"

// The variables the matrix reads. They mirror the eshu-api boot constants
// (api.AuthComputeEnvVar, authread.AuthReadDSNEnv, authwrite.SessionDSNEnv,
// AuditDSNEnv, AdminReadDSNEnv, SessionWriteDSNEnv and IdentityLoginDSNEnv,
// and the cmd/eshu-api
// names); the package keeps its own
// copies so the preflight binary links only the standard library, and
// TestPreflightNamesMatchTheBoot pins them to the boot.
const (
	envResourceURI   = "ESHU_AUTH_RESOURCE_URI"
	envScopedTokens  = "ESHU_SCOPED_TOKENS_FILE"
	envAPIKey        = "ESHU_API_KEY"
	envAuthCompute   = "ESHU_API_AUTH_COMPUTE"
	envReadDSN       = "ESHU_API_AUTH_READ_DSN"
	envSessionDSN    = "ESHU_API_AUTH_SESSION_DSN"
	envAuditDSN      = "ESHU_API_AUTH_AUDIT_DSN"
	envAdminReadDSN  = "ESHU_API_AUTH_ADMIN_READ_DSN"
	envSessionWrite  = "ESHU_API_AUTH_SESSION_WRITE_DSN"
	envIdentityLogin = "ESHU_API_AUTH_IDENTITY_LOGIN_DSN"
	envLocalAuth     = "ESHU_LOCAL_AUTH"
)

// envIdentityWrite is the G5b identity_write pool DSN
// (authwrite.IdentityWriteDSNEnv, eshu-hq/eshu-api#582).
const envIdentityWrite = "ESHU_API_AUTH_IDENTITY_WRITE_DSN"

// envAdminWrite is the G6a admin_write pool DSN
// (authwrite.AdminWriteDSNEnv, eshu-hq/eshu-api#594).
const envAdminWrite = "ESHU_API_AUTH_ADMIN_WRITE_DSN"

// envProviderWrite is the G6b provider_write pool DSN
// (authwrite.ProviderWriteDSNEnv, eshu-hq/eshu-api#597).
const envProviderWrite = "ESHU_API_AUTH_PROVIDER_WRITE_DSN"

// envProviderRead is the G6c provider_read pool DSN
// (authwrite.ProviderReadDSNEnv, eshu-hq/eshu-api#600).
const envProviderRead = "ESHU_API_AUTH_PROVIDER_READ_DSN"

// envProviderProbe is the G6d provider_probe pool DSN
// (authwrite.ProviderProbeDSNEnv, eshu-hq/eshu-api#592).
const envProviderProbe = "ESHU_API_AUTH_PROVIDER_PROBE_DSN"

// envOAuthLogin is the G7b oauth_login pool DSN
// (authwrite.OAuthLoginDSNEnv, eshu-hq/eshu-api#592).
const envOAuthLogin = "ESHU_API_AUTH_OAUTH_LOGIN_DSN"

// envSAMLLogin is the G7a saml_login pool DSN
// (authwrite.SAMLLoginDSNEnv, eshu-hq/eshu-api#606). The check stays
// presence-only like every other DSN. Two SAML facts it cannot see sit
// beside it (docs/auth-g2-l2-preflight.md): the satellite must carry the
// same SAML environment as core (ESHU_SAML_PROVIDERS_JSON and the metadata
// variables it names), or the SAML routes and the "managed by
// environment" answers diverge; and a malformed SAML environment refuses
// the whole flag-on boot, so the wiring must be built before a roll.
const envSAMLLogin = "ESHU_API_AUTH_SAML_LOGIN_DSN"

// g2DSNs are the two library session-pool DSNs (internal/authwrite). The
// boot refuses ESHU_LOCAL_AUTH beside either.
var g2DSNs = []string{envSessionDSN, envAuditDSN}

// flagDSNs are the DSNs a truthy flag needs in the same change: the G1
// reader, both G2 pools, the G3 admin_read pool, the G4 session_write pool
// (eshu-hq/eshu-api#569), the G5a identity_login pool (eshu-hq/eshu-api#581),
// the G5b identity_write pool (eshu-hq/eshu-api#582), the G6a admin_write
// pool (eshu-hq/eshu-api#594), the G6b provider_write pool
// (eshu-hq/eshu-api#597), the G6c provider_read pool
// (eshu-hq/eshu-api#600) and the G7a saml_login pool
// (eshu-hq/eshu-api#606). With the flag on,
// each wave whose DSN is unset answers its routes with the local 503, never
// the relay, so an absent DSN is a FAIL. The admin_read, session_write,
// identity_login, identity_write, admin_write, provider_write,
// provider_read and saml_login DSNs must
// also be primary-pinned (target_session_attrs=read-write); the boot's pool
// pin refuses a standby on connect (authwrite.Open), and the preflight never
// reads a DSN's value, so it checks presence only.
var flagDSNs = []string{
	envReadDSN, envSessionDSN, envAuditDSN, envAdminReadDSN, envSessionWrite,
	envIdentityLogin, envIdentityWrite, envAdminWrite, envProviderWrite,
	envProviderRead, envSAMLLogin,
}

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
	rows = append(rows, render.checkFlagDSNs(d)...)
	rows = append(rows, render.checkLocalAuth(d))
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

// checkFlagDSNs (d): one row for the flag, one per DSN. A DSN row fails
// when the flag is on and the DSN is unset or empty.
func (r *Render) checkFlagDSNs(d side) []Row {
	flag := r.lookup(d, envAuthCompute)
	on := flag.truthy()
	rows := make([]Row, 0, 1+len(flagDSNs))
	switch on {
	case yes:
		rows = append(rows, row(CheckFlagDSNs, envAuthCompute, d, flag, Pass, "on"))
	case no:
		rows = append(rows, row(CheckFlagDSNs, envAuthCompute, d, flag, Pass, "off"))
	default:
		rows = append(rows, row(CheckFlagDSNs, envAuthCompute, d, flag, Unknown, "value_unknown"))
	}
	for _, name := range flagDSNs {
		b := r.lookup(d, name)
		switch on {
		case no:
			rows = append(rows, row(CheckFlagDSNs, name, d, b, Pass, "flag_off"))
		case maybe:
			rows = append(rows, row(CheckFlagDSNs, name, d, b, Unknown, "flag_unknown"))
		default:
			rows = append(rows, setRow(CheckFlagDSNs, name, d, b))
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

// checkLocalAuth (e): ESHU_LOCAL_AUTH on beside a set G2 DSN fails. The
// boot refuses the pair only with the flag on; the preflight refuses it
// regardless, since the L2 change is the one that turns the flag on.
func (r *Render) checkLocalAuth(d side) Row {
	local := r.lookup(d, envLocalAuth)
	dsn := no
	for _, name := range g2DSNs {
		switch r.lookup(d, name).set() {
		case yes:
			dsn = yes
		case maybe:
			if dsn == no {
				dsn = maybe
			}
		}
	}
	on := local.truthy()
	switch {
	case on == no:
		return row(CheckLocalAuth, envLocalAuth, d, local, Pass, "off")
	case dsn == no:
		return row(CheckLocalAuth, envLocalAuth, d, local, Pass, "no_g2_dsn")
	case on == yes && dsn == yes:
		return row(CheckLocalAuth, envLocalAuth, d, local, Fail, "on_with_g2_dsn")
	default:
		return row(CheckLocalAuth, envLocalAuth, d, local, Unknown, "undecided")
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
