// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Auth-G7a metadata_url-only no-egress pin (eshu-hq/eshu-api#606 3a). A
// DB-backed SAML provider whose active revision carries only a
// metadata_url (no inline metadata_xml) must fail provider-load the same
// on both sides: login, metadata and the ACS answer the fixed 500, and
// the metadata_url is never fetched — the login runtime resolves
// synchronously with no fetch step (only the G6d probe fetches, core
// samlauth.TestConnection). The counting server tripwires a future
// library bump that adds a fetch to the login path.

// g7aNoEgressProvider is the metadata_url-only DB provider both sides
// seed. It is in no SAML environment, so every route takes the DB
// fallback (the revision join) into ResolveSealedProviderConfig, which
// rejects the revision before opening the sealed secret.
const g7aNoEgressProvider = "pc-g7a-metadata-url"

// seedG7aMetadataURL adds the metadata_url-only provider: an active
// external_saml config in t-active whose active revision carries the
// SP endpoints and the metadata_url but no metadata_xml. The sealed
// secret stays the opaque placeholder (G6b-shaped): resolution fails
// before the keyring opens it.
func seedG7aMetadataURL(t *testing.T, db *sql.DB, metadataURL string) {
	t.Helper()
	past := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	configuration, err := json.Marshal(map[string]string{
		"entity_id":                  g7aIdPEntity,
		"service_provider_entity_id": g7aSPEntity,
		"service_provider_acs_url":   g7aACSURL,
		"metadata_url":               metadataURL,
	})
	if err != nil {
		t.Fatalf("marshal metadata_url-only configuration: %v", err)
	}
	mustExec(t, db, `INSERT INTO identity_provider_configs (provider_config_id, tenant_id, provider_kind, provider_key_hash, status,
active_revision_id, created_at, updated_at) VALUES ($1, 't-active', 'external_saml', $2, 'active', 'rev-noegress', $3, $3)`,
		g7aNoEgressProvider, g2Hash("key-"+g7aNoEgressProvider), past)
	mustExec(t, db, `INSERT INTO identity_provider_config_revisions (provider_config_id, revision_id, status, configuration_hash,
sealed_secret, configuration, created_at, activated_at, superseded_at) VALUES ($1, 'rev-noegress', 'active', $2,
'ESK1.seeded.placeholder', $3, $4, $4, NULL)`,
		g7aNoEgressProvider, g2Hash("config-rev-noegress"), string(configuration), past)
}

// TestFixture_AuthG7aMetadataURLNoEgress pins the no-egress leg: with a
// metadata_url-only DB provider pointed at a counting local HTTP server,
// login, metadata and the ACS fail provider-load with the fixed 500 on
// the dest and on the reference alike (differential-equal, never a 2xx
// or 3xx), the ACS appends one unavailable provider_lookup_error row on
// each side, and the server sees zero hits. A final fetch past the
// counter proves it fires.
func TestFixture_AuthG7aMetadataURLNoEgress(t *testing.T) {
	core, calls := failingCore(t)
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/samlmetadata+xml")
		_, _ = w.Write([]byte("<md:EntityDescriptor/>"))
	}))
	t.Cleanup(srv.Close)
	p := newG7aPair(t, core.URL)
	seedG7aMetadataURL(t, p.dest.owner, srv.URL+"/metadata")
	seedG7aMetadataURL(t, p.ref.owner, srv.URL+"/metadata")

	base := "/api/v0/auth/saml/providers/" + g7aNoEgressProvider
	cases := []g7aCase{
		{method: http.MethodGet, path: base + "/metadata"},
		{method: http.MethodGet, path: base + "/login"},
		{method: http.MethodPost, path: base + "/acs", form: acsForm("relay-g7a-noegress", "eA==")},
	}
	before := g7aState(t, p.dest.owner)
	for _, c := range cases {
		want := g7aDo(t, p.refH, p.ref.owner, c)
		got := g7aDo(t, p.destH, p.dest.owner, c)
		if d := diffG7a(got, want); d != "" {
			t.Errorf("no-egress %s %s: %s", c.method, c.path, d)
		}
		if got.status != http.StatusInternalServerError {
			t.Errorf("no-egress %s %s = %d, want the provider-load 500", c.method, c.path, got.status)
		}
		if len(got.audit) != len(want.audit) {
			t.Errorf("no-egress %s %s: dest appended %d audit rows, reference %d", c.method, c.path, len(got.audit), len(want.audit))
		}
		for _, row := range got.audit {
			if c.method != http.MethodPost || !strings.Contains(row, "|unavailable|provider_lookup_error|") {
				t.Errorf("no-egress %s %s audit row = %q, want one unavailable provider_lookup_error row on the ACS only", c.method, c.path, row)
			}
		}
	}
	if d := g5bStateDiff(g7aState(t, p.dest.owner), before); d != "" {
		t.Errorf("no-egress: the tables changed: %s", d)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("metadata_url fetched %d times, want 0", n)
	}
	if n := calls.Load(); n != 0 {
		t.Errorf("dest contacted core %d times, want 0", n)
	}
	if _, err := http.Get(srv.URL + "/metadata"); err != nil {
		t.Fatalf("positive control fetch: %v", err)
	}
	if n := hits.Load(); n != 1 {
		t.Fatalf("positive control: the counter reads %d, want 1", n)
	}
}
