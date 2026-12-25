// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package query

import (
	"context"
)

func (s *stubCloudInventory) CurrentAuthorizedCloudResourceUIDs(
	_ context.Context, candidateUIDs []string, allScopes bool, _ []string, _ []string,
) ([]string, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.gotCandidates = append([]string(nil), candidateUIDs...)
	s.gotAllScopes = allScopes
	var out []string
	for _, uid := range candidateUIDs {
		if _, ok := s.currentAuthorized[uid]; ok {
			out = append(out, uid)
		}
	}
	return out, nil
}

func (s *stubCloudInventory) CurrentAuthorizedCloudResourcesByDigest(
	_ context.Context, digests []string, allScopes bool, _ []string, _ []string,
) ([]CloudResourceRuntimeDigestMatch, error) {
	if s.err != nil {
		return nil, s.err
	}
	s.gotDigests = append([]string(nil), digests...)
	s.gotAllScopes = allScopes
	var out []CloudResourceRuntimeDigestMatch
	for _, digest := range digests {
		for _, row := range s.rowsByDigest[digest] {
			uid := StringVal(row, "uid")
			s.gotCandidates = append(s.gotCandidates, uid)
			if _, ok := s.currentAuthorized[uid]; !ok {
				continue
			}
			out = append(out, CloudResourceRuntimeDigestMatch{
				UID:    uid,
				Digest: StringVal(row, "digest"),
				ARN:    StringVal(row, "arn"),
			})
		}
	}
	return out, nil
}

func cloudResourceGraphRow(uid, digest, arn string) map[string]any {
	return map[string]any{"uid": uid, "digest": digest, "arn": arn}
}

// The graph double for the parity tests above is testutil's shared
// FakeKubernetesRuntimeGraph. The workload-inventory twin below stays local:
// its signatures name hub family types testutil cannot import. The hub
// copy in kubernetes_runtime_probe_test.go is
// authoritative; keep both behavior-identical.

type stubKubernetesWorkloadInventory struct {
	rows         []KubernetesRuntimeWorkloadMatch
	err          error
	candidates   []KubernetesRuntimeCandidate
	allScopes    bool
	repositories []string
	scopes       []string
}

func (s *stubKubernetesWorkloadInventory) CurrentAuthorizedKubernetesRuntimeWorkloads(
	_ context.Context,
	candidates []KubernetesRuntimeCandidate,
	allScopes bool,
	repositories []string,
	scopes []string,
) ([]KubernetesRuntimeWorkloadMatch, error) {
	s.candidates = append([]KubernetesRuntimeCandidate(nil), candidates...)
	s.allScopes = allScopes
	s.repositories = append([]string(nil), repositories...)
	s.scopes = append([]string(nil), scopes...)
	return append([]KubernetesRuntimeWorkloadMatch(nil), s.rows...), s.err
}
