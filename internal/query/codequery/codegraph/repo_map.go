// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package codegraph

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-api/internal/query/querycontract"
	"github.com/eshu-hq/eshu-sdk/wirecontract"
	sdkcg "github.com/eshu-hq/eshu-sdk/wirecontract/codegraph"
)

// RepoMap executes the hosted Neo4j + Postgres architectural repository map
// query for req, ranking high-fan-in hubs and module clusters and enforcing
// the strict <= max_bytes (<= 6000) marshaled ResponseEnvelope ceiling.
func RepoMap(ctx context.Context, deps Dependencies, req sdkcg.RepoMapRequest) (RepoMapResult, error) {
	if err := sdkcg.ValidateRepoMapRequest(req); err != nil {
		return RepoMapResult{}, err
	}
	repoID := strings.TrimSpace(req.RepoID)
	if repoID == "" {
		return RepoMapResult{}, fmt.Errorf("%w: repo_id is required", sdkcg.ErrInvalidArgument)
	}
	if deps.Graph == nil {
		return RepoMapResult{}, ErrGraphUnavailable
	}

	maxHubs := req.MaxHubs
	if maxHubs == 0 {
		maxHubs = sdkcg.DefaultRepoMapMaxHubs
	}
	maxClusters := req.MaxClusters
	if maxClusters == 0 {
		maxClusters = sdkcg.DefaultRepoMapMaxClusters
	}
	maxBytes := req.MaxBytes
	if maxBytes == 0 {
		maxBytes = sdkcg.DefaultRepoMapMaxBytes
	}

	profile := deps.effectiveProfile()
	if !deps.allowsRepository(repoID) {
		truth := hostedTruthEnvelope(profile, sdkcg.CapabilityHostedGetRepoMap, deps.now().Format(time.RFC3339),
			"caller repository scope does not grant access to the requested repository")
		data := sdkcg.RepoMapData{
			Store:               sdkcg.StoreNeo4j,
			Hubs:                []sdkcg.RepoMapHub{},
			Clusters:            []sdkcg.ModuleCluster{},
			TokenEstimateMethod: sdkcg.TokenEstimateMethodBytesDiv4,
		}
		trimmed, err := fitRepoMapToBudget(&data, truth, maxBytes)
		if err != nil {
			return RepoMapResult{}, err
		}
		return RepoMapResult{Data: data, Truth: truth, Trimmed: trimmed, AuthzDenied: true}, nil
	}

	observedAt := deps.resolveObservedAt(ctx, repoID)

	sumCypher, sumParams := BuildRepoMapSummaryCypher(repoID, deps.Access)
	graphStart := time.Now()
	sumRow, err := deps.Graph.RunSingle(ctx, sumCypher, sumParams)
	querycontract.ObserveGraph(ctx, time.Since(graphStart))
	if err != nil {
		return RepoMapResult{}, fmt.Errorf("codegraph: repo map summary query: %w", err)
	}

	symCypher, symParams := BuildRepoMapSymbolsCypher(repoID, deps.Access)
	graphStart = time.Now()
	symRows, err := deps.Graph.Run(ctx, symCypher, symParams)
	querycontract.ObserveGraph(ctx, time.Since(graphStart))
	if err != nil {
		return RepoMapResult{}, fmt.Errorf("codegraph: repo map symbols query: %w", err)
	}

	impCypher, impParams := BuildRepoMapImportsCypher(repoID, deps.Access)
	graphStart = time.Now()
	impRows, err := deps.Graph.Run(ctx, impCypher, impParams)
	querycontract.ObserveGraph(ctx, time.Since(graphStart))
	if err != nil {
		return RepoMapResult{}, fmt.Errorf("codegraph: repo map imports query: %w", err)
	}

	data := buildRepoMapData(sumRow, symRows, impRows, maxHubs, maxClusters)
	truth := hostedTruthEnvelope(
		profile,
		sdkcg.CapabilityHostedGetRepoMap,
		observedAt,
		"ranked hub symbols and module clusters from authoritative Neo4j graph",
	)

	trimmed, err := fitRepoMapToBudget(&data, truth, maxBytes)
	if err != nil {
		return RepoMapResult{}, err
	}
	if err := sdkcg.ValidateRepoMapData(data); err != nil {
		return RepoMapResult{}, fmt.Errorf("codegraph: repo map data validation failed: %w", err)
	}
	if err := sdkcg.ValidateRepoMapTruth(toWireTruthEnvelope(truth), sdkcg.StoreNeo4j); err != nil {
		return RepoMapResult{}, fmt.Errorf("codegraph: repo map truth validation failed: %w", err)
	}
	return RepoMapResult{Data: data, Truth: truth, Trimmed: trimmed}, nil
}

type clusterAcc struct {
	modulePath   string
	files        map[string]struct{}
	symbolCount  int
	languages    map[string]struct{}
	topSymbols   []rankedName
	importsOut   map[string]struct{}
	incomingRefs int
}

type rankedName struct {
	name     string
	inDegree int
}

func buildRepoMapData(
	sumRow map[string]any,
	symRows []map[string]any,
	impRows []map[string]any,
	maxHubs int,
	maxClusters int,
) sdkcg.RepoMapData {
	langSet := map[string]struct{}{}
	fileCount := 0
	if sumRow != nil {
		fileCount = querycontract.IntVal(sumRow, "file_count")
		for _, lang := range querycontract.StringSliceVal(sumRow, "languages") {
			if l := strings.TrimSpace(lang); l != "" {
				langSet[l] = struct{}{}
			}
		}
	}

	hubs := make([]sdkcg.RepoMapHub, 0, len(symRows))
	clustersByMod := map[string]*clusterAcc{}
	observedFiles := map[string]struct{}{}
	edgeCount := 0

	getCluster := func(mod string) *clusterAcc {
		c, ok := clustersByMod[mod]
		if !ok {
			c = &clusterAcc{
				modulePath: mod,
				files:      map[string]struct{}{},
				languages:  map[string]struct{}{},
				importsOut: map[string]struct{}{},
			}
			clustersByMod[mod] = c
		}
		return c
	}

	for _, row := range symRows {
		uid := strings.TrimSpace(querycontract.StringVal(row, "uid"))
		if uid == "" {
			continue
		}
		name := strings.TrimSpace(querycontract.StringVal(row, "name"))
		relPath := strings.TrimSpace(querycontract.StringVal(row, "path"))
		lang := strings.TrimSpace(querycontract.StringVal(row, "language"))
		modPath := deriveModulePath(querycontract.StringVal(row, "module_path"), relPath)
		startLine := querycontract.IntVal(row, "start_line")
		if startLine < 1 {
			startLine = 1
		}
		inDeg := querycontract.IntVal(row, "in_degree")
		if inDeg < 0 {
			inDeg = 0
		}
		outDeg := querycontract.IntVal(row, "out_degree")
		if outDeg < 0 {
			outDeg = 0
		}
		edgeCount += outDeg
		if relPath != "" {
			observedFiles[relPath] = struct{}{}
		}
		if lang != "" {
			langSet[lang] = struct{}{}
		}

		hubs = append(hubs, sdkcg.RepoMapHub{
			UID:       uid,
			Name:      name,
			Qualified: deriveQualifiedName(querycontract.StringVal(row, "qualified_name"), modPath, name),
			Kind:      normalizeKind(querycontract.StringSliceVal(row, "labels")),
			Path:      relPath,
			StartLine: startLine,
			InDegree:  inDeg,
			OutDegree: outDeg,
			Language:  lang,
			Extractor: normalizeExtractor(querycontract.StringVal(row, "extractor")),
		})

		c := getCluster(modPath)
		if relPath != "" {
			c.files[relPath] = struct{}{}
		}
		c.symbolCount++
		if lang != "" {
			c.languages[lang] = struct{}{}
		}
		if name != "" {
			c.topSymbols = append(c.topSymbols, rankedName{name: name, inDegree: inDeg})
		}
		c.incomingRefs += inDeg
	}

	importSeen := map[string]struct{}{}
	for _, row := range impRows {
		srcPath := strings.TrimSpace(querycontract.StringVal(row, "source_path"))
		targetMod := strings.TrimSpace(querycontract.StringVal(row, "target_module"))
		if srcPath == "" || targetMod == "" {
			continue
		}
		srcMod := deriveModulePath("", srcPath)
		if srcMod == targetMod {
			continue
		}
		key := srcMod + "\x00" + targetMod
		if _, dup := importSeen[key]; dup {
			continue
		}
		importSeen[key] = struct{}{}
		edgeCount++
		c := getCluster(srcMod)
		c.files[srcPath] = struct{}{}
		c.importsOut[targetMod] = struct{}{}
		if targetCluster, ok := clustersByMod[targetMod]; ok {
			targetCluster.incomingRefs++
		}
	}

	if fileCount < len(observedFiles) {
		fileCount = len(observedFiles)
	}

	sort.Slice(hubs, func(i, j int) bool {
		if hubs[i].InDegree != hubs[j].InDegree {
			return hubs[i].InDegree > hubs[j].InDegree
		}
		if hubs[i].OutDegree != hubs[j].OutDegree {
			return hubs[i].OutDegree > hubs[j].OutDegree
		}
		if hubs[i].Path != hubs[j].Path {
			return hubs[i].Path < hubs[j].Path
		}
		if hubs[i].StartLine != hubs[j].StartLine {
			return hubs[i].StartLine < hubs[j].StartLine
		}
		return hubs[i].UID < hubs[j].UID
	})
	if len(hubs) > maxHubs {
		hubs = hubs[:maxHubs]
	}

	clusters := materializeClusters(clustersByMod, maxClusters)
	languages := sortedStringSet(langSet)

	return sdkcg.RepoMapData{
		Store:               sdkcg.StoreNeo4j,
		FileCount:           fileCount,
		NodeCount:           len(symRows),
		EdgeCount:           edgeCount,
		Languages:           languages,
		Hubs:                hubs,
		Clusters:            clusters,
		TokenEstimateMethod: sdkcg.TokenEstimateMethodBytesDiv4,
	}
}

func materializeClusters(clustersByMod map[string]*clusterAcc, maxClusters int) []sdkcg.ModuleCluster {
	out := make([]sdkcg.ModuleCluster, 0, len(clustersByMod))
	for _, acc := range clustersByMod {
		sort.Slice(acc.topSymbols, func(i, j int) bool {
			if acc.topSymbols[i].inDegree != acc.topSymbols[j].inDegree {
				return acc.topSymbols[i].inDegree > acc.topSymbols[j].inDegree
			}
			return acc.topSymbols[i].name < acc.topSymbols[j].name
		})
		top := make([]string, 0, maxClusterTopSymbols)
		seenNames := map[string]struct{}{}
		for _, item := range acc.topSymbols {
			if _, dup := seenNames[item.name]; dup {
				continue
			}
			seenNames[item.name] = struct{}{}
			top = append(top, item.name)
			if len(top) >= maxClusterTopSymbols {
				break
			}
		}
		importsOut := sortedStringSet(acc.importsOut)
		if len(importsOut) > maxClusterImportsOut {
			importsOut = importsOut[:maxClusterImportsOut]
		}
		langs := sortedStringSet(acc.languages)
		if langs == nil {
			langs = []string{}
		}
		out = append(out, sdkcg.ModuleCluster{
			ModulePath:   acc.modulePath,
			FileCount:    len(acc.files),
			SymbolCount:  acc.symbolCount,
			Languages:    langs,
			TopSymbols:   top,
			ImportsOut:   importsOut,
			IncomingRefs: acc.incomingRefs,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IncomingRefs != out[j].IncomingRefs {
			return out[i].IncomingRefs > out[j].IncomingRefs
		}
		if out[i].SymbolCount != out[j].SymbolCount {
			return out[i].SymbolCount > out[j].SymbolCount
		}
		return out[i].ModulePath < out[j].ModulePath
	})
	if len(out) > maxClusters {
		out = out[:maxClusters]
	}
	return out
}

func sortedStringSet(m map[string]struct{}) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// fitRepoMapToBudget deterministically drops lowest-ranked hubs and clusters
// until the full marshaled wirecontract.ResponseEnvelope fits strictly within
// maxBytes, converging byte_size and estimated_tokens to the exact wire size.
func fitRepoMapToBudget(data *sdkcg.RepoMapData, truth *querycontract.TruthEnvelope, maxBytes int) (bool, error) {
	origHubs := len(data.Hubs)
	origClusters := len(data.Clusters)
	origLangs := len(data.Languages)
	trimmed := false
	metadataTrimmed := false

	updateOmissions := func() {
		truth.Truncated = true
		truth.Level = querycontract.TruthLevelPartial
		omissions := make([]querycontract.TruthOmission, 0, 3)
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
		size, err := convergeEnvelopeSize(data, truth)
		if err != nil {
			return false, err
		}
		if size <= maxBytes {
			return trimmed, nil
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
		case len(truth.Omissions) > 1:
			truth.Omissions = truth.Omissions[:len(truth.Omissions)-1]
		case len(truth.Omissions) == 1:
			truth.Omissions = nil
		default:
			return true, fmt.Errorf("codegraph: minimal repo_map envelope (%d bytes) exceeds max_bytes (%d)", size, maxBytes)
		}
	}
}

func convergeEnvelopeSize(data *sdkcg.RepoMapData, truth *querycontract.TruthEnvelope) (int, error) {
	if data.ByteSize < 1 {
		data.ByteSize = 1
		data.EstimatedTokens = 0
	}
	var size int
	for i := 0; i < 4; i++ {
		env := wirecontract.ResponseEnvelope{
			Data:  *data,
			Truth: toWireTruthEnvelope(truth),
		}
		raw, err := json.Marshal(env)
		if err != nil {
			return 0, fmt.Errorf("codegraph: marshal repo_map envelope: %w", err)
		}
		size = len(raw)
		if data.ByteSize == size && data.EstimatedTokens == size/4 {
			return size, nil
		}
		data.ByteSize = size
		data.EstimatedTokens = size / 4
	}
	return size, nil
}
