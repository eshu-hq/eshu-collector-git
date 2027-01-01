// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit

import (
	"bytes"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/conformance"
	"github.com/eshu-hq/eshu-sdk/collector/seed"
	"gopkg.in/yaml.v3"
)

func TestManifestMatchesEmbeddedAndIsSeedable(t *testing.T) {
	t.Parallel()

	onDisk, err := os.ReadFile("manifest.yaml")
	if err != nil {
		t.Fatalf("read manifest.yaml: %v", err)
	}
	if !bytes.Equal(onDisk, ManifestYAML) {
		t.Fatal("embedded ManifestYAML differs from manifest.yaml on disk")
	}

	var doc struct {
		Metadata struct {
			ID      string `yaml:"id"`
			Version string `yaml:"version"`
		} `yaml:"metadata"`
		Spec struct {
			CompatibleCore string   `yaml:"compatibleCore"`
			CollectorKinds []string `yaml:"collectorKinds"`
			Runtime        struct {
				SDKProtocol string `yaml:"sdkProtocol"`
			} `yaml:"runtime"`
			Artifacts []struct {
				Platform string `yaml:"platform"`
				Image    string `yaml:"image"`
			} `yaml:"artifacts"`
			ConsumerContracts struct {
				Reducer struct {
					Phases []string `yaml:"phases"`
				} `yaml:"reducer"`
			} `yaml:"consumerContracts"`
			EmittedFacts []struct {
				Kind string `yaml:"kind"`
			} `yaml:"emittedFacts"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(ManifestYAML, &doc); err != nil {
		t.Fatalf("unmarshal manifest.yaml: %v", err)
	}
	if doc.Metadata.ID != "dev.eshu.collector.git" {
		t.Fatalf("metadata.id = %q, want dev.eshu.collector.git", doc.Metadata.ID)
	}
	if doc.Metadata.Version != "0.3.6" {
		t.Fatalf("metadata.version = %q, want 0.3.6", doc.Metadata.Version)
	}
	if len(doc.Spec.CollectorKinds) != 1 || doc.Spec.CollectorKinds[0] != "git" {
		t.Fatalf("spec.collectorKinds = %v, want [git]", doc.Spec.CollectorKinds)
	}
	if doc.Spec.Runtime.SDKProtocol != collector.ProtocolVersionV1Alpha4 {
		t.Fatalf("spec.runtime.sdkProtocol = %q, want %q", doc.Spec.Runtime.SDKProtocol, collector.ProtocolVersionV1Alpha4)
	}
	if got, want := doc.Spec.CompatibleCore, ">=0.1.1 <0.2.0"; got != want {
		t.Fatalf("spec.compatibleCore = %q, want %q", got, want)
	}
	digestRef := regexp.MustCompile(`^ghcr\.io/eshu-hq/eshu-collector-git@sha256:[0-9a-f]{64}$`)
	if len(doc.Spec.Artifacts) != 2 {
		t.Fatalf("spec.artifacts = %+v, want exactly one entry per platform", doc.Spec.Artifacts)
	}
	for i, wantPlatform := range []string{"linux/amd64", "linux/arm64"} {
		artifact := doc.Spec.Artifacts[i]
		if artifact.Platform != wantPlatform {
			t.Fatalf("spec.artifacts[%d].platform = %q, want %q", i, artifact.Platform, wantPlatform)
		}
		if !digestRef.MatchString(artifact.Image) {
			t.Fatalf("spec.artifacts[%d].image = %q, want ghcr.io/eshu-hq/eshu-collector-git@sha256:<64 lowercase hex>", i, artifact.Image)
		}
		if strings.HasSuffix(artifact.Image, "@sha256:"+strings.Repeat("0", 64)) {
			t.Fatalf("spec.artifacts[%d].image = %q still carries the all-zero placeholder digest", i, artifact.Image)
		}
	}
	wantPhases := []string{
		"ci_cd_run_correlation",
		"code_graph_projection",
		"codeowners_ownership",
		"config_state_drift",
		"documentation_materialization",
		"observability_coverage_correlation",
		"runtime_declaration_projection",
		"service_catalog_correlation",
		"submodule_pin",
	}
	if !slices.Equal(doc.Spec.ConsumerContracts.Reducer.Phases, wantPhases) {
		t.Fatalf("spec.consumerContracts.reducer.phases = %v, want %v", doc.Spec.ConsumerContracts.Reducer.Phases, wantPhases)
	}
	var sdkManifest conformance.Manifest
	if err := yaml.Unmarshal(ManifestYAML, &sdkManifest); err != nil {
		t.Fatalf("unmarshal manifest.yaml into SDK conformance.Manifest: %v", err)
	}
	if !slices.Equal(sdkManifest.Spec.ConsumerContracts.Reducer.Phases, wantPhases) {
		t.Fatalf("SDK conformance.Manifest reducer phases = %v, want %v", sdkManifest.Spec.ConsumerContracts.Reducer.Phases, wantPhases)
	}
	if len(doc.Spec.EmittedFacts) < 30 {
		t.Fatalf("spec.emittedFacts count = %d, want >= 30", len(doc.Spec.EmittedFacts))
	}

	// The manifest declares one digest-pinned image per platform, so the SDK
	// single-image stamp cannot apply: it must fail closed with the typed
	// ErrManifestImage instead of rewriting only one platform, and an empty
	// reference must hand the manifest back unchanged.
	const sampleRef = "ghcr.io/eshu-hq/eshu-collector-git@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if _, err := seed.ManifestFor(ManifestYAML, sampleRef); !errors.Is(err, seed.ErrManifestImage) {
		t.Fatalf("seed.ManifestFor(two artifacts, ref) error = %v, want seed.ErrManifestImage", err)
	}
	unchanged, err := seed.ManifestFor(ManifestYAML, "")
	if err != nil {
		t.Fatalf("seed.ManifestFor(empty ref) failed: %v", err)
	}
	if !bytes.Equal(unchanged, ManifestYAML) {
		t.Fatal("seed.ManifestFor with an empty ref changed the manifest")
	}
}

func TestManifestCoversAllSupportedFactKindsAndDoctruthDerivedConfidence(t *testing.T) {
	t.Parallel()

	var doc struct {
		Spec struct {
			EmittedFacts []struct {
				Kind             string                       `yaml:"kind"`
				SchemaVersions   []string                     `yaml:"schemaVersions"`
				SourceConfidence []collector.SourceConfidence `yaml:"sourceConfidence"`
			} `yaml:"emittedFacts"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(ManifestYAML, &doc); err != nil {
		t.Fatalf("unmarshal manifest.yaml: %v", err)
	}

	supported := facts.SupportedSchemaVersions()
	manifestByKind := make(map[string]struct {
		versions   []string
		confidence []collector.SourceConfidence
	}, len(doc.Spec.EmittedFacts))
	for _, entry := range doc.Spec.EmittedFacts {
		if _, dup := manifestByKind[entry.Kind]; dup {
			t.Fatalf("duplicate manifest emittedFacts kind %q", entry.Kind)
		}
		manifestByKind[entry.Kind] = struct {
			versions   []string
			confidence []collector.SourceConfidence
		}{versions: entry.SchemaVersions, confidence: entry.SourceConfidence}
	}

	for kind, wantVer := range supported {
		got, ok := manifestByKind[kind]
		if !ok {
			t.Errorf("manifest.yaml missing emitted fact kind %q (version %s)", kind, wantVer)
			continue
		}
		if !slices.Contains(got.versions, wantVer) {
			t.Errorf("manifest.yaml kind %q schemaVersions = %v, want %q", kind, got.versions, wantVer)
		}
	}
	for kind := range manifestByKind {
		if _, ok := supported[kind]; !ok {
			t.Errorf("manifest.yaml declares unknown fact kind %q not in facts.SupportedSchemaVersions()", kind)
		}
	}

	doctruthDerivedKinds := []string{
		"documentation_entity_mention",
		"documentation_claim_candidate",
		"documentation_finding",
		"documentation_evidence_packet",
	}
	for _, kind := range doctruthDerivedKinds {
		got, ok := manifestByKind[kind]
		if !ok {
			t.Errorf("manifest.yaml missing doctruth kind %q", kind)
			continue
		}
		if !slices.Contains(got.confidence, collector.SourceConfidenceDerived) {
			t.Errorf("manifest.yaml kind %q sourceConfidence = %v, must include %q", kind, got.confidence, collector.SourceConfidenceDerived)
		}
	}
}
