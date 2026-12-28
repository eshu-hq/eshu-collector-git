// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

// crossplanePipelineComposition is a Pipeline-mode Composition: an OCI
// function-kcl step (no inline resources) followed by a
// function-patch-and-transform step that declares two composed resources.
const crossplanePipelineComposition = `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: pipeline-bucket
spec:
  compositeTypeRef:
    apiVersion: example.org/v1alpha1
    kind: XBucket
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        apiVersion: krm.kcl.dev/v1alpha1
        kind: KCLInput
        spec:
          source: oci://registry.example.org/modules/bucket:1.0.0
    - step: patch
      functionRef:
        name: function-patch-and-transform
      input:
        apiVersion: pt.fn.crossplane.io/v1beta1
        kind: Resources
        resources:
          - name: bucket
          - name: role
    - step: ready
      functionRef:
        name: function-auto-ready
`

// TestStreamFactsEmitsPipelineCrossplaneCompositionResources proves the git
// collector surfaces composed resources for a Pipeline-mode Crossplane
// Composition as a CrossplaneComposition content_entity fact with a non-zero
// resource_count. Before eshu-parser v0.3.0 these rows reported zero resources
// because only the legacy spec.resources list was read.
func TestStreamFactsEmitsPipelineCrossplaneCompositionResources(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "crossplane/composition.yaml", crossplanePipelineComposition)
	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "add pipeline composition")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 1,
		Logger:       slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	snap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/platform.git",
		DisplayName:     "platform",
		GitRefs:         refs,
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}

	repoMeta, err := repositoryidentity.MetadataFor("platform", dir, "https://github.com/acme/platform.git")
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}
	var emitted []facts.Envelope
	if _, err := StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-1",
		"scope:platform",
		"gen-1",
		time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC),
		snap,
		false,
		"",
		&StreamRecorder{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))},
		func(env facts.Envelope) error {
			emitted = append(emitted, env)
			return nil
		},
	); err != nil {
		t.Fatalf("StreamFacts: %v", err)
	}

	var entity map[string]any
	var fileRows []any
	for _, env := range emitted {
		switch env.FactKind {
		case "content_entity":
			if env.Payload["entity_type"] == "CrossplaneComposition" {
				entity = env.Payload
			}
		case "file":
			parsed, _ := env.Payload["parsed_file_data"].(map[string]any)
			if rows, ok := parsed["crossplane_compositions"].([]any); ok && len(rows) > 0 {
				fileRows = rows
			} else if rows, ok := parsed["crossplane_compositions"].([]map[string]any); ok && len(rows) > 0 {
				for _, row := range rows {
					fileRows = append(fileRows, row)
				}
			}
		}
	}

	if entity == nil {
		t.Fatalf("no CrossplaneComposition content_entity fact emitted; got %d facts", len(emitted))
	}
	if got := entity["entity_name"]; got != "pipeline-bucket" {
		t.Errorf("entity_name = %v, want pipeline-bucket", got)
	}
	meta, _ := entity["entity_metadata"].(map[string]any)
	if got, ok := meta["resource_count"].(int); !ok || got != 2 {
		t.Errorf("entity_metadata.resource_count = %#v, want 2", meta["resource_count"])
	}
	if got := meta["resource_names"]; got != "bucket,role" {
		t.Errorf("entity_metadata.resource_names = %#v, want %q", got, "bucket,role")
	}
	if got := meta["composition_mode"]; got != "Pipeline" {
		t.Errorf("entity_metadata.composition_mode = %#v, want Pipeline", got)
	}
	if len(fileRows) != 1 {
		t.Fatalf("file fact parsed_file_data.crossplane_compositions rows = %d, want 1", len(fileRows))
	}
}
