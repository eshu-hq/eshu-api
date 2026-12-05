// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// histRow is one ordered histogram row for exposition.
type histRow struct {
	labels string
	hist   histSnapshot
}

// sortedKeys orders one map level for deterministic exposition.
func sortedKeys[V any](rows map[string]V) []string {
	names := make([]string, 0, len(rows))
	for name := range rows {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// render exposes the registry in Prometheus text exposition format
// (0.0.4): one HELP/TYPE pair per instrument, sorted family rows, and
// cumulative histogram buckets with the implicit +Inf bucket. Label
// values come from closed vocabularies only, so no escaping is needed.
func (t *Telemetry) render() string {
	snap := t.snapshot()
	var out strings.Builder

	writeCounter := func(name, help string, rows []string) {
		out.WriteString("# HELP " + name + " " + help + "\n")
		out.WriteString("# TYPE " + name + " counter\n")
		for _, row := range rows {
			out.WriteString(row + "\n")
		}
	}
	// writeHistogram renders one histogram instrument from ordered
	// (labels, snapshot) rows.
	writeHistogram := func(name, help string, rows []histRow) {
		out.WriteString("# HELP " + name + " " + help + "\n")
		out.WriteString("# TYPE " + name + " histogram\n")
		for _, row := range rows {
			for i, bound := range durationBuckets {
				out.WriteString(name + `_bucket{` + row.labels + `,le="` +
					strconv.FormatFloat(bound, 'g', -1, 64) + `"} ` +
					strconv.FormatUint(row.hist.buckets[i], 10) + "\n")
			}
			out.WriteString(name + `_bucket{` + row.labels + `,le="+Inf"} ` +
				strconv.FormatUint(row.hist.count, 10) + "\n")
			out.WriteString(name + `_sum{` + row.labels + `} ` +
				strconv.FormatFloat(row.hist.sum, 'f', -1, 64) + "\n")
			out.WriteString(name + `_count{` + row.labels + `} ` +
				strconv.FormatUint(row.hist.count, 10) + "\n")
		}
	}

	var requestRows []string
	for _, family := range sortedKeys(snap.requests) {
		classes := make([]string, 0, len(snap.requests[family]))
		for class := range snap.requests[family] {
			classes = append(classes, class)
		}
		sort.Strings(classes)
		for _, class := range classes {
			requestRows = append(requestRows, fmt.Sprintf(
				`eshu_api_requests_total{family="%s",class="%s"} %d`,
				family, class, snap.requests[family][class]))
		}
	}
	writeCounter("eshu_api_requests_total",
		"Authenticated dispatch requests by route family and status class.", requestRows)

	var durationRows []histRow
	for _, family := range sortedKeys(snap.durations) {
		if hist, ok := snap.durations[family]; ok {
			durationRows = append(durationRows, histRow{labels: `family="` + family + `"`, hist: hist})
		}
	}
	// Families are already ordered: families() sorts.
	writeHistogram("eshu_api_request_duration_seconds",
		"End-to-end dispatch request latency in seconds by route family.", durationRows)

	var dispatchRows []string
	for _, family := range sortedKeys(snap.dispatches) {
		lanes := make([]string, 0, len(snap.dispatches[family]))
		for via := range snap.dispatches[family] {
			lanes = append(lanes, via)
		}
		sort.Strings(lanes)
		for _, via := range lanes {
			outcomes := make([]string, 0, len(snap.dispatches[family][via]))
			for outcome := range snap.dispatches[family][via] {
				outcomes = append(outcomes, outcome)
			}
			sort.Strings(outcomes)
			for _, outcome := range outcomes {
				dispatchRows = append(dispatchRows, fmt.Sprintf(
					`eshu_api_dispatch_total{family="%s",via="%s",outcome="%s"} %d`,
					family, via, outcome, snap.dispatches[family][via][outcome]))
			}
		}
	}
	writeCounter("eshu_api_dispatch_total",
		"Dispatch steps by route family, lane (native vs relay), and outcome.", dispatchRows)

	var latencyRows []histRow
	for _, family := range sortedKeys(snap.coreLatencies) {
		lanes := make([]string, 0, len(snap.coreLatencies[family]))
		for via := range snap.coreLatencies[family] {
			lanes = append(lanes, via)
		}
		sort.Strings(lanes)
		for _, via := range lanes {
			latencyRows = append(latencyRows, histRow{
				labels: `family="` + family + `",via="` + via + `"`,
				hist:   snap.coreLatencies[family][via],
			})
		}
	}
	writeHistogram("eshu_api_core_latency_seconds",
		"Core-side latency in seconds by route family and lane.", latencyRows)

	var authorizerRows []string
	for _, family := range sortedKeys(snap.authorizer) {
		decisions := []string{decisionAllow, decisionDeny}
		for _, decision := range decisions {
			if count, ok := snap.authorizer[family][decision]; ok {
				authorizerRows = append(authorizerRows, fmt.Sprintf(
					`eshu_api_authorizer_total{family="%s",decision="%s"} %d`,
					family, decision, count))
			}
		}
	}
	writeCounter("eshu_api_authorizer_total",
		"Family authorizer judgments by route family and decision.", authorizerRows)

	var resolverRows []string
	for _, outcome := range []string{"allow", "relay", "deny"} {
		if count, ok := snap.resolver[outcome]; ok {
			resolverRows = append(resolverRows, fmt.Sprintf(
				`eshu_api_resolver_total{outcome="%s"} %d`,
				outcome, count))
		}
	}
	writeCounter("eshu_api_resolver_total",
		"Unified credential resolutions by outcome class. No credential-class label: denials stay non-disclosing.", resolverRows)

	var readinessRows []string
	for _, result := range sortedKeys(snap.readiness) {
		reasons := make([]string, 0, len(snap.readiness[result]))
		for reason := range snap.readiness[result] {
			reasons = append(reasons, reason)
		}
		sort.Strings(reasons)
		for _, reason := range reasons {
			readinessRows = append(readinessRows, fmt.Sprintf(
				`eshu_api_readiness_total{result="%s",reason="%s"} %d`,
				result, reason, snap.readiness[result][reason]))
		}
	}
	writeCounter("eshu_api_readiness_total",
		"Readiness probe verdicts by result and closed failure reason.", readinessRows)

	var deltaUnionRows []string
	for _, result := range deltaUnionResults {
		if count, ok := snap.deltaUnionChecks[result]; ok {
			deltaUnionRows = append(deltaUnionRows, fmt.Sprintf(
				`eshu_api_delta_union_checks_total{result="%s"} %d`, result, count))
		}
	}
	writeCounter("eshu_api_delta_union_checks_total",
		"Delta-union completeness checks served locally, by closed result.", deltaUnionRows)

	writeCounter("eshu_api_admin_mutation_lane_total",
		"Admin mutation requests answered by a flag-on local lane, by operation and closed result.", snap.adminMutationRows())
	var terminalFailureRows []string
	for _, operation := range terminalFailureReadOperations {
		for _, result := range terminalFailureReadResults {
			if count, ok := snap.terminalFailureReads[operation][result]; ok {
				terminalFailureRows = append(terminalFailureRows, fmt.Sprintf(
					`eshu_api_terminal_failure_reads_total{operation="%s",result="%s"} %d`, operation, result, count))
			}
		}
	}
	writeCounter("eshu_api_terminal_failure_reads_total",
		"Flag-gated terminal-failure reads served locally, by closed operation and result.", terminalFailureRows)

	writeCounter("eshu_api_content_library_panics_total",
		"Content compute library panics the local lane contained, by route.", snap.contentPanicRows())

	writeCounter("eshu_api_library_panics_total",
		"Storeless local compute library panics the local lane contained, by route.", snap.libraryPanicRows())

	writeCounter("eshu_api_audit_drops_total",
		"Swallowed audit-append failures observed through the Leaf A drop-observer hook.",
		[]string{"eshu_api_audit_drops_total " + strconv.FormatUint(snap.auditDrops, 10)})
	writeCounter("eshu_api_audit_dropped_events_total",
		"Audit events lost to swallowed audit-append failures.",
		[]string{"eshu_api_audit_dropped_events_total " + strconv.FormatUint(snap.auditDroppedEvents, 10)})

	return out.String()
}

// metrics answers GET /metrics with the registry in Prometheus text
// exposition format. It is public like the probes: it carries only
// closed-vocabulary counters, never credentials, paths, or bodies. A
// configured appender (WithMetricsAppender) writes its families after
// the hand-rolled ones, in the same text format.
func (s *Server) metrics(w http.ResponseWriter, _ *http.Request) {
	body := ""
	if s.telemetry != nil {
		body = s.telemetry.render()
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(body))
	if s.metricsAppender != nil {
		s.metricsAppender(w)
	}
}
