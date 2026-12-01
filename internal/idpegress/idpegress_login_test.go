// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package idpegress

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The login client tests mirror the seven probe tripwires
// (idpegress_test.go) against NewLoginClient's seams: the unauthenticated
// login path gets the same fail-closed guard as the authenticated probe,
// with its own timeout, redirect cap, and error names so the two policies
// stay independently tunable (eshu-hq/eshu-api#609).

// TestLoginClientRejectsHTTPScheme pins the scheme gate: an http URL is
// refused before any dial, and the inner transport sees zero hits.
func TestLoginClientRejectsHTTPScheme(t *testing.T) {
	inner := &stubTransport{}
	dials := &stubDials{err: errors.New("must not dial")}
	client := newLoginClientWithSeams(nil, dials.recordDial, nil, inner)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "http://idp.example.invalid/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := client.Do(req); !errors.Is(err, errLoginScheme) {
		t.Fatalf("http login URL error = %v, want the login scheme refusal identity", err)
	}
	if got := inner.hits.Load(); got != 0 {
		t.Errorf("inner transport hits = %d, want 0", got)
	}
	if len(dials.addrs) != 0 {
		t.Errorf("dials = %v, want none", dials.addrs)
	}
}

// TestLoginClientRejectsNonGlobalLiterals pins the dial gate over literal
// IP hosts: every deny CIDR in the ruling's list is refused with zero
// dials, whatever the port.
func TestLoginClientRejectsNonGlobalLiterals(t *testing.T) {
	denied := []string{
		"127.0.0.1", "127.0.0.2", "::1",
		"10.0.0.1", "172.16.0.1", "172.31.255.255", "192.168.1.1",
		"169.254.169.254", "169.254.10.20",
		"100.64.0.1", "100.127.255.254",
		"0.0.0.0", "0.1.2.3",
		"224.0.0.1", "ff02::1",
		"::",
		"fe80::1", "fc00::1",
	}
	for _, host := range denied {
		t.Run(host, func(t *testing.T) {
			dials := &stubDials{err: errors.New("must not dial")}
			client := newLoginClientWithSeams(nil, dials.recordDial, nil, nil)
			u := "https://[" + host + "]/"
			if !strings.Contains(host, ":") {
				u = "https://" + host + ":8443/"
			}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if _, err := client.Do(req); err == nil {
				t.Fatalf("https://%s = nil error, want a dial refusal", host)
			}
			if len(dials.addrs) != 0 {
				t.Errorf("dials = %v, want none", dials.addrs)
			}
		})
	}
}

// TestLoginClientRejectsMixedDNSAnswer pins the ANY-non-global rule: one
// private address among public answers refuses the whole host with zero
// dials.
func TestLoginClientRejectsMixedDNSAnswer(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("203.0.113.7"),
			netip.MustParseAddr("10.9.9.9"),
		}, nil
	}
	dials := &stubDials{err: errors.New("must not dial")}
	client := newLoginClientWithSeams(lookup, dials.recordDial, nil, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://mixed.example.invalid/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("mixed public+private DNS answer = nil error, want a refusal")
	}
	if len(dials.addrs) != 0 {
		t.Errorf("dials = %v, want none", dials.addrs)
	}
}

// TestLoginClientDialsPinnedValidatedIP pins the TOCTOU pin: the dial goes
// to the validated resolved IP, never back to the hostname.
func TestLoginClientDialsPinnedValidatedIP(t *testing.T) {
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{
			netip.MustParseAddr("203.0.113.7"),
			netip.MustParseAddr("198.51.100.9"),
		}, nil
	}
	dials := &stubDials{err: errors.New("pinned dial refused by stub")}
	client := newLoginClientWithSeams(lookup, dials.recordDial, nil, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://pinned.example.invalid/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("stubbed dial = nil error, want the stub refusal")
	}
	if len(dials.addrs) != 1 || dials.addrs[0] != "203.0.113.7:443" {
		t.Errorf("dials = %v, want exactly [203.0.113.7:443]", dials.addrs)
	}
}

// TestLoginClientRedirectPolicy pins the redirect cap and re-validation:
// an https-to-http downgrade is refused, and the sixth redirect is
// refused, without reaching the inner transport.
func TestLoginClientRedirectPolicy(t *testing.T) {
	inner := &stubTransport{}
	client := newLoginClientWithSeams(nil, nil, nil, inner)
	next, err := url.Parse("https://next.example.invalid/")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	downgrade, err := url.Parse("http://next.example.invalid/")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	check := client.CheckRedirect
	if check == nil {
		t.Fatal("the login client has no redirect policy")
	}
	req := func(u *url.URL) *http.Request {
		r, err := http.NewRequest(http.MethodGet, u.String(), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		return r
	}
	if err := check(req(downgrade), []*http.Request{req(next)}); !errors.Is(err, errLoginRedir) {
		t.Errorf("redirect to http error = %v, want the login redirect refusal identity", err)
	}
	via := make([]*http.Request, 5)
	for i := range via {
		via[i] = req(next)
	}
	if err := check(req(next), via); !errors.Is(err, errLoginRedir) {
		t.Errorf("redirect %d error = %v, want the login redirect refusal identity", len(via)+1, err)
	}
	if got := inner.hits.Load(); got != 0 {
		t.Errorf("inner transport hits = %d, want 0", got)
	}
}

// TestLoginClientPositivePublicTLSControl pins the pass leg: a public IP
// answer dials the pinned IP and a 200 comes back, with SNI on the
// original hostname. It also pins the login client's own timeout.
func TestLoginClientPositivePublicTLSControl(t *testing.T) {
	srv := tlsStubServer(t)
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	}
	dials := &stubDials{}
	dialToSrv := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.addrs = append(dials.addrs, addr)
		d := net.Dialer{}
		return d.DialContext(ctx, network, srv.Listener.Addr().String())
	}
	client := newLoginClientWithSeams(lookup, dialToSrv, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // test-only trust of the stub CAs.
		ServerName:         "public.example.invalid",
		MinVersion:         tls.VersionTLS12,
	}, nil)
	if client.Timeout != 15*time.Second {
		t.Errorf("login client timeout = %v, want 15s", client.Timeout)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://public.example.invalid/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("public login fetch = %v, want a passing 200", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("public login fetch status = %d, want 200", resp.StatusCode)
	}
	if len(dials.addrs) != 1 || dials.addrs[0] != "203.0.113.7:443" {
		t.Errorf("dials = %v, want exactly [203.0.113.7:443]", dials.addrs)
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("server hits = %d, want 1", got)
	}
	if got, _ := srv.sni.Load().(string); got != "public.example.invalid" {
		t.Errorf("TLS ServerName = %q, want the original hostname", got)
	}
	badReq, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://169.254.169.254/latest/meta-data/", nil)
	if err != nil {
		t.Fatalf("new link-local request: %v", err)
	}
	if _, err := client.Do(badReq); !errors.Is(err, errLoginDial) {
		t.Errorf("link-local fetch error = %v, want the login dial guard error identity", err)
	}
}

// TestLoginClientRedirectToPrivateDenied pins the per-hop dial
// re-validation: a trusted first hop that redirects at the dial layer to
// link-local is refused with zero link-local dials.
func TestLoginClientRedirectToPrivateDenied(t *testing.T) {
	srv := tlsRedirectServer(t, "https://169.254.169.254/latest/meta-data/")
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
	}
	dials := &stubDials{}
	dialToSrv := func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.addrs = append(dials.addrs, addr)
		if strings.HasPrefix(addr, "169.254.") {
			return nil, errors.New("link-local must never be dialed")
		}
		d := net.Dialer{}
		return d.DialContext(ctx, network, srv.Listener.Addr().String())
	}
	client := newLoginClientWithSeams(lookup, dialToSrv, &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // test-only trust of the stub CAs.
		ServerName:         "first.example.invalid",
		MinVersion:         tls.VersionTLS12,
	}, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://first.example.invalid/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := client.Do(req); err == nil {
		t.Fatal("redirect to link-local = nil error, want a dial refusal")
	}
	for _, addr := range dials.addrs {
		if strings.HasPrefix(addr, "169.254.") {
			t.Errorf("dials = %v, want no link-local dial", dials.addrs)
		}
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("first-hop hits = %d, want 1", got)
	}
}

// TestNewLoginClientIsGuardedAndDistinct pins the exported constructor: it
// refuses a link-local literal with no network reach, carries its own
// timeout and redirect policy, and is a distinct client from the probe
// client (no shared instance, no alias).
func TestNewLoginClientIsGuardedAndDistinct(t *testing.T) {
	login := NewLoginClient()
	probe := NewProbeClient()
	if login == probe {
		t.Fatal("NewLoginClient returned the probe client instance")
	}
	if login.Timeout != 15*time.Second {
		t.Errorf("login timeout = %v, want 15s", login.Timeout)
	}
	if login.CheckRedirect == nil {
		t.Fatal("the login client has no redirect policy")
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://169.254.169.254/latest/meta-data/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := login.Do(req); err == nil {
		t.Fatal("link-local login fetch = nil error, want a dial refusal")
	} else if !errors.Is(err, errLoginDial) {
		t.Errorf("link-local refusal = %q, want the login dial guard error identity", err)
	}
}
