// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package idpegress

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// The bearer client tests pin NewBearerClient's seams for OIDC bearer
// discovery and JWKS fetches (coreserve.ScopedTokenDeps.HTTPClient,
// eshu#11945): HTTPS-only, no userinfo, non-global literal and DNS
// refusals (including DNS rebinding across connections), redirect cap
// and scheme/hop re-validation, pinned-IP dialing with SNI, and its own
// 10s timeout and neutral refusal errors.

func TestBearerClientRejectsHTTPSchemeAndUserinfo(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{name: "http scheme", raw: "http://idp.example.invalid/.well-known/openid-configuration"},
		{name: "userinfo", raw: "https://user:pass@idp.example.invalid/.well-known/openid-configuration"},
		{name: "empty userinfo", raw: "https://user@idp.example.invalid/jwks.json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inner := &stubTransport{}
			dials := &stubDials{err: errors.New("must not dial")}
			client := newBearerClientWithSeams(nil, dials.recordDial, nil, inner)
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tc.raw, nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if _, err := client.Do(req); !errors.Is(err, errBearerScheme) {
				t.Fatalf("%s error = %v, want errBearerScheme", tc.name, err)
			}
			if got := inner.hits.Load(); got != 0 {
				t.Errorf("inner transport hits = %d, want 0", got)
			}
			if len(dials.addrs) != 0 {
				t.Errorf("dials = %v, want none", dials.addrs)
			}
		})
	}
}

func TestBearerClientRejectsNonGlobalLiterals(t *testing.T) {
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
			client := newBearerClientWithSeams(nil, dials.recordDial, nil, nil)
			u := "https://[" + host + "]/"
			if !strings.Contains(host, ":") {
				u = "https://" + host + ":8443/"
			}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, u, nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			if _, err := client.Do(req); !errors.Is(err, errBearerDial) {
				t.Fatalf("https://%s error = %v, want errBearerDial", host, err)
			}
			if len(dials.addrs) != 0 {
				t.Errorf("dials = %v, want none", dials.addrs)
			}
		})
	}
}

func TestBearerClientRejectsMixedDNSAndRebinding(t *testing.T) {
	t.Run("mixed public and private answer", func(t *testing.T) {
		lookup := func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{
				netip.MustParseAddr("203.0.113.7"),
				netip.MustParseAddr("10.9.9.9"),
			}, nil
		}
		dials := &stubDials{err: errors.New("must not dial")}
		client := newBearerClientWithSeams(lookup, dials.recordDial, nil, nil)
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://mixed.example.invalid/jwks", nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if _, err := client.Do(req); !errors.Is(err, errBearerDial) {
			t.Fatalf("mixed DNS error = %v, want errBearerDial", err)
		}
		if len(dials.addrs) != 0 {
			t.Errorf("dials = %v, want none", dials.addrs)
		}
	})

	t.Run("dns rebinding to metadata on second dial", func(t *testing.T) {
		var calls atomic.Int32
		lookup := func(context.Context, string) ([]netip.Addr, error) {
			if calls.Add(1) == 1 {
				return []netip.Addr{netip.MustParseAddr("203.0.113.7")}, nil
			}
			return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
		}
		dials := &stubDials{err: errors.New("stubbed dial")}
		client := newBearerClientWithSeams(lookup, dials.recordDial, nil, nil)

		req1, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://rebind.example.invalid/jwks", nil)
		if err != nil {
			t.Fatalf("new request 1: %v", err)
		}
		_, _ = client.Do(req1)
		if len(dials.addrs) != 1 || dials.addrs[0] != "203.0.113.7:443" {
			t.Fatalf("first dial = %v, want [203.0.113.7:443]", dials.addrs)
		}

		req2, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://rebind.example.invalid/jwks", nil)
		if err != nil {
			t.Fatalf("new request 2: %v", err)
		}
		if _, err := client.Do(req2); !errors.Is(err, errBearerDial) {
			t.Fatalf("rebound dial error = %v, want errBearerDial", err)
		}
		if len(dials.addrs) != 1 {
			t.Errorf("dials after rebind = %v, want no second dial", dials.addrs)
		}
	})
}

func TestBearerClientRedirectPolicy(t *testing.T) {
	inner := &stubTransport{}
	client := newBearerClientWithSeams(nil, nil, nil, inner)
	next, err := url.Parse("https://next.example.invalid/jwks")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	downgrade, err := url.Parse("http://next.example.invalid/jwks")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	withUser, err := url.Parse("https://u:p@next.example.invalid/jwks")
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	check := client.CheckRedirect
	if check == nil {
		t.Fatal("the bearer client has no redirect policy")
	}
	req := func(u *url.URL) *http.Request {
		r, err := http.NewRequest(http.MethodGet, u.String(), nil)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		return r
	}
	if err := check(req(downgrade), []*http.Request{req(next)}); !errors.Is(err, errBearerScheme) {
		t.Errorf("redirect to http error = %v, want errBearerScheme", err)
	}
	if err := check(req(withUser), []*http.Request{req(next)}); !errors.Is(err, errBearerScheme) {
		t.Errorf("redirect with userinfo error = %v, want errBearerScheme", err)
	}
	via := make([]*http.Request, maxBearerRedirects)
	for i := range via {
		via[i] = req(next)
	}
	if err := check(req(next), via); !errors.Is(err, errBearerRedir) {
		t.Errorf("redirect %d error = %v, want errBearerRedir", len(via)+1, err)
	}
	if got := inner.hits.Load(); got != 0 {
		t.Errorf("inner transport hits = %d, want 0", got)
	}
}

func TestBearerClientPositivePublicTLSControl(t *testing.T) {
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
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	client := newBearerClientWithSeams(lookup, dialToSrv, &tls.Config{
		RootCAs:    pool,
		ServerName: "public.example.com",
		MinVersion: tls.VersionTLS12,
	}, nil)
	if client.Timeout != bearerClientTimeout {
		t.Errorf("bearer client timeout = %v, want %v", client.Timeout, bearerClientTimeout)
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://public.example.com/.well-known/openid-configuration", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("public bearer fetch = %v, want passing 200", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("public bearer fetch status = %d, want 200", resp.StatusCode)
	}
	if len(dials.addrs) != 1 || dials.addrs[0] != "203.0.113.7:443" {
		t.Errorf("dials = %v, want [203.0.113.7:443]", dials.addrs)
	}
	if got := srv.hits.Load(); got != 1 {
		t.Errorf("server hits = %d, want 1", got)
	}
	if got, _ := srv.sni.Load().(string); got != "public.example.com" {
		t.Errorf("TLS ServerName = %q, want public.example.com", got)
	}
}

func TestBearerClientRedirectToPrivateDenied(t *testing.T) {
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
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	client := newBearerClientWithSeams(lookup, dialToSrv, &tls.Config{
		RootCAs:    pool,
		ServerName: "first.example.com",
		MinVersion: tls.VersionTLS12,
	}, nil)
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://first.example.com/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := client.Do(req); !errors.Is(err, errBearerDial) {
		t.Fatalf("redirect to link-local error = %v, want errBearerDial", err)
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

func TestNewBearerClientIsGuardedAndDistinct(t *testing.T) {
	bearer := NewBearerClient()
	probe := NewProbeClient()
	login := NewLoginClient()
	if bearer == probe || bearer == login {
		t.Fatal("NewBearerClient returned a shared probe or login client instance")
	}
	if bearer.Timeout != 10*time.Second {
		t.Errorf("bearer timeout = %v, want 10s", bearer.Timeout)
	}
	if bearer.CheckRedirect == nil {
		t.Fatal("the bearer client has no redirect policy")
	}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "https://169.254.169.254/latest/meta-data/", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if _, err := bearer.Do(req); !errors.Is(err, errBearerDial) {
		t.Errorf("link-local refusal = %v, want errBearerDial", err)
	}
}
