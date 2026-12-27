// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import "testing"

func TestDecodeRequestConfigExactResolutionFields(t *testing.T) {
	// Env fallback reads the process environment, so these cases control
	// it explicitly and must not run in parallel.
	t.Setenv("ESHU_SCIP_ARTIFACT_PATHS", "")
	t.Setenv("ESHU_GO_TYPES_ENABLED", "")

	cfg, err := DecodeRequestConfig(map[string]any{
		"repo_path":           "/srv/repo",
		"scip_artifact_paths": []any{"ci/index.scip", " /abs/other.scip "},
		"go_types_enabled":    false,
	})
	if err != nil {
		t.Fatalf("DecodeRequestConfig: %v", err)
	}
	if len(cfg.SCIPArtifactPaths) != 2 || cfg.SCIPArtifactPaths[0] != "ci/index.scip" ||
		cfg.SCIPArtifactPaths[1] != "/abs/other.scip" {
		t.Fatalf("SCIPArtifactPaths = %v", cfg.SCIPArtifactPaths)
	}
	if cfg.GoTypesEnabled == nil || *cfg.GoTypesEnabled {
		t.Fatalf("GoTypesEnabled = %v, want explicit false", cfg.GoTypesEnabled)
	}
	if cfg.GoTypesEnabledOrDefault() {
		t.Fatal("explicit false must disable go/types")
	}

	absent, err := DecodeRequestConfig(map[string]any{"repo_path": "/srv/repo"})
	if err != nil {
		t.Fatalf("DecodeRequestConfig absent: %v", err)
	}
	if absent.GoTypesEnabled != nil {
		t.Fatalf("absent GoTypesEnabled = %v, want nil", absent.GoTypesEnabled)
	}
	if !absent.GoTypesEnabledOrDefault() {
		t.Fatal("absent go_types_enabled must default to enabled")
	}
	if len(absent.SCIPArtifactPaths) != 0 {
		t.Fatalf("absent paths = %v, want none", absent.SCIPArtifactPaths)
	}

	// CSV is an env-var-only form: a bare string in Request.Config is
	// not a []string and must not decode as paths.
	ignored, err := DecodeRequestConfig(map[string]any{
		"repo_path":           "/srv/repo",
		"scip_artifact_paths": "a.scip,b.scip",
	})
	if err != nil {
		t.Fatalf("DecodeRequestConfig csv string: %v", err)
	}
	if len(ignored.SCIPArtifactPaths) != 0 {
		t.Fatalf("bare CSV string must not decode, got %v", ignored.SCIPArtifactPaths)
	}
}

func TestDecodeRequestConfigExactResolutionEnvFallback(t *testing.T) {
	t.Setenv("ESHU_SCIP_ARTIFACT_PATHS", " one.scip ,two.scip,,")
	t.Setenv("ESHU_GO_TYPES_ENABLED", "false")
	cfg, err := DecodeRequestConfig(map[string]any{"repo_path": "/srv/repo"})
	if err != nil {
		t.Fatalf("DecodeRequestConfig: %v", err)
	}
	if len(cfg.SCIPArtifactPaths) != 2 || cfg.SCIPArtifactPaths[0] != "one.scip" ||
		cfg.SCIPArtifactPaths[1] != "two.scip" {
		t.Fatalf("env SCIPArtifactPaths = %v", cfg.SCIPArtifactPaths)
	}
	if cfg.GoTypesEnabled == nil || *cfg.GoTypesEnabled {
		t.Fatalf("env GoTypesEnabled = %v, want false", cfg.GoTypesEnabled)
	}

	// Explicit Request.Config values win over the env fallback.
	t.Setenv("ESHU_GO_TYPES_ENABLED", "false")
	cfg, err = DecodeRequestConfig(map[string]any{
		"repo_path":        "/srv/repo",
		"go_types_enabled": true,
	})
	if err != nil {
		t.Fatalf("DecodeRequestConfig explicit: %v", err)
	}
	if cfg.GoTypesEnabled == nil || !*cfg.GoTypesEnabled {
		t.Fatalf("explicit GoTypesEnabled = %v, want true", cfg.GoTypesEnabled)
	}
}
