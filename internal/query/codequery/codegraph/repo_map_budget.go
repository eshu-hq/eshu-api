// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/runtimecontract/querycontract/fields"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// fitRepoMapToBudget deterministically drops lowest-ranked hubs and clusters
// until the full wire-encoded wirecontract.ResponseEnvelope fits strictly
// within maxBytes, converging byte_size and estimated_tokens to the exact
// httpwire.WriteJSON byte length (SetEscapeHTML(false) + trailing newline).
func fitRepoMapToBudget(
	data *sdkcg.RepoMapData,
	truth *querycontract.TruthEnvelope,
	maxBytes int,
	fieldSet fields.Set,
) (bool, any, error) {
	origHubs := len(data.Hubs)
	origClusters := len(data.Clusters)
	origLangs := len(data.Languages)
	baseOmissions := append([]querycontract.TruthOmission(nil), truth.Omissions...)
	trimmed := false
	metadataTrimmed := false

	updateOmissions := func() {
		truth.Truncated = true
		truth.Level = querycontract.TruthLevelPartial
		omissions := make([]querycontract.TruthOmission, 0, len(baseOmissions)+3)
		omissions = append(omissions, baseOmissions...)
		if len(data.Hubs) < origHubs {
			omissions = append(omissions, querycontract.TruthOmission{
				Section: "hubs",
				Detail:  omissionDetailByteBudget,
				Total:   origHubs,
			})
		}
		if len(data.Clusters) < origClusters {
			omissions = append(omissions, querycontract.TruthOmission{
				Section: "clusters",
				Detail:  omissionDetailByteBudget,
				Total:   origClusters,
			})
		}
		if metadataTrimmed {
			omissions = append(omissions, querycontract.TruthOmission{
				Section: "metadata",
				Detail:  omissionDetailByteBudget,
				Total:   origLangs,
			})
		}
		truth.Omissions = omissions
	}

	for {
		size, projected, err := convergeEnvelopeSize(data, truth, fieldSet)
		if err != nil {
			return false, nil, err
		}
		if size <= maxBytes {
			return trimmed, projected, nil
		}
		trimmed = true
		switch {
		case len(data.Clusters) > 0 && len(data.Clusters) >= len(data.Hubs):
			data.Clusters = data.Clusters[:len(data.Clusters)-1]
			updateOmissions()
		case len(data.Hubs) > 0:
			data.Hubs = data.Hubs[:len(data.Hubs)-1]
			updateOmissions()
		case len(data.Languages) > 0 || data.WorktreeRoot != "":
			data.Languages = nil
			data.WorktreeRoot = ""
			metadataTrimmed = true
			updateOmissions()
		case truth.Reason != "":
			truth.Reason = ""
			metadataTrimmed = true
			updateOmissions()
		case truth.Freshness.ObservedAt != "":
			truth.Freshness.ObservedAt = ""
			metadataTrimmed = true
			updateOmissions()
		case truth.Freshness.Detail != "":
			truth.Freshness.Detail = ""
			metadataTrimmed = true
			updateOmissions()
		case len(truth.Omissions) > 1:
			truth.Omissions = truth.Omissions[:len(truth.Omissions)-1]
		case len(truth.Omissions) == 1:
			truth.Omissions = nil
		default:
			return true, projected, fmt.Errorf("codegraph: minimal repo_map envelope (%d bytes) exceeds max_bytes (%d)", size, maxBytes)
		}
	}
}

func convergeEnvelopeSize(
	data *sdkcg.RepoMapData,
	truth *querycontract.TruthEnvelope,
	fieldSet fields.Set,
) (int, any, error) {
	if data.ByteSize < 1 {
		data.ByteSize = 1
		data.EstimatedTokens = 0
	}
	wireTruth := toWireTruthEnvelope(truth)
	if fieldSet.Empty() {
		var size int
		for i := 0; i < 4; i++ {
			env := wirecontract.ResponseEnvelope{
				Data:  *data,
				Truth: wireTruth,
			}
			rawLen, err := encodeWireJSONLen(env)
			if err != nil {
				return 0, nil, fmt.Errorf("codegraph: marshal repo_map envelope: %w", err)
			}
			size = rawLen
			if data.ByteSize == size && data.EstimatedTokens == size/4 {
				return size, nil, nil
			}
			data.ByteSize = size
			data.EstimatedTokens = size / 4
		}
		return size, nil, nil
	}

	projected, err := projectPayload(fieldSet, *data)
	if err != nil {
		return 0, nil, err
	}
	projMap, isMap := projected.(map[string]any)
	if !isMap {
		rawLen, err := encodeWireJSONLen(wirecontract.ResponseEnvelope{Data: projected, Truth: wireTruth})
		if err != nil {
			return 0, nil, fmt.Errorf("codegraph: marshal projected repo_map envelope: %w", err)
		}
		data.ByteSize = rawLen
		data.EstimatedTokens = rawLen / 4
		return rawLen, projected, nil
	}

	_, hasByteSize := projMap["byte_size"]
	_, hasEstTokens := projMap["estimated_tokens"]
	var size int
	for i := 0; i < 4; i++ {
		if hasByteSize {
			projMap["byte_size"] = data.ByteSize
		}
		if hasEstTokens {
			projMap["estimated_tokens"] = data.EstimatedTokens
		}
		rawLen, err := encodeWireJSONLen(wirecontract.ResponseEnvelope{
			Data:  projMap,
			Truth: wireTruth,
		})
		if err != nil {
			return 0, nil, fmt.Errorf("codegraph: marshal projected repo_map envelope: %w", err)
		}
		size = rawLen
		if data.ByteSize == size && data.EstimatedTokens == size/4 {
			return size, projMap, nil
		}
		data.ByteSize = size
		data.EstimatedTokens = size / 4
	}
	if hasByteSize {
		projMap["byte_size"] = size
	}
	if hasEstTokens {
		projMap["estimated_tokens"] = size / 4
	}
	return size, projMap, nil
}

// encodeWireJSONLen measures the exact byte length produced by
// github.com/eshu-hq/eshu-sdk/wirecontract/httpwire.WriteJSON
// (json.NewEncoder with SetEscapeHTML(false) plus trailing newline).
func encodeWireJSONLen(v any) (int, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return 0, err
	}
	return buf.Len(), nil
}

func projectPayload(set fields.Set, data any) (any, error) {
	if set.Empty() {
		return data, nil
	}
	encoded, err := json.Marshal(data)
	if err != nil {
		return nil, fmt.Errorf("codegraph: marshal for field projection: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(encoded))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return nil, fmt.Errorf("codegraph: decode for field projection: %w", err)
	}
	return set.Project(decoded), nil
}
