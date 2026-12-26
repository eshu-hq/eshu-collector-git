// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
)

func TestNativeSnapshotterAllRuntimeHandoffsAndDeltaAndSCIPFallback(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	files := map[string]string{
		"composer.json":          `{"name":"acme/app","require":{"php":">=8.3"}}`,
		"pyproject.toml":         "[project]\nname = \"app\"\nrequires-python = \">=3.12\"\n",
		"Gemfile":                "source 'https://rubygems.org'\nruby '3.3.1'\n",
		"pom.xml":                `<project><properties><java.version>21</java.version></properties></project>`,
		"app.csproj":             `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><TargetFramework>net8.0</TargetFramework></PropertyGroup></Project>`,
		"pubspec.yaml":           "name: app\nenvironment:\n  sdk: '>=3.4.0 <4.0.0'\n",
		"Cargo.toml":             "[package]\nname = \"app\"\nversion = \"0.1.0\"\nrust-version = \"1.80\"\n",
		"mix.exs":                "defmodule App.MixProject do\n  def project, do: [app: :app, elixir: \"~> 1.17\"]\nend\n",
		"stack.yaml":             "resolver: lts-22.28\n",
		"Package.swift":          "// swift-tools-version: 5.10\nimport PackageDescription\nlet package = Package(name: \"App\")\n",
		"infra/versions.tf":      "terraform {\n  required_version = \">= 1.9.0\"\n}\n",
		"application.properties": "spring.datasource.url=jdbc:postgresql://db/app\nspring.datasource.password=SUPERSECRET123\n",
		"dist/bundle.min.js":     "var a=1;var b=2;\n",
		"vendor/pkg/dep.go":      "package pkg\nfunc Dep() {}\n",
		"api/openapi.yaml":       "openapi: 3.0.3\ninfo:\n  title: Orders\n  version: 1.0.0\npaths:\n  /orders:\n    get:\n      summary: List orders\n",
		"schema.graphql":         "type Query { orders: [String!]! }\n",
		"docs/guide.html":        "<html><body><h1>Guide</h1><p>Deploy guide.</p></body></html>\n",
		"docs/notebook.ipynb":    `{"cells":[{"cell_type":"markdown","source":["# Analysis"]}],"metadata":{},"nbformat":4,"nbformat_minor":5}`,
		"docs/arch.mmd":          "flowchart LR\n  A[API] --> B[DB]\n",
		"docs/notes.txt":         "Runbook notes for orders.\n",
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "polyglot manifests")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	mp := sdkmetric.NewMeterProvider()
	inst, err := telemetry.NewInstruments(mp.Meter("git-handoff-test"))
	if err != nil {
		t.Fatalf("NewInstruments: %v", err)
	}

	// Enable SCIP with a language whose indexer binary is absent on test host
	// to exercise SCIP graceful fallback + degradation marking.
	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 2,
		SCIP: SnapshotSCIPConfig{
			Enabled:   true,
			Languages: []string{"go"},
		},
		Instruments: inst,
	}
	snapCtx, _ := WithSnapshotDegradation(context.Background())
	snap, err := snapshotter.SnapshotRepository(snapCtx, SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/polyglot.git",
		DisplayName:     "polyglot",
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository failed: %v", err)
	}

	repoMeta, err := repositoryidentity.MetadataFor("polyglot", dir, "https://github.com/acme/polyglot.git")
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}
	var envs []facts.Envelope
	_, err = StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-1",
		"scope:polyglot",
		"gen-1",
		time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		snap,
		false,
		"feature/test",
		&StreamRecorder{Instruments: inst},
		func(env facts.Envelope) error {
			envs = append(envs, env)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamFacts failed: %v", err)
	}

	runtimeCount := 0
	for _, env := range envs {
		if env.FactKind == facts.RuntimeDeclarationVersionFactKind {
			runtimeCount++
		}
		if env.FactKind == "content" && env.Payload["content_path"] == "application.properties" {
			if body, _ := env.Payload["content_body"].(string); body != "" {
				if containsSecret(body, "SUPERSECRET123") {
					t.Fatalf("application.properties leaked password under redact policy: %q", body)
				}
			}
		}
	}
	if runtimeCount < 5 {
		t.Fatalf("runtime_declaration.version count = %d, want >= 5 across polyglot manifests", runtimeCount)
	}

	// Delta snapshot with deleted file emits tombstones and limited follow-ups.
	deltaSnap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:                dir,
		RemoteURL:               "https://github.com/acme/polyglot.git",
		DisplayName:             "polyglot",
		Delta:                   true,
		FileTargets:             []string{filepath.Join(dir, "Cargo.toml")},
		DeletedRelativePaths:    []string{"obsolete.go"},
		DeltaBaselineCommitSHA:  head,
		DeltaUnionBaseCommitSHA: head,
		SourceCommitSHA:         head,
	})
	if err != nil {
		t.Fatalf("delta SnapshotRepository failed: %v", err)
	}
	var deltaEnvs []facts.Envelope
	_, err = StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-2",
		"scope:polyglot",
		"gen-2",
		time.Date(2026, 12, 26, 0, 1, 0, 0, time.UTC),
		deltaSnap,
		false,
		"",
		&StreamRecorder{Instruments: inst},
		func(env facts.Envelope) error {
			deltaEnvs = append(deltaEnvs, env)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("delta StreamFacts failed: %v", err)
	}
	tombstones := 0
	for _, env := range deltaEnvs {
		if env.IsTombstone {
			tombstones++
		}
	}
	if tombstones != 2 {
		t.Fatalf("delta tombstones = %d, want 2 (file + content)", tombstones)
	}
}

func containsSecret(body, secret string) bool {
	return len(body) >= len(secret) && filepath.Base(body) != "" && (body == secret || indexOf(body, secret) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
