// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package engine

import (
	"testing"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	qcanswer "github.com/eshu-hq/eshu-api/internal/query/querycontract/answer"
)

func TestSelectPrimaryPacketIndex(t *testing.T) {
	t.Parallel()

	supported := func(tool, summary string, class querycontract.AnswerTruthClass) qcanswer.AnswerPacket {
		return qcanswer.AnswerPacket{PrimaryTool: tool, Summary: summary, Supported: true, TruthClass: class}
	}

	t.Run("relevance beats first-supported dispatch order", func(t *testing.T) {
		t.Parallel()
		packets := []qcanswer.AnswerPacket{
			supported("get_index_status", "Eshu is indexing 42 repositories", querycontract.AnswerTruthDeterministic),
			supported("get_service_story", "payments service — 3 deployments across prod and staging", querycontract.AnswerTruthDeterministic),
		}
		idx, reason := selectPrimaryPacketIndex("overview of the payments service", packets)
		if idx != 1 {
			t.Fatalf("selected index = %d, want 1 (the relevant payments packet)", idx)
		}
		if reason != "relevance" {
			t.Errorf("reason = %q, want relevance", reason)
		}
	})

	t.Run("supported outranks unsupported continuation", func(t *testing.T) {
		t.Parallel()
		packets := []qcanswer.AnswerPacket{
			{PrimaryTool: "get_service_story", Partial: true}, // continuation, unsupported
			supported("get_repository_summary", "repo summary payments", querycontract.AnswerTruthDerived),
		}
		idx, _ := selectPrimaryPacketIndex("payments", packets)
		if idx != 1 {
			t.Fatalf("selected index = %d, want the supported packet 1", idx)
		}
	})

	t.Run("truth strength breaks a relevance tie", func(t *testing.T) {
		t.Parallel()
		packets := []qcanswer.AnswerPacket{
			supported("a", "payments service overview", querycontract.AnswerTruthFallback),
			supported("b", "payments service overview", querycontract.AnswerTruthDeterministic),
		}
		idx, _ := selectPrimaryPacketIndex("payments service", packets)
		if idx != 1 {
			t.Fatalf("selected index = %d, want the deterministic packet 1", idx)
		}
	})

	t.Run("stable first on a full tie", func(t *testing.T) {
		t.Parallel()
		packets := []qcanswer.AnswerPacket{
			supported("a", "same summary", querycontract.AnswerTruthDeterministic),
			supported("b", "same summary", querycontract.AnswerTruthDeterministic),
		}
		idx, reason := selectPrimaryPacketIndex("unrelated", packets)
		if idx != 0 {
			t.Fatalf("selected index = %d, want 0 (stable, dispatch order)", idx)
		}
		if reason != "first_supported" {
			t.Errorf("reason = %q, want first_supported", reason)
		}
	})

	t.Run("single packet", func(t *testing.T) {
		t.Parallel()
		idx, reason := selectPrimaryPacketIndex("q", []qcanswer.AnswerPacket{supported("a", "x", querycontract.AnswerTruthDerived)})
		if idx != 0 || reason != "only_packet" {
			t.Fatalf("idx=%d reason=%q, want 0/only_packet", idx, reason)
		}
	})

	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		if idx, _ := selectPrimaryPacketIndex("q", nil); idx != -1 {
			t.Fatalf("empty packets index = %d, want -1", idx)
		}
	})
}

func TestSelectedPacketSummaryHonoursExplicitIndex(t *testing.T) {
	t.Parallel()

	one := 1
	ans := &Answer{
		Question: "payments overview",
		Packets: []qcanswer.AnswerPacket{
			{PrimaryTool: "get_index_status", Summary: "generic", Supported: true, TruthClass: querycontract.AnswerTruthDeterministic},
			{PrimaryTool: "get_service_story", Summary: "payments service story", Supported: true, TruthClass: querycontract.AnswerTruthDeterministic},
		},
		PrimaryPacketIndex: &one,
	}
	if got := selectedPacketSummary(ans); got != "payments service story" {
		t.Fatalf("selectedPacketSummary = %q, want the explicitly indexed packet summary", got)
	}
}
