// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

func TestDefaultDiscoveryPreservesLocalSubdirsAndExcludesRealIgnores(t *testing.T) {
	t.Parallel()

	rules := discovery.NewPathRules(defaultNativeDiscoveryOptions())

	preserved := []string{
		"docker/local/Dockerfile",
		"docker/remote/Dockerfile",
		"deploy/local/values.yaml",
		"envs/local/main.tf",
	}
	for _, rel := range preserved {
		if rules.ExcludesFile(rel) {
			t.Errorf("PathRules.ExcludesFile(%q) = true, want false", rel)
		}
	}

	excluded := []string{
		".git/config",
		".local/Dockerfile",
		".local/share/app/config.yaml",
		"nested/.local/Dockerfile",
		"node_modules/pkg/Dockerfile",
		"vendor/pkg/Dockerfile",
		"blib/lib/App.pm",
	}
	for _, rel := range excluded {
		if !rules.ExcludesFile(rel) {
			t.Errorf("PathRules.ExcludesFile(%q) = false, want true", rel)
		}
	}
}

func TestNativeSnapshotCollectsDockerLocalDockerfileAndIgnoresSemicolonCodeowners(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")

	files := map[string]string{
		".github/CODEOWNERS":          "; Default owners for this repository\n* @org/team\n",
		"docker/local/Dockerfile":     "FROM node:20-alpine\nRUN apk add --no-cache git\n",
		"docker/remote/Dockerfile":    "FROM python:3.12-slim\n",
		"envs/local/main.tf":          "terraform {\n  required_version = \">= 1.8.0\"\n}\n",
		".local/Dockerfile":           "FROM alpine:3.21\n",
		"node_modules/pkg/Dockerfile": "FROM alpine:3.21\n",
		"vendor/pkg/Dockerfile":       "FROM alpine:3.21\n",
	}
	for rel, body := range files {
		writeFile(t, dir, rel, body)
	}
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "initial commit")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}

	snapshotter := NativeRepositorySnapshotter{ParseWorkers: 2}
	snap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/org/sample.git",
		DisplayName:     "sample",
		GitRefs:         refs,
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}

	repoMeta, err := repositoryidentity.MetadataFor("sample", dir, "https://github.com/org/sample.git")
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}

	var emitted []facts.Envelope
	_, err = StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-1",
		"scope:sample",
		"gen:sample-1",
		time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC),
		snap,
		false,
		"",
		nil,
		func(env facts.Envelope) error {
			emitted = append(emitted, env)
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamFacts: %v", err)
	}

	contentPaths := map[string]bool{}
	filePaths := map[string]bool{}
	runtimeSources := map[string]bool{}
	var codeownersFacts []facts.Envelope
	for _, env := range emitted {
		switch env.FactKind {
		case "content":
			if p, ok := env.Payload["content_path"].(string); ok {
				contentPaths[p] = true
			}
		case "file":
			if p, ok := env.Payload["relative_path"].(string); ok {
				filePaths[p] = true
			}
		case facts.RuntimeDeclarationVersionFactKind:
			if p, ok := env.Payload["relative_path"].(string); ok {
				runtimeSources[p] = true
			}
		case facts.CodeownersOwnershipFactKind:
			codeownersFacts = append(codeownersFacts, env)
		}
	}

	for _, wantPath := range []string{
		"docker/local/Dockerfile",
		"docker/remote/Dockerfile",
		"envs/local/main.tf",
	} {
		if !filePaths[wantPath] {
			t.Errorf("expected file fact for %q; file paths = %v", wantPath, filePaths)
		}
		if !contentPaths[wantPath] {
			t.Errorf("expected content fact for %q; collected paths = %v", wantPath, contentPaths)
		}
		if !runtimeSources[wantPath] {
			t.Errorf("expected runtime_declaration fact for %q; runtime sources = %v", wantPath, runtimeSources)
		}
	}

	for _, bannedPath := range []string{
		".local/Dockerfile",
		"node_modules/pkg/Dockerfile",
		"vendor/pkg/Dockerfile",
	} {
		if filePaths[bannedPath] {
			t.Errorf("unexpected file fact for ignored path %q", bannedPath)
		}
		if contentPaths[bannedPath] {
			t.Errorf("unexpected content fact for ignored path %q", bannedPath)
		}
		if runtimeSources[bannedPath] {
			t.Errorf("unexpected runtime_declaration fact for ignored path %q", bannedPath)
		}
	}

	if got, want := len(codeownersFacts), 1; got != want {
		t.Fatalf("codeowners.ownership facts = %d, want %d: %#v", got, want, codeownersFacts)
	}
	coPayload := codeownersFacts[0].Payload
	if got, want := coPayload["pattern"], "*"; got != want {
		t.Errorf("codeowners pattern = %#v, want %#v", got, want)
	}
	if got, want := coPayload["order_index"], float64(0); got != want {
		t.Errorf("codeowners order_index = %#v, want %#v", got, want)
	}
	owners, ok := coPayload["owners"].([]any)
	if !ok || len(owners) != 1 || owners[0] != "@org/team" {
		t.Errorf("codeowners owners = %#v, want [@org/team]", coPayload["owners"])
	}
}
