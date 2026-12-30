// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

func runCrossplaneSnapshotAndStream(
	t *testing.T,
	dir string,
	logger *slog.Logger,
) ([]facts.Envelope, map[string]any, map[string]any) {
	t.Helper()

	runGitCmd(t, dir, "add", "-A")
	runGitCmd(t, dir, "commit", "-m", "fixture commit")
	head := runGitCmd(t, dir, "rev-parse", "HEAD")

	refs, err := LocalGitRefs(context.Background(), dir)
	if err != nil {
		t.Fatalf("LocalGitRefs: %v", err)
	}
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	snapshotter := NativeRepositorySnapshotter{
		ParseWorkers: 1,
		Logger:       logger,
	}
	snap, err := snapshotter.SnapshotRepository(context.Background(), SelectedRepository{
		RepoPath:        dir,
		RemoteURL:       "https://github.com/acme/crossplane-xrd-fixture.git",
		DisplayName:     "crossplane-xrd-fixture",
		GitRefs:         refs,
		SourceCommitSHA: head,
	})
	if err != nil {
		t.Fatalf("SnapshotRepository: %v", err)
	}

	repoMeta, err := repositoryidentity.MetadataFor(
		"crossplane-xrd-fixture",
		dir,
		"https://github.com/acme/crossplane-xrd-fixture.git",
	)
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}
	var emitted []facts.Envelope
	if _, err := StreamFacts(
		context.Background(),
		dir,
		repoMeta,
		"run-1",
		"scope:xrd",
		"gen-1",
		time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC),
		snap,
		false,
		"",
		&StreamRecorder{Logger: logger},
		func(env facts.Envelope) error {
			emitted = append(emitted, env)
			return nil
		},
	); err != nil {
		t.Fatalf("StreamFacts: %v", err)
	}

	var entityPayload map[string]any
	var fileRow map[string]any
	for _, env := range emitted {
		switch env.FactKind {
		case "content_entity":
			if env.Payload["entity_type"] == "CrossplaneComposition" {
				entityPayload = env.Payload
			}
		case "file":
			parsed, _ := env.Payload["parsed_file_data"].(map[string]any)
			if rows, ok := parsed["crossplane_compositions"].([]map[string]any); ok && len(rows) > 0 {
				fileRow = rows[0]
			} else if rows, ok := parsed["crossplane_compositions"].([]any); ok && len(rows) > 0 {
				fileRow, _ = rows[0].(map[string]any)
			}
		}
	}
	return emitted, entityPayload, fileRow
}

func TestStreamFactsResolvesColocatedKCLModuleAndDetectsVersionDrift(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: storage-bucket-v1alpha1
spec:
  compositeTypeRef:
    apiVersion: storage.example.org/v1alpha1
    kind: XStorageBucket
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        apiVersion: krm.kcl.dev/v1alpha1
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-storage-bucket:v0.0.1
    - step: ready
      functionRef:
        name: function-auto-ready
`)
	writeFile(t, dir, "kcl/kcl.mod", `[package]
name = "storage-bucket" # matches kcl-storage-bucket after stripping kcl-
version = "v0.0.2"
edition = "v0.10.0"

[dependencies]
models = "0.1.0"
`)
	writeFile(t, dir, "kcl/main.k", `_bucket = {
    metadata = {
        annotations = {
            "krm.kcl.dev/composition-resource-name" = "s3-bucket"
        }
    }
}
_policy = {
    metadata = {
        annotations = {
            "krm.kcl.dev/composition-resource-name" = "bucket-policy"
        }
    }
}
_dyn_interp = {
    metadata = {
        annotations = {
            "krm.kcl.dev/composition-resource-name" = "rule-${i}"
        }
    }
}
_dyn_format = {
    metadata = {
        annotations = {
            "krm.kcl.dev/composition-resource-name" = "target-{}".format(i)
        }
    }
}
`)
	writeFile(t, dir, "kcl/lifecycle.k", `_lifecycle = {
    metadata = {
        annotations = {
            "krm.kcl.dev/composition-resource-name" = "lifecycle-config"
        }
    }
}
`)
	// Test files and excluded subdirectories must be ignored.
	writeFile(t, dir, "kcl/main_test.k", `_test_only = {
    "krm.kcl.dev/composition-resource-name" = "must-not-appear-from-test-file"
}
`)
	writeFile(t, dir, "kcl/tests/fixture.k", `_fixture = {
    "krm.kcl.dev/composition-resource-name" = "must-not-appear-from-tests-dir"
}
`)
	writeFile(t, dir, "kcl/example/demo.k", `_demo = {
    "krm.kcl.dev/composition-resource-name" = "must-not-appear-from-example-dir"
}
`)

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelInfo}))
	_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, logger)

	if entity == nil || fileRow == nil {
		t.Fatalf("expected both CrossplaneComposition content_entity and file row; entity=%v fileRow=%v", entity, fileRow)
	}
	wantNames := "bucket-policy,lifecycle-config,s3-bucket"
	meta, _ := entity["entity_metadata"].(map[string]any)
	for label, m := range map[string]map[string]any{"content_entity": meta, "file": fileRow} {
		if got, ok := m["resource_count"].(int); !ok || got != 3 {
			t.Errorf("%s resource_count = %#v, want 3", label, m["resource_count"])
		}
		if got := m["resource_names"]; got != wantNames {
			t.Errorf("%s resource_names = %#v, want %q", label, got, wantNames)
		}
		if got := m["resource_source"]; got != "in_repo_kcl" {
			t.Errorf("%s resource_source = %#v, want %q", label, got, "in_repo_kcl")
		}
		if got, ok := m["kcl_version_drift"].(bool); !ok || !got {
			t.Errorf("%s kcl_version_drift = %#v, want true", label, m["kcl_version_drift"])
		}
	}
	if !strings.Contains(logBuf.String(), "resolved co-located Crossplane KCL compositions") {
		t.Errorf("expected structured info log, got %q", logBuf.String())
	}
}

func TestStreamFactsColocatedKCLVersionParityAndPTMerge(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	runGitCmd(t, dir, "init", "-b", "main")
	writeFile(t, dir, "deploy/composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: oidc-role-v1alpha1
spec:
  compositeTypeRef:
    apiVersion: iam.example.org/v1alpha1
    kind: XOIDCRole
  mode: Pipeline
  pipeline:
    - step: render-kcl
      functionRef:
        name: function-kcl
      input:
        apiVersion: krm.kcl.dev/v1alpha1
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/oidc-role:v0.0.4
    - step: patch-extra
      functionRef:
        name: function-patch-and-transform
      input:
        apiVersion: pt.fn.crossplane.io/v1beta1
        kind: Resources
        resources:
          - name: extra-policy
          - name: iam-role
`)
	// Repo-root kcl/ fallback (composition sits under deploy/), exact package
	// name match without kcl- prefix, and version "0.0.4" matching tag "v0.0.4".
	writeFile(t, dir, "kcl/kcl.mod", `[package]
name = 'oidc-role'
version = '0.0.4'
`)
	writeFile(t, dir, "kcl/main.k", `_role = {
    "krm.kcl.dev/composition-resource-name" = "iam-role"
}
_provider = {
    "krm.kcl.dev/composition-resource-name" = "oidc-provider"
}
`)

	_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, nil)
	if entity == nil || fileRow == nil {
		t.Fatalf("expected both CrossplaneComposition content_entity and file row")
	}
	wantNames := "extra-policy,iam-role,oidc-provider"
	meta, _ := entity["entity_metadata"].(map[string]any)
	for label, m := range map[string]map[string]any{"content_entity": meta, "file": fileRow} {
		if got, ok := m["resource_count"].(int); !ok || got != 3 {
			t.Errorf("%s resource_count = %#v, want 3", label, m["resource_count"])
		}
		if got := m["resource_names"]; got != wantNames {
			t.Errorf("%s resource_names = %#v, want %q", label, got, wantNames)
		}
		if got := m["resource_source"]; got != "inline_and_in_repo_kcl" {
			t.Errorf("%s resource_source = %#v, want %q", label, got, "inline_and_in_repo_kcl")
		}
		if _, hasDrift := m["kcl_version_drift"]; hasDrift {
			t.Errorf("%s unexpectedly set kcl_version_drift for v0.0.4 vs 0.0.4: %#v", label, m["kcl_version_drift"])
		}
	}
}

func TestStreamFactsColocatedKCLFailsClosedOnMismatchMissingAndSymlinkEscape(t *testing.T) {
	t.Parallel()

	t.Run("package name mismatch leaves resource_count at 0", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitCmd(t, dir, "init", "-b", "main")
		writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: queue-v1alpha1
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-queue:v1.0.0
`)
		writeFile(t, dir, "kcl/kcl.mod", "[package]\nname = \"unrelated-module\"\nversion = \"1.0.0\"\n")
		writeFile(t, dir, "kcl/main.k", `_q = { "krm.kcl.dev/composition-resource-name" = "wrong-queue" }`)

		_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, nil)
		meta, _ := entity["entity_metadata"].(map[string]any)
		for label, m := range map[string]map[string]any{"content_entity": meta, "file": fileRow} {
			if got, ok := m["resource_count"].(int); !ok || got != 0 {
				t.Errorf("%s resource_count = %#v, want 0", label, m["resource_count"])
			}
			if _, present := m["resource_source"]; present {
				t.Errorf("%s unexpectedly set resource_source: %#v", label, m["resource_source"])
			}
		}
	})

	t.Run("missing kcl.mod leaves resource_count at 0", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitCmd(t, dir, "init", "-b", "main")
		writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: nomod-v1alpha1
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-nomod:v1.0.0
`)
		writeFile(t, dir, "kcl/main.k", `_r = { "krm.kcl.dev/composition-resource-name" = "should-not-resolve" }`)

		_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, nil)
		meta, _ := entity["entity_metadata"].(map[string]any)
		if got, ok := meta["resource_count"].(int); !ok || got != 0 {
			t.Errorf("content_entity resource_count = %#v, want 0", meta["resource_count"])
		}
		if got, ok := fileRow["resource_count"].(int); !ok || got != 0 {
			t.Errorf("file resource_count = %#v, want 0", fileRow["resource_count"])
		}
	})

	t.Run("symlink escaping repository root fails closed", func(t *testing.T) {
		t.Parallel()
		outside := t.TempDir()
		writeFile(t, outside, "kcl.mod", "[package]\nname = \"escape-mod\"\nversion = \"1.0.0\"\n")
		writeFile(t, outside, "main.k", `_r = { "krm.kcl.dev/composition-resource-name" = "escaped-resource" }`)

		dir := t.TempDir()
		runGitCmd(t, dir, "init", "-b", "main")
		writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: escape-v1alpha1
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-escape-mod:v1.0.0
`)
		if err := os.Symlink(outside, filepath.Join(dir, "kcl")); err != nil {
			t.Fatalf("os.Symlink: %v", err)
		}

		_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, nil)
		meta, _ := entity["entity_metadata"].(map[string]any)
		if got, ok := meta["resource_count"].(int); !ok || got != 0 {
			t.Errorf("content_entity resource_count = %#v, want 0", meta["resource_count"])
		}
		if got, ok := fileRow["resource_count"].(int); !ok || got != 0 {
			t.Errorf("file resource_count = %#v, want 0", fileRow["resource_count"])
		}
	})

	t.Run("matching kcl.mod with dynamic-only resource names fails closed without drift or source", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		runGitCmd(t, dir, "init", "-b", "main")
		writeFile(t, dir, "composition.yaml", `apiVersion: apiextensions.crossplane.io/v1
kind: Composition
metadata:
  name: dyn-only-v1alpha1
spec:
  mode: Pipeline
  pipeline:
    - step: render
      functionRef:
        name: function-kcl
      input:
        kind: KCLInput
        spec:
          source: oci://registry.example.org/platform/kcl-dyn-only:v0.0.1
`)
		writeFile(t, dir, "kcl/kcl.mod", "[package]\nname = \"dyn-only\"\nversion = \"v0.0.9\"\n")
		writeFile(t, dir, "kcl/main.k", `_d = { "krm.kcl.dev/composition-resource-name" = "item-${i}" }`)

		_, entity, fileRow := runCrossplaneSnapshotAndStream(t, dir, nil)
		meta, _ := entity["entity_metadata"].(map[string]any)
		for label, m := range map[string]map[string]any{"content_entity": meta, "file": fileRow} {
			if got, ok := m["resource_count"].(int); !ok || got != 0 {
				t.Errorf("%s resource_count = %#v, want 0", label, m["resource_count"])
			}
			if _, present := m["resource_source"]; present {
				t.Errorf("%s unexpectedly set resource_source: %#v", label, m["resource_source"])
			}
			if _, present := m["kcl_version_drift"]; present {
				t.Errorf("%s unexpectedly set kcl_version_drift: %#v", label, m["kcl_version_drift"])
			}
		}
	})
}
