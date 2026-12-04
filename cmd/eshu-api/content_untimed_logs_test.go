// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"strings"
	"testing"
	"time"
)

// TestContentUntimedLogsStripsOnlyTheRecordTimestamp pins the leak
// scan's timestamp strip over real slog JSON output: the record's
// leading time field is blanked, and a user attribute that is also
// named "time" keeps its value, so a leak in it stays visible.
func TestContentUntimedLogsStripsOnlyTheRecordTimestamp(t *testing.T) {
	t.Parallel()

	log, buf := jsonBootLog()
	// The record dates bracket the writes, so a run across midnight
	// still finds the stamp it wrote.
	dates := []string{`"time":"` + time.Now().Format("2006-01-02")}
	log.Info("first", "time", "repo-alpha")
	log.Error("second", "route", "/api/v0/content/files/lines", "time", "notes/long.txt")
	dates = append(dates, `"time":"`+time.Now().Format("2006-01-02"))
	raw := buf.String()
	if !strings.Contains(raw, dates[0]) && !strings.Contains(raw, dates[1]) {
		t.Fatalf("raw logs carry no record timestamp dated %v:\n%s", dates, raw)
	}
	untimed := contentUntimedLogs(raw)
	for _, date := range dates {
		if strings.Contains(untimed, date) {
			t.Fatalf("a record timestamp survived the strip:\n%s", untimed)
		}
	}
	for _, leaked := range []string{"repo-alpha", "notes/long.txt"} {
		if !strings.Contains(untimed, leaked) {
			t.Errorf("the strip hid the user attribute value %q:\n%s", leaked, untimed)
		}
	}
	if n := strings.Count(untimed, `{"time":"",`); n != 2 {
		t.Fatalf("blanked record timestamps = %d, want one per line (2):\n%s", n, untimed)
	}
}
