// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package dockerfilemeta

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestInstallEvidenceADDMultipleFlags(t *testing.T) {
	got := RuntimeMetadata("FROM alpine\nADD --checksum=sha256:abc --chmod=0644 https://example.test/pkg.tar.gz /tmp/\n")
	if len(got.Installs) != 1 || got.Installs[0].Name != "example.test/pkg.tar.gz" {
		t.Fatalf("installs = %#v, want flagged URL source", got.Installs)
	}
	unknown := RuntimeMetadata("FROM alpine\nADD --unknown=value https://example.test/pkg.tar.gz /tmp/\n")
	if len(unknown.Installs) != 0 || len(unknown.Unparsed) != 1 {
		t.Fatalf("unknown ADD flag evidence = installs %#v unparsed %#v", unknown.Installs, unknown.Unparsed)
	}
}

func BenchmarkInstallEvidenceStageScope(b *testing.B) {
	ordinary := "ARG TOOL=curl\nFROM alpine AS base\nARG TOOL\nRUN apk add $TOOL\nFROM base AS final\nRUN apk add $TOOL\n"
	var chained strings.Builder
	chained.WriteString("FROM alpine AS s0\nARG PKG0=curl\n")
	for i := 1; i <= 1000; i++ {
		chained.WriteString("FROM s")
		chained.WriteString(strconv.Itoa(i - 1))
		chained.WriteString(" AS s")
		chained.WriteString(strconv.Itoa(i))
		chained.WriteString("\nARG PKG")
		chained.WriteString(strconv.Itoa(i))
		chained.WriteString("=curl\n")
	}
	chained.WriteString("RUN apk add $PKG0\n")
	repeated := chained.String() + strings.Repeat("RUN apk add $PKG0\n", 99)
	for _, tc := range []struct{ name, source string }{
		{"ordinary", ordinary},
		{"inherited_1000", chained.String()},
		{"inherited_1000_repeated_100", repeated},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = RuntimeMetadata(tc.source)
			}
		})
	}
}

func BenchmarkInstallEvidenceEcosystemsDockerfiles(b *testing.B) {
	fixtures := []struct {
		path   string
		stages int
	}{
		{"api-svc/Dockerfile", 1},
		{"container-base-lineage/Dockerfile", 2},
		{"container-ci-lineage/Dockerfile", 2},
		{"deployable-source/Dockerfile", 1},
		{"jenkins-ci-pipelines/deployable-config/Dockerfile", 1},
	}
	bodies := make([]string, 0, len(fixtures))
	for _, fixture := range fixtures {
		path := filepath.Join("..", "..", "..", "..", "tests", "fixtures", "ecosystems", fixture.path)
		body, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		if got := len(RuntimeMetadata(string(body)).Stages); got != fixture.stages {
			b.Fatalf("%s has %d stages, want %d", fixture.path, got, fixture.stages)
		}
		bodies = append(bodies, string(body))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, body := range bodies {
			_ = RuntimeMetadata(body)
		}
	}
}

func TestInstallEvidenceConsumesKnownOptionValues(t *testing.T) {
	got := RuntimeMetadata(`FROM alpine
RUN pip install --index-url https://mirror.example/simple --extra-index-url https://backup.example/simple requests
RUN apt-get install -o Debug::NoLocking=true -y curl
RUN apk add --virtual builddeps gcc
RUN npm install -g --registry https://registry.example typescript@5.1
RUN docker-php-ext-install -j4 pdo_mysql
RUN docker-php-ext-configure gd --with-freetype --with-jpeg=/usr/local
RUN docker-php-ext-install --ini-name custom.ini mysqli
RUN docker-php-ext-enable --ini-name 0-opcache.ini opcache
`)
	want := []Install{
		{Manager: "pip", Name: "requests", LineNumber: 2, Stage: "alpine"},
		{Manager: "apt-get", Name: "curl", LineNumber: 3, Stage: "alpine"},
		{Manager: "apk", Name: "gcc", LineNumber: 4, Stage: "alpine"},
		{Manager: "npm", Name: "typescript", Version: "5.1", LineNumber: 5, Stage: "alpine"},
		{Manager: "docker-php-ext-install", Name: "pdo_mysql", LineNumber: 6, Stage: "alpine"},
		{Manager: "docker-php-ext-configure", Name: "gd", LineNumber: 7, Stage: "alpine"},
		{Manager: "docker-php-ext-install", Name: "mysqli", LineNumber: 8, Stage: "alpine"},
		{Manager: "docker-php-ext-enable", Name: "opcache", LineNumber: 9, Stage: "alpine"},
	}
	if len(got.Installs) != len(want) || len(got.Unparsed) != 0 {
		t.Fatalf("installs = %#v, unparsed = %#v, want %#v", got.Installs, got.Unparsed, want)
	}
	for i := range want {
		if got.Installs[i] != want[i] {
			t.Errorf("install[%d] = %#v, want %#v", i, got.Installs[i], want[i])
		}
	}
}

func TestInstallEvidenceHeredocBoundaryReturnsToDockerfileInstructions(t *testing.T) {
	got := RuntimeMetadata("FROM alpine\nRUN <<EOF\napk add curl\nEOF\nRUN apk add git\n")
	if len(got.Installs) != 2 || got.Installs[0].Name != "curl" || got.Installs[1].Name != "git" {
		t.Fatalf("installs = %#v, want heredoc curl then ordinary RUN git", got.Installs)
	}
}

func TestInstallEvidenceSudoWrapperRedispatch(t *testing.T) {
	got := RuntimeMetadata("FROM debian\nRUN sudo apt-get install -y curl\n")
	if len(got.Installs) != 1 || got.Installs[0].Manager != "apt-get" || got.Installs[0].Name != "curl" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one apt-get curl", got.Installs, got.Unparsed)
	}
	if len(got.Unparsed) != 0 {
		t.Fatalf("unparsed = %#v, want none for a dispatched sudo wrapper", got.Unparsed)
	}
}

func TestInstallEvidenceMixedChainRecordsSudoSegment(t *testing.T) {
	got := RuntimeMetadata("FROM debian\nRUN apt-get install -y curl && sudo apt-get install -y git\n")
	if len(got.Installs) != 2 || got.Installs[1].Name != "git" {
		t.Fatalf("installs = %#v, unparsed = %#v, want curl then git", got.Installs, got.Unparsed)
	}
	if len(got.Unparsed) != 0 {
		t.Fatalf("unparsed = %#v, want none when both segments dispatch", got.Unparsed)
	}
}

func TestInstallEvidenceBareSudoFailsClosed(t *testing.T) {
	got := RuntimeMetadata("FROM debian\nRUN sudo\n")
	if len(got.Installs) != 0 || len(got.Unparsed) != 1 || got.Unparsed[0].Reason != "unsupported_command" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one unsupported_command", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidencePythonModuleRedispatch(t *testing.T) {
	got := RuntimeMetadata("FROM python\nRUN python -m pip install requests\n")
	if len(got.Installs) != 1 || got.Installs[0].Manager != "pip" || got.Installs[0].Name != "requests" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one pip requests", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidenceSudoFlagFailsClosed(t *testing.T) {
	got := RuntimeMetadata("FROM debian\nRUN sudo -u root apt-get install -y curl\n")
	if len(got.Installs) != 0 || len(got.Unparsed) != 1 || got.Unparsed[0].Reason != "unsupported_command" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one unsupported_command", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidenceRepeatedSudoRedispatch(t *testing.T) {
	got := RuntimeMetadata("FROM debian\nRUN sudo sudo apt-get install -y curl\n")
	if len(got.Installs) != 1 || got.Installs[0].Name != "curl" || len(got.Unparsed) != 0 {
		t.Fatalf("installs = %#v, unparsed = %#v, want one curl", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidenceVersionedPythonRedispatch(t *testing.T) {
	got := RuntimeMetadata("FROM python\nRUN python3.11 -m pip install requests\n")
	if len(got.Installs) != 1 || got.Installs[0].Manager != "pip" || got.Installs[0].Name != "requests" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one pip requests", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidenceCommandSubstitutionFailsClosed(t *testing.T) {
	got := RuntimeMetadata("FROM alpine\nRUN echo $(apt-get install -y curl)\n")
	if len(got.Installs) != 0 || len(got.Unparsed) != 1 || got.Unparsed[0].Reason != "unsupported_command" {
		t.Fatalf("installs = %#v, unparsed = %#v, want one unsupported_command", got.Installs, got.Unparsed)
	}
}

func TestInstallEvidenceQueryKeyTokenMatching(t *testing.T) {
	for _, key := range []string{"keyboard", "author", "monkey", "bypass"} {
		t.Run("ordinary "+key, func(t *testing.T) {
			got := RuntimeMetadata("FROM alpine\nRUN curl https://example.test/file?" + key + "=one\n")
			if got.DroppedCredentials != 0 || len(got.Installs) != 1 {
				t.Fatalf("key %q: installs = %#v, dropped = %d, want one install and no drop", key, got.Installs, got.DroppedCredentials)
			}
		})
	}
	for _, key := range []string{"AWSAccessKeyId", "authToken", "authorization", "pass", "apikey", "APIKEY", "accesstoken", "authtoken", "secretkey", "accesskeyid"} {
		t.Run("sensitive "+key, func(t *testing.T) {
			got := RuntimeMetadata("FROM alpine\nRUN curl https://example.test/file?" + key + "=exampleSecretToken123\n")
			if got.DroppedCredentials != 1 || len(got.Installs) != 0 {
				t.Fatalf("key %q: installs = %#v, dropped = %d, want no install and one drop", key, got.Installs, got.DroppedCredentials)
			}
		})
	}
}
