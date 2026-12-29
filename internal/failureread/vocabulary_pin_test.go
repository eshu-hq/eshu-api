// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package failureread

import (
	"context"
	"crypto/sha256"
	"database/sql/driver"
	"encoding/hex"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	apilibadmin "github.com/eshu-hq/eshu-api/internal/adminapi"
)

// The pins below are the vocabulary and window the collector-failure reader
// applies against github.com/eshu-hq/eshu-sdk/runtimecontract v0.5.0
// (status/collector/terminal_failure_classes.go and scope/collector_kind.go).
// The v0.2.0 -> v0.5.0 bump changed only comments in
// terminal_failure_classes.go (reviewed: no class was added, removed, or
// renamed), so the vocabulary literals below are unchanged and only its
// digest was re-pinned.
// They replace the retired differential oracle (the satellite's own copy of
// the bounding rules): the tests drive Store over the local reader on the
// scripted driver and compare every answer to these literals, so an
// eshu-sdk/runtimecontract or reader change that alters a class, the
// operation bound, or the window fails here. A class added upstream is
// invisible to a behavioral probe, so TestPinnedCoreVocabularySource also
// pins the two eshu-sdk/runtimecontract source files that hold the
// vocabulary by digest. Re-pin all of it together, after review, when a
// bump changes any of it.
var (
	// pinnedEveryKind is every class any instance reports as it is: core's
	// common classes, then the classes the extension host writes.
	pinnedEveryKind = []string{
		"auth_denied", "not_found", "rate_limited", "terminal", "retryable",
		"attempt_budget_exhausted", "identity_mismatch", "collect_failure", "commit_failure",
		"expired_lease_budget_exhausted", "operator_retired_unclaimed", "run_age_bound_exceeded",
		"invalid_claim", "invalid_result", "launch_failure", "source_state_record", "status_record",
		"ghsa_window_no_progress", "ghsa_window_unarmed", "ghsa_window_held",
		"ghsa_covered_through_out_of_range", "ghsa_cache_replay",
		"nvd_baseline_window_writer_armed", "nvd_baseline_seed_rollback",
	}
	// pinnedRegistry is the class set the registry collectors share.
	pinnedRegistry = []string{
		"registry_auth_denied", "registry_not_found", "registry_rate_limited",
		"registry_retryable_failure", "registry_canceled", "registry_terminal_failure",
	}
	// pinnedKindClasses is, per first-party kind, the classes only that
	// kind reports.
	pinnedKindClasses = map[string][]string{
		"jira":                       {"permission_hidden", "deleted", "archived"},
		"aws":                        {"permission_denied", "unsupported_permission", "stale_fence"},
		"oci_registry":               pinnedRegistry,
		"sbom_attestation":           pinnedRegistry,
		"package_registry":           append(slices.Clone(pinnedRegistry), "registry_metadata_too_large"),
		"vulnerability_intelligence": {"non_retryable"},
		"scanner_worker": {
			"analyzer_failed", "cpu_limit_exceeded", "memory_limit_exceeded", "timeout",
			"input_limit_exceeded", "file_limit_exceeded", "fact_limit_exceeded",
			"target_unavailable", "unsupported_target", "source_unavailable", "commit_failed",
		},
		"terraform_state": {"waiting_on_git_generation"},
	}
	// pinnedFirstPartyKinds is every collector kind core ships, in core
	// order.
	pinnedFirstPartyKinds = []string{
		"git", "aws", "azure", "gcp", "terraform_state", "webhook", "documentation",
		"oci_registry", "package_registry", "vulnerability_intelligence", "sbom_attestation",
		"security_alert", "ci_cd_run", "pagerduty", "jira", "scanner_worker",
		"semantic_extraction", "kubernetes_live", "vault_live", "prometheus_mimir",
		"tempo", "grafana", "loki", "cloudflare",
	}
	// pinnedExtensionShape is the shape of a class an extension defines.
	pinnedExtensionShape = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,95}$`)
	// pinnedOperations maps a persisted operation to the bounded value:
	// a trimmed lowercase snake_case token of at most 48 bytes, else
	// unknown.
	pinnedOperations = map[string]string{
		"fetch_page":            "fetch_page",
		"":                      "unknown",
		"  list_org_alerts  ":   "list_org_alerts",
		"GET /issues":           "unknown",
		"https://x.example/a":   "unknown",
		"Fetch_Page":            "unknown",
		"a.b-c":                 "unknown",
		strings.Repeat("a", 48): strings.Repeat("a", 48),
		strings.Repeat("a", 49): "unknown",
	}
	// pinnedSources is the sha256 of each runtimecontract file that defines
	// the vocabulary, relative to the runtimecontract module root.
	pinnedSources = map[string]string{
		"status/collector/terminal_failure_classes.go": "ef362c741d11e6295e3e95548f3323cb27ab98ff8fd4e93c6e957b6afebf3a81",
		"scope/collector_kind.go":                      "86e1a4dcdc4fd400ed0f5f428d9003957431986a3584a028c4db28d4650149c8",
	}
)

// pinnedClassCount is how many distinct probe classes the pins yield: 50
// pinned classes plus nine off-vocabulary probes.
const pinnedClassCount = 59

// pinnedClass is the bounded class the pins expect for class on an
// instance of kind, extension hosted or not.
func pinnedClass(kind, class string, hosted bool) string {
	class = strings.TrimSpace(class)
	if slices.Contains(pinnedEveryKind, class) {
		return class
	}
	if slices.Contains(pinnedFirstPartyKinds, kind) {
		if slices.Contains(pinnedKindClasses[kind], class) {
			return class
		}
		if !hosted {
			return "unknown"
		}
	}
	if pinnedExtensionShape.MatchString(class) {
		return "extension_defined"
	}
	return "unknown"
}

// probeClasses is every pinned class plus off-vocabulary probes: empty,
// blank, padded, free text, extension shapes, and both sides of the
// 96-byte extension bound.
func probeClasses() []string {
	out := slices.Concat(pinnedEveryKind, pinnedRegistry)
	for _, classes := range pinnedKindClasses {
		out = append(out, classes...)
	}
	out = append(out, "", "   ", " auth_denied ", "HTTP 500 from https://x", "my.ext", "my-ext_1.v2", "Upper_Case",
		strings.Repeat("e", 96), strings.Repeat("e", 97))
	slices.Sort(out)
	return slices.Compact(out)
}

// vocabularyDB scripts one projected instance of kind, hosted or not, that
// holds one failure and one acknowledgement per class.
func vocabularyDB(kind string, hosted bool, classes []string) *fakeDB {
	return &fakeDB{answer: func(query string, _ []driver.NamedValue) fakeAnswer {
		switch statementOf(query) {
		case stmtPrimary:
			return primaryAnswer(false)
		case stmtInstance:
			return fakeAnswer{cols: instanceCols, rows: [][]driver.Value{{true, nil, hosted, int64(time.Hour), true}}}
		case stmtList:
			rows := make([][]driver.Value, len(classes))
			for i, class := range classes {
				rows[i] = []driver.Value{fmt.Sprintf("s%04d", i), class, "fetch_page", failedAt, "w", false, nil}
			}
			return fakeAnswer{cols: listCols, rows: rows}
		case stmtAcks:
			rows := make([][]driver.Value, len(classes))
			for i, class := range classes {
				rows[i] = []driver.Value{kind, "inst", fmt.Sprintf("s%04d", i), class, failedAt, "w", "r", "shared_token", "", ackedAt}
			}
			return fakeAnswer{cols: acksCols, rows: rows}
		case stmtAckInstances:
			return fakeAnswer{cols: ackInstancesCols, rows: [][]driver.Value{{"inst", kind, hosted, true}}}
		}
		return fakeAnswer{err: fmt.Errorf("unexpected statement %.40q", query)}
	}}
}

// TestPinnedCoreVocabulary drives both reads over core's reader for every
// first-party kind and one extension kind, hosted and not, and compares
// each bounded class to the pins.
func TestPinnedCoreVocabulary(t *testing.T) {
	classes := probeClasses()
	if len(classes) != pinnedClassCount {
		t.Fatalf("the pins yield %d probe classes, want %d", len(classes), pinnedClassCount)
	}
	kinds := append(slices.Clone(pinnedFirstPartyKinds), "custom_extension_kind")
	checked := 0
	for _, kind := range kinds {
		for _, hosted := range []bool{false, true} {
			s := newReaderStore(t, vocabularyDB(kind, hosted, classes))
			page, err := s.ListTerminalFailures(context.Background(),
				apilibadmin.TerminalFailureListFilter{CollectorKind: kind, InstanceID: "inst", Limit: len(classes)})
			if err != nil || len(page.Items) != len(classes) {
				t.Fatalf("%s hosted=%v: %d items, %v", kind, hosted, len(page.Items), err)
			}
			for i, item := range page.Items {
				if want := pinnedClass(kind, classes[i], hosted); item.FailureClass != want {
					t.Errorf("%s hosted=%v class %q = %q, pinned %q", kind, hosted, classes[i], item.FailureClass, want)
				}
				checked++
			}
			records, err := s.ListTerminalFailureAcks(context.Background(),
				apilibadmin.TerminalFailureAckListFilter{Limit: len(classes)})
			if err != nil || len(records) != len(classes) {
				t.Fatalf("%s hosted=%v: %d records, %v", kind, hosted, len(records), err)
			}
			for i, record := range records {
				if want := pinnedClass(kind, classes[i], hosted); record.FailureClass != want {
					t.Errorf("%s hosted=%v ack class %q = %q, pinned %q", kind, hosted, classes[i], record.FailureClass, want)
				}
				checked++
			}
		}
	}
	if want := len(kinds) * 2 * 2 * len(classes); checked != want {
		t.Fatalf("checked %d values, want %d", checked, want)
	}
	t.Logf("checked %d values over %d kinds and %d classes", checked, len(kinds), len(classes))
}

// TestPinnedCoreOperations compares the bounded operation of each pinned
// input to its pin.
func TestPinnedCoreOperations(t *testing.T) {
	ops := make([]string, 0, len(pinnedOperations))
	for op := range pinnedOperations {
		ops = append(ops, op)
	}
	slices.Sort(ops)
	f := &fakeDB{answer: func(query string, _ []driver.NamedValue) fakeAnswer {
		switch statementOf(query) {
		case stmtPrimary:
			return primaryAnswer(false)
		case stmtInstance:
			return currentInstance(true)
		case stmtList:
			rows := make([][]driver.Value, len(ops))
			for i, op := range ops {
				rows[i] = []driver.Value{fmt.Sprintf("s%04d", i), "deleted", op, failedAt, "w", false, nil}
			}
			return fakeAnswer{cols: listCols, rows: rows}
		}
		return fakeAnswer{err: fmt.Errorf("unexpected statement %.40q", query)}
	}}
	page, err := newReaderStore(t, f).ListTerminalFailures(context.Background(),
		apilibadmin.TerminalFailureListFilter{CollectorKind: "jira", InstanceID: "inst", Limit: len(ops)})
	if err != nil || len(page.Items) != len(ops) {
		t.Fatalf("%d items, %v", len(page.Items), err)
	}
	for i, item := range page.Items {
		if want := pinnedOperations[ops[i]]; item.FailureOperation != want {
			t.Errorf("operation %q = %q, pinned %q", ops[i], item.FailureOperation, want)
		}
	}
}

// TestPinnedCoreWindow reads the cutoff core binds on its list statement
// and checks it is now minus GREATEST(3 x scan interval, 30 minutes),
// saturating on overflow. The bracket absorbs the reader's clock read.
func TestPinnedCoreWindow(t *testing.T) {
	for name, tc := range map[string]struct {
		interval any
		window   time.Duration
	}{
		"null interval floors at 30m": {nil, 30 * time.Minute},
		"zero interval floors at 30m": {int64(0), 30 * time.Minute},
		"5m floors at 30m":            {int64(5 * time.Minute), 30 * time.Minute},
		"10m is the floor edge":       {int64(10 * time.Minute), 30 * time.Minute},
		"15m is three cycles":         {int64(15 * time.Minute), 45 * time.Minute},
		"1h is three cycles":          {int64(time.Hour), 3 * time.Hour},
		"overflow saturates":          {int64(math.MaxInt64/3 + 1), time.Duration(math.MaxInt64)},
	} {
		t.Run(name, func(t *testing.T) {
			var cutoff time.Time
			bound := false
			f := &fakeDB{answer: func(query string, args []driver.NamedValue) fakeAnswer {
				switch statementOf(query) {
				case stmtPrimary:
					return primaryAnswer(false)
				case stmtInstance:
					return fakeAnswer{cols: instanceCols, rows: [][]driver.Value{{true, nil, false, tc.interval, true}}}
				case stmtList:
					if len(args) > 2 {
						cutoff, bound = args[2].Value.(time.Time)
					}
				}
				return fakeAnswer{cols: listCols}
			}}
			before := time.Now().UTC()
			_, err := newReaderStore(t, f).ListTerminalFailures(context.Background(), failuresFilter())
			after := time.Now().UTC()
			if err != nil {
				t.Fatal(err)
			}
			if !bound {
				t.Fatal("core's list statement bound no time.Time cutoff at $3")
			}
			if cutoff.Before(before.Add(-tc.window)) || cutoff.After(after.Add(-tc.window)) {
				t.Fatalf("cutoff %s is not now - %s (between %s and %s)", cutoff, tc.window, before.Add(-tc.window), after.Add(-tc.window))
			}
		})
	}
}

// TestPinnedCoreVocabularySource pins, by sha256, the runtimecontract files
// that hold the class vocabulary and the collector kinds at the linked SDK
// module. Any edit to either, a comment included, needs a reviewed re-pin
// of this file.
func TestPinnedCoreVocabularySource(t *testing.T) {
	out, err := exec.Command("go", "list", "-m", "-f", "{{.Dir}} {{.Version}}", "github.com/eshu-hq/eshu-sdk/runtimecontract").Output()
	if err != nil {
		t.Fatalf("locate the linked runtimecontract module: %v", err)
	}
	dir, version, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	for rel, want := range pinnedSources {
		src, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		sum := sha256.Sum256(src)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s at %s = %s, pinned %s", rel, version, got, want)
		}
	}
}
