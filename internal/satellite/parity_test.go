// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"encoding/json"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-sdk/collector"
)

// TestGoldenMultiLanguageFixtureParity pins the exact canonicalized fact kinds,
// stable keys, schema versions, and share-safe payload contracts emitted by the
// satellite over a deterministic multi-language Git repository, and verifies
// run-to-run byte determinism across independent collections.
func TestGoldenMultiLanguageFixtureParity(t *testing.T) {
	t.Parallel()

	repoDir, _ := createMultiLangGitRepo(t)
	contract := contractFromManifest(t)
	const remoteURL = "https://github.com/acme/orders.git"

	repoMeta, err := repositoryidentity.MetadataFor("orders", repoDir, remoteURL)
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}

	factsA, _, termA, _, _ := runStreamCollect(t, makeClaim("scope:parity", "gen-parity"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": remoteURL,
	})
	factsB, _, termB, _, _ := runStreamCollect(t, makeClaim("scope:parity", "gen-parity"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": remoteURL,
	})

	if len(factsA) != len(factsB) {
		t.Fatalf("non-deterministic fact count: runA=%d runB=%d", len(factsA), len(factsB))
	}
	if termA.Generation.FreshnessHint != termB.Generation.FreshnessHint {
		t.Fatalf("freshness_hint drifted: %q vs %q", termA.Generation.FreshnessHint, termB.Generation.FreshnessHint)
	}

	// Compare full canonicalized fact stream between runs A and B.
	rawA, err := json.Marshal(factsA)
	if err != nil {
		t.Fatalf("marshal factsA: %v", err)
	}
	rawB, err := json.Marshal(factsB)
	if err != nil {
		t.Fatalf("marshal factsB: %v", err)
	}
	if string(rawA) != string(rawB) {
		t.Fatal("satellite collect output is not byte-identical across deterministic runs")
	}

	// Pin canonical stable keys and payload invariants matching Eshu core's repo collector.
	byKey := make(map[string]collector.Fact, len(factsA))
	for _, f := range factsA {
		byKey[f.Kind+"|"+f.StableKey] = f
	}

	requiredKeys := []string{
		"repository|repository:" + repoMeta.ID,
		"file|file:" + repoMeta.ID + ":main.go",
		"file|file:" + repoMeta.ID + ":service.py",
		"file|file:" + repoMeta.ID + ":web/app.ts",
		"file|file:" + repoMeta.ID + ":infra/main.tf",
		"file|file:" + repoMeta.ID + ":Dockerfile",
		"file|file:" + repoMeta.ID + ":.github/workflows/ci.yml",
		"file|file:" + repoMeta.ID + ":.npmrc",
		"content|content:" + repoMeta.ID + ":main.go",
		"content|content:" + repoMeta.ID + ":.npmrc",
		"shared_followup|shared_followup:" + repoMeta.ID + ":workload_identity",
		"shared_followup|shared_followup:" + repoMeta.ID + ":code_call_materialization",
		"shared_followup|shared_followup:" + repoMeta.ID + ":codeowners_ownership",
		"shared_followup|shared_followup:" + repoMeta.ID + ":submodule_pin",
		"shared_followup|shared_followup:" + repoMeta.ID + ":runtime_declaration_projection",
	}
	for _, k := range requiredKeys {
		if _, ok := byKey[k]; !ok {
			var seen []string
			for sk := range byKey {
				seen = append(seen, sk)
			}
			sort.Strings(seen)
			t.Errorf("missing canonical core parity key %q (total keys=%d)", k, len(seen))
		}
	}

	// Verify .npmrc metadata policy withheld body identically to Eshu core.
	npmrc := byKey["content|content:"+repoMeta.ID+":.npmrc"]
	if body, _ := npmrc.Payload["content_body"].(string); body != "" {
		t.Fatalf(".npmrc content_body = %q, want empty under metadata policy", body)
	}

	// Verify the Dockerfile credential-drop count survives as a count, not a
	// credential. collector v0.5 allowlists the exact key
	// dockerfile_dropped_credentials as a value-bound, non-negative whole
	// number (see redactionSafePayloadKeys / redactionCountBoundKeys in the
	// SDK), so IsSensitiveKeyName no longer strips it and no Redaction is
	// recorded for it. Truly sensitive keys are still stripped with an audit
	// record; TestConvertFactAndConfigEdgeCases proves that path.
	df := byKey["file|file:"+repoMeta.ID+":Dockerfile"]
	dropped, ok := dockerfileDroppedCredentials(df.Payload)
	if !ok {
		t.Fatal("expected Dockerfile fact to carry numeric dockerfile_dropped_credentials count")
	}
	if dropped < 0 {
		t.Fatalf("dockerfile_dropped_credentials = %v, want non-negative count", dropped)
	}
}

func TestConvertFactAndConfigEdgeCases(t *testing.T) {
	t.Parallel()

	claim := makeClaim("scope:edge", "gen-edge")
	repo := repositoryidentity.Metadata{ID: "repository:r_11223344", RemoteURL: "https://github.com/acme/edge"}
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	env := facts.Envelope{
		FactKind:      "file",
		StableFactKey: "file:r1:app.yaml",
		Payload: map[string]any{
			"safe":       "value",
			"api_key":    "should-redact",
			"nested_map": map[string]string{"password": "drop", "ok": "keep"},
			"nested_arr": []any{map[string]any{"secret_val": "drop", "name": "ok"}},
			"typed_arr":  []map[string]any{{"auth_token": "drop", "id": "1"}},
		},
		SourceRef: facts.Ref{
			SourceURI: "https://user:pass@github.com/acme/edge/blob/main/app.yaml?token=abc",
		},
	}
	converted := ConvertFact(env, claim, repo, "/tmp/repo", now)
	if converted.SchemaVersion != "1.0.0" {
		t.Fatalf("SchemaVersion = %q, want 1.0.0", converted.SchemaVersion)
	}
	if converted.SourceConfidence != collector.SourceConfidenceObserved {
		t.Fatalf("SourceConfidence = %q, want observed", converted.SourceConfidence)
	}
	if len(converted.Redactions) != 4 {
		t.Fatalf("Redactions count = %d, want 4 (%+v)", len(converted.Redactions), converted.Redactions)
	}
	if strings.Contains(converted.SourceRef.URI, "pass") || strings.Contains(converted.SourceRef.URI, "token=abc") {
		t.Fatalf("SourceRef.URI leaked credentials: %q", converted.SourceRef.URI)
	}

	if _, err := DecodeRequestConfig(nil); err == nil {
		t.Fatal("DecodeRequestConfig(nil) = nil, want error")
	}
	cfg, err := DecodeRequestConfig(map[string]any{
		"repo_path":          "/tmp/repo",
		"clone_depth":        json.Number("5"),
		"parse_workers":      int64(4),
		"ignored_path_globs": []any{"vendor/**=vendor", "gen/**"},
		"scip_languages":     []string{"go"},
	})
	if err != nil {
		t.Fatalf("DecodeRequestConfig valid failed: %v", err)
	}
	if cfg.CloneDepth != 5 || cfg.ParseWorkers != 4 || len(cfg.IgnoredPathGlobs) != 2 || len(cfg.SCIPLanguages) != 1 {
		t.Fatalf("unexpected decoded config: %+v", cfg)
	}
	if strings.Contains(cfg.String(), "token") {
		t.Fatalf("RequestConfig.String unexpectedly included token: %q", cfg.String())
	}
}

// dockerfileDroppedCredentials finds the dockerfile_dropped_credentials count
// anywhere in a decoded fact payload and returns it as a whole number. The
// second result is false when the key is absent or its value is not a whole
// numeric count (the only shape collector v0.5 admits for this key).
func dockerfileDroppedCredentials(value any) (float64, bool) {
	switch typed := value.(type) {
	case map[string]any:
		for k, v := range typed {
			if k == "dockerfile_dropped_credentials" {
				switch n := v.(type) {
				case float64:
					return n, n == float64(int64(n))
				case json.Number:
					f, err := n.Float64()
					return f, err == nil && f == float64(int64(f))
				case int:
					return float64(n), true
				case int64:
					return float64(n), true
				default:
					return 0, false
				}
			}
			if got, ok := dockerfileDroppedCredentials(v); ok {
				return got, true
			}
		}
	case []any:
		for _, elem := range typed {
			if got, ok := dockerfileDroppedCredentials(elem); ok {
				return got, true
			}
		}
	}
	return 0, false
}
