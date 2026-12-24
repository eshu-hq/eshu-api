// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package api

import "net/http"

// Content point-read and content-search route registration (formerly the
// Wave-2 content and W4 content-search waves, eshu#9669).

const (
	contentServeGated       = "gated"
	contentSearchServeGated = "gated"
)

const (
	contentFilesReadPath    = "/api/v0/content/files/read"
	contentFilesLinesPath   = "/api/v0/content/files/lines"
	contentEntitiesReadPath = "/api/v0/content/entities/read"
)

type contentRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var contentWave = []contentRoute{
	{Method: "POST", Path: contentFilesReadPath, Family: "content", Serve: contentServeGated, Fragment: "paths/search/content_point_reads.go"},
	{Method: "POST", Path: contentFilesLinesPath, Family: "content", Serve: contentServeGated, Fragment: "paths/search/content_point_reads.go"},
	{Method: "POST", Path: contentEntitiesReadPath, Family: "content", Serve: contentServeGated, Fragment: "paths/search/content_point_reads.go"},
}

type contentSearchRoute struct {
	Method   string
	Path     string
	Family   string
	Serve    string
	Fragment string
}

var contentSearchWave = []contentSearchRoute{
	{Method: "POST", Path: "/api/v0/content/files/search", Family: "content", Serve: contentSearchServeGated, Fragment: "go/internal/query/openapi/paths/search/content.go"},
	{Method: "POST", Path: "/api/v0/content/entities/search", Family: "content", Serve: contentSearchServeGated, Fragment: "go/internal/query/openapi/paths/search/content.go"},
	{Method: "POST", Path: "/api/v0/content/dockerfile-installs/search", Family: "content", Serve: contentSearchServeGated, Fragment: "go/internal/query/openapi/paths/search/content.go"},
	{Method: "POST", Path: "/api/v0/content/php-config/search", Family: "content", Serve: contentSearchServeGated, Fragment: "go/internal/query/openapi/paths/search/content.go"},
}

// registerContentRoutes mounts content point-read and search routes, each
// with its trailing-slash twin.
func (s *Server) registerContentRoutes(mux *http.ServeMux) {
	for _, entry := range contentWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.contentReadGate(http.HandlerFunc(s.contentTerminatedHandler(entry.Path))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
	for _, entry := range contentSearchWave {
		pattern := entry.Method + " " + entry.Path
		gated := s.instrumented(viaNative, s.contentSearchReadGate(http.HandlerFunc(s.contentSearchTerminatedHandler(entry.Path))))
		mux.Handle(pattern, gated)
		mux.Handle(pattern+"/", gated)
	}
}
