// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package impact

import (
	"sort"
	"strconv"
	"strings"
)

const (
	cvssBucketCritical = "critical"
	cvssBucketHigh     = "high"
	cvssBucketMedium   = "medium"
	cvssBucketLow      = "low"
	cvssBucketNone     = "none"
)

type cvssBucketThreshold struct {
	min       float64
	exclusive bool
	bucket    string
}

var cvssBucketThresholds = []cvssBucketThreshold{
	{min: 9.0, bucket: cvssBucketCritical},
	{min: 7.0, bucket: cvssBucketHigh},
	{min: 4.0, bucket: cvssBucketMedium},
	{min: 0.0, exclusive: true, bucket: cvssBucketLow},
}

var cvssLabelBuckets = map[string]string{
	"critical":  cvssBucketCritical,
	"high":      cvssBucketHigh,
	"important": cvssBucketHigh,
	"medium":    cvssBucketMedium,
	"moderate":  cvssBucketMedium,
	"low":       cvssBucketLow,
}

type cvssLabelArm struct {
	label  string
	bucket string
}

// cvssBucketSQL returns the SQL CASE expression that computes the severity
// bucket of one finding payload, mirroring reducer/supplychain/core/cvss.BucketSQL.
func cvssBucketSQL(payload string) string {
	score := "COALESCE(NULLIF(" + payload + "->>'cvss_score', '')::numeric, 0)"
	label := "lower(btrim(" + payload + " #>> '{provenance,selected_severity_label}'))"

	var sql strings.Builder
	sql.WriteString("CASE\n")
	for _, row := range cvssBucketThresholds {
		op := ">="
		if row.exclusive {
			op = ">"
		}
		sql.WriteString("    WHEN " + score + " " + op + " " + strconv.FormatFloat(row.min, 'f', 1, 64) + " THEN '" + row.bucket + "'\n")
	}
	sql.WriteString("    ELSE CASE " + label + "\n")
	for _, arm := range cvssLabelArms() {
		sql.WriteString("        WHEN '" + arm.label + "' THEN '" + arm.bucket + "'\n")
	}
	sql.WriteString("        ELSE '" + cvssBucketNone + "'\n    END\n  END")
	return sql.String()
}

func cvssLabelArms() []cvssLabelArm {
	byBucket := make(map[string][]string, len(cvssLabelBuckets))
	for label, bucket := range cvssLabelBuckets {
		byBucket[bucket] = append(byBucket[bucket], label)
	}
	var arms []cvssLabelArm
	for _, bucket := range []string{cvssBucketCritical, cvssBucketHigh, cvssBucketMedium, cvssBucketLow} {
		labels := byBucket[bucket]
		sort.Strings(labels)
		for _, label := range labels {
			arms = append(arms, cvssLabelArm{label: label, bucket: bucket})
		}
	}
	return arms
}
