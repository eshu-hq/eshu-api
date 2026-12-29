// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

// Package idpegress builds the guarded HTTP clients the auth library
// uses for its outbound IdP calls: the auth-G6d provider-config
// connection-test probe (OIDC discovery, the SAML metadata_url fetch, the
// GitHub API-root GET), the auth-G7b OIDC and GitHub login fetch
// (discovery, token exchange, JWKS, the GitHub API calls), and the OIDC
// bearer discovery/JWKS fetch (ScopedTokenDeps.HTTPClient, eshu#11945).
// It is the eshu-api half of the #603 and #609 arbiter rulings' fail-closed
// two-layer SSRF guard: the upstream injectable HTTP client seams (core
// auth wiring Deps.ProbeHTTPClient, eshu-hq/eshu#11862,
// Deps.LoginHTTPClient, pinned go/coreserve v0.6.0, and
// ScopedTokenDeps.HTTPClient, pinned go/coreserve v0.9.5) carry these
// clients, and the merged eshu-hq/eshu-api#619 egress gate is the second
// layer. Neither layer alone passes. The probe, login, and bearer clients
// share one guarded builder but keep separate timeouts, redirect caps,
// and error names, so each policy stays independently tunable.
//
// The guard, in request order:
//
//   - The RoundTripper refuses any URL whose scheme is not https, and any
//     URL carrying userinfo, before any dial.
//   - The DialContext resolves the host's ALL A and AAAA records and
//     refuses the dial when ANY resolved address is non-global: loopback,
//     RFC 1918, 169.254.0.0/16 (link-local, the cloud metadata range),
//     100.64.0.0/10 (CGNAT shared space), 0.0.0.0/8, multicast,
//     unspecified, ::1, fe80::/10, fc00::/7, and the reserved 240.0.0.0/4
//     range, enumerated as CIDRs with !IsGlobalUnicast as the backstop.
//     A literal-IP host is validated the same way with no resolution.
//     This defeats DNS rebinding and TOCTOU renames: every connection the
//     client opens goes through this check.
//   - The dial goes to the validated resolved IP, never back to the
//     hostname, while TLS keeps ServerName on the original hostname, so
//     the certificate still authenticates the IdP.
//   - The transport sets no Proxy: ProxyFromEnvironment is never
//     consulted.
//   - CheckRedirect caps the chain at each client's redirect cap and re-checks the
//     scheme on every hop; the dial guard re-validates every hop's host
//     when its connection opens.
//
// Response body bounds stay library-side (the SAML tester caps the
// metadata document, the OIDC and GitHub testers read their small JSON
// documents), and the request context (the write lane's 4s deadline)
// bounds every call. A guard denial is an error from the client; the
// library's testers discard it and answer their existing fixed Detail, so
// the denial surface is a probe failure with no API change and no IdP or
// target bytes in the error text.
package idpegress

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"time"
)

// probeClientTimeout bounds one probe call end to end. It mirrors the
// upstream host binaries' explicit client (eshu-hq/eshu#11862); the write
// lane's 4s request deadline always binds tighter in production.
const probeClientTimeout = 15 * time.Second

// maxProbeRedirects caps the redirect chain the probe client follows.
const maxProbeRedirects = 5

// loginClientTimeout bounds one login fetch end to end. It is the login
// client's own constant, deliberately not shared with
// probeClientTimeout, so the unauthenticated login budget can move
// without touching the probe's (eshu-hq/eshu-api#609).
const loginClientTimeout = 15 * time.Second

// maxLoginRedirects caps the redirect chain the login client follows. It
// is the login client's own constant, like loginClientTimeout.
const maxLoginRedirects = 5

// bearerClientTimeout bounds one OIDC bearer discovery or JWKS fetch end
// to end (eshu#11945). It is the bearer client's own constant, separate
// from probeClientTimeout and loginClientTimeout, so token-verification
// egress stays independently tunable.
const bearerClientTimeout = 10 * time.Second

// maxBearerRedirects caps the redirect chain the OIDC bearer client
// follows. It is the bearer client's own constant, like
// bearerClientTimeout.
const maxBearerRedirects = 5

// denyCIDRs are the non-global ranges the dial guard refuses. The list is
// explicit: it does not rely on IsPrivate alone, which misses link-local,
// CGNAT, multicast, and reserved space. !IsGlobalUnicast stays as the
// backstop for what no CIDR names.
var denyCIDRs = []string{
	"127.0.0.0/8",   // IPv4 loopback
	"::1/128",       // IPv6 loopback
	"10.0.0.0/8",    // RFC 1918
	"172.16.0.0/12", // RFC 1918
	"192.168.0.0/16",
	"169.254.0.0/16", // link-local, incl. the cloud metadata services
	"100.64.0.0/10",  // CGNAT shared space
	"0.0.0.0/8",      // "this network"
	"224.0.0.0/4",    // IPv4 multicast
	"ff00::/8",       // IPv6 multicast
	"::/128",         // unspecified
	"fe80::/10",      // IPv6 link-local
	"fc00::/7",       // IPv6 unique-local
	"240.0.0.0/4",    // reserved, incl. the limited broadcast address
}

// denyPrefixes are denyCIDRs parsed at init. A parse failure is a
// programmer error: the package refuses to build a client without its
// full deny set.
var denyPrefixes = func() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(denyCIDRs))
	for _, c := range denyCIDRs {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			panic("idpegress: deny CIDR " + c + " does not parse")
		}
		out = append(out, p)
	}
	return out
}()

// errProbeScheme is the scheme refusal. errProbeDial is the dial refusal.
// Both name the rule only, never the URL, host, or address: the library's
// testers surface a fixed Detail, and no target bytes may reach logs.
var (
	errProbeScheme = errors.New("idpegress: the probe URL must use https with no userinfo")
	errProbeDial   = errors.New("idpegress: the probe host resolves to a non-global address")
	errProbeRedir  = errors.New("idpegress: the probe redirect is refused")
)

// The login client's refusals: the same rules under the login client's own
// neutral names, so a login denial never reads as a probe denial. They
// name the rule only, never the URL, host, or address.
var (
	errLoginScheme = errors.New("idpegress: the login URL must use https with no userinfo")
	errLoginDial   = errors.New("idpegress: the login host resolves to a non-global address")
	errLoginRedir  = errors.New("idpegress: the login redirect is refused")
)

// The OIDC bearer client's refusals: the same rules under the bearer
// client's own neutral names, so a bearer discovery/JWKS denial never
// reads as a probe or login denial. They name the rule only, never the
// URL, host, or address.
var (
	errBearerScheme = errors.New("idpegress: the bearer URL must use https with no userinfo")
	errBearerDial   = errors.New("idpegress: the bearer host resolves to a non-global address")
	errBearerRedir  = errors.New("idpegress: the bearer redirect is refused")
)

// guardPolicy is one guarded client's tunable surface: its end-to-end
// timeout, its redirect cap, and the refusal errors its guard returns.
// The probe, login, and bearer clients each carry their own policy value.
type guardPolicy struct {
	timeout   time.Duration
	maxRedir  int
	schemeErr error
	dialErr   error
	redirErr  error
}

// probePolicy is the G6d probe client's policy.
var probePolicy = guardPolicy{
	timeout: probeClientTimeout, maxRedir: maxProbeRedirects,
	schemeErr: errProbeScheme, dialErr: errProbeDial, redirErr: errProbeRedir,
}

// loginPolicy is the G7b login client's policy.
var loginPolicy = guardPolicy{
	timeout: loginClientTimeout, maxRedir: maxLoginRedirects,
	schemeErr: errLoginScheme, dialErr: errLoginDial, redirErr: errLoginRedir,
}

// bearerPolicy is the OIDC bearer discovery/JWKS client's policy.
var bearerPolicy = guardPolicy{
	timeout: bearerClientTimeout, maxRedir: maxBearerRedirects,
	schemeErr: errBearerScheme, dialErr: errBearerDial, redirErr: errBearerRedir,
}

// lookupFunc resolves a hostname to ALL its addresses (A and AAAA).
type lookupFunc func(ctx context.Context, host string) ([]netip.Addr, error)

// dialFunc opens one connection.
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// defaultLookup resolves through the process resolver.
func defaultLookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, a := range addrs {
		if addr, ok := netip.AddrFromSlice(a.IP); ok {
			out = append(out, addr.Unmap())
		}
	}
	return out, nil
}

// isDenied reports whether addr is non-global: a deny-CIDR member, or
// outside global unicast by the backstop.
func isDenied(addr netip.Addr) bool {
	for _, p := range denyPrefixes {
		if p.Contains(addr) {
			return true
		}
	}
	return !addr.IsGlobalUnicast()
}

// resolveValidated resolves host and refuses it when ANY resolved address
// is non-global. It returns the validated addresses in resolver order.
// A literal-IP host is validated with no resolution. dialErr is the
// calling policy's refusal.
func resolveValidated(ctx context.Context, lookup lookupFunc, host string, dialErr error) ([]netip.Addr, error) {
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if isDenied(addr) {
			return nil, dialErr
		}
		return []netip.Addr{addr}, nil
	}
	addrs, err := lookup(ctx, host)
	if err != nil || len(addrs) == 0 {
		return nil, dialErr
	}
	for _, addr := range addrs {
		if isDenied(addr.Unmap()) {
			return nil, dialErr
		}
	}
	return addrs, nil
}

// guardDialer dials only validated resolved IPs.
type guardDialer struct {
	lookup  lookupFunc
	dial    dialFunc
	dialErr error
}

// dialContext resolves addr's host through the guard and dials the first
// validated IP on addr's port. The hostname is never dialed.
func (g *guardDialer) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, g.dialErr
	}
	addrs, err := resolveValidated(ctx, g.lookup, host, g.dialErr)
	if err != nil {
		return nil, err
	}
	return g.dial(ctx, network, net.JoinHostPort(addrs[0].String(), port))
}

// schemeGate refuses non-https URLs and URLs with userinfo before the
// inner RoundTripper runs.
type schemeGate struct {
	inner     http.RoundTripper
	schemeErr error
}

func (s *schemeGate) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL == nil || req.URL.Scheme != "https" || req.URL.User != nil {
		return nil, s.schemeErr
	}
	return s.inner.RoundTrip(req)
}

// newCheckRedirect returns the redirect policy for one guarded client: it
// caps the chain at the policy's maximum and re-checks the scheme on
// every hop. The dial guard re-validates every hop's host when its
// connection opens.
func newCheckRedirect(p guardPolicy) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= p.maxRedir {
			return p.redirErr
		}
		if req.URL == nil || req.URL.Scheme != "https" || req.URL.User != nil {
			return p.schemeErr
		}
		return nil
	}
}

// newGuardedClientWithSeams builds one guarded client under policy p over
// the given seams. A nil lookup selects the process resolver, a nil dial
// the plain dialer, a nil tlsConfig the strict TLS floor, and a nil inner
// the default transport (with the guarded dialer). Tests pass seams to
// pin the pin, the zero-dial refusals, and the SNI behavior.
func newGuardedClientWithSeams(p guardPolicy, lookup lookupFunc, dial dialFunc, tlsConfig *tls.Config, inner http.RoundTripper) *http.Client {
	if lookup == nil {
		lookup = defaultLookup
	}
	if dial == nil {
		dial = (&net.Dialer{}).DialContext
	}
	g := &guardDialer{lookup: lookup, dial: dial, dialErr: p.dialErr}
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	if inner == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.Proxy = nil
		tr.DialContext = g.dialContext
		tr.DialTLSContext = nil
		tr.TLSClientConfig = tlsConfig
		inner = tr
	}
	return &http.Client{
		Transport:     &schemeGate{inner: inner, schemeErr: p.schemeErr},
		CheckRedirect: newCheckRedirect(p),
		Timeout:       p.timeout,
	}
}

// newProbeClientWithSeams builds the guarded probe client over the given
// seams.
func newProbeClientWithSeams(lookup lookupFunc, dial dialFunc, tlsConfig *tls.Config, inner http.RoundTripper) *http.Client {
	return newGuardedClientWithSeams(probePolicy, lookup, dial, tlsConfig, inner)
}

// newLoginClientWithSeams builds the guarded login client over the given
// seams.
func newLoginClientWithSeams(lookup lookupFunc, dial dialFunc, tlsConfig *tls.Config, inner http.RoundTripper) *http.Client {
	return newGuardedClientWithSeams(loginPolicy, lookup, dial, tlsConfig, inner)
}

// newBearerClientWithSeams builds the guarded OIDC bearer client over the
// given seams.
func newBearerClientWithSeams(lookup lookupFunc, dial dialFunc, tlsConfig *tls.Config, inner http.RoundTripper) *http.Client {
	return newGuardedClientWithSeams(bearerPolicy, lookup, dial, tlsConfig, inner)
}

// NewProbeClient returns the strict guarded probe client for the G6d
// connection-test probe. It fails closed: any guard denial is an error
// the library's testers turn into their fixed probe-failure Detail.
func NewProbeClient() *http.Client {
	return newProbeClientWithSeams(nil, nil, nil, nil)
}

// NewLoginClient returns the strict guarded login client for the G7b OIDC
// and GitHub login fetch, fed to the wiring's LoginHTTPClient seam. It is
// a distinct client from NewProbeClient's, with its own timeout, redirect
// cap, and refusal errors. It fails closed: any guard denial is an error
// the library's login handlers fail on, never a fallback dial.
func NewLoginClient() *http.Client {
	return newLoginClientWithSeams(nil, nil, nil, nil)
}

// NewBearerClient returns the strict guarded HTTP client for OIDC bearer
// discovery and JWKS fetches, fed to coreserve.ScopedTokenDeps.HTTPClient
// (eshu#11945). It is a distinct client from NewProbeClient and
// NewLoginClient, with its own timeout, redirect cap, and refusal errors.
// It fails closed: any guard denial is an error the bearer resolver fails
// on, never a fallback dial.
func NewBearerClient() *http.Client {
	return newBearerClientWithSeams(nil, nil, nil, nil)
}
