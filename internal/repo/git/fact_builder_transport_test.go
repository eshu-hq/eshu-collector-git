// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

func TestStreamFactsStripsParserPrivateRuntimeEvidence(t *testing.T) {
	t.Parallel()

	repoPath := t.TempDir()
	observedAt := time.Date(2026, time.April, 20, 12, 0, 0, 0, time.UTC)
	privateKeys := []string{
		"composer_runtime_evidence",
		"python_runtime_evidence",
		"ruby_runtime_evidence",
		"jvm_runtime_evidence",
		"dotnet_runtime_evidence",
		"iac_runtime_evidence",
		"rust_runtime_evidence",
		"elixir_runtime_evidence",
		"haskell_runtime_evidence",
		"cabal_runtime_evidence",
		"dart_runtime_evidence",
		"swift_runtime_evidence",
	}

	fileData := map[string]any{
		"path":     repoPath + "/demo.cabal",
		"language": "cabal",
	}
	for _, key := range privateKeys {
		fileData[key] = map[string]any{"TokenCount": 42}
	}

	snapshot := RepositorySnapshot{
		FileCount: 1,
		FileData:  []map[string]any{fileData},
	}

	var fileEnvelopes []facts.Envelope
	_, err := StreamFacts(
		context.Background(),
		repoPath,
		repositoryidentity.Metadata{ID: "r_test", Name: "demo"},
		"run-1",
		"git-repository-scope:r_test",
		"gen-1",
		observedAt,
		snapshot,
		false,
		"refs/heads/main",
		nil,
		func(env facts.Envelope) error {
			if env.FactKind == "file" {
				fileEnvelopes = append(fileEnvelopes, env)
			}
			return nil
		},
	)
	if err != nil {
		t.Fatalf("StreamFacts: %v", err)
	}
	if len(fileEnvelopes) != 1 {
		t.Fatalf("expected 1 file envelope, got %d", len(fileEnvelopes))
	}

	parsed, ok := fileEnvelopes[0].Payload["parsed_file_data"].(map[string]any)
	if !ok {
		t.Fatalf("expected parsed_file_data map, got %T", fileEnvelopes[0].Payload["parsed_file_data"])
	}
	for _, key := range privateKeys {
		if _, leaked := parsed[key]; leaked {
			t.Errorf("durable file fact leaked parser-private transport key %q", key)
		}
	}
	if got := parsed["language"]; got != "cabal" {
		t.Errorf("parsed_file_data.language = %v, want cabal", got)
	}
}
