// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package collectorgit

import (
	"bytes"
	"os"
	"testing"

	"github.com/eshu-hq/eshu-sdk/collector"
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
			CollectorKinds []string `yaml:"collectorKinds"`
			Runtime        struct {
				SDKProtocol string `yaml:"sdkProtocol"`
			} `yaml:"runtime"`
			Artifacts []struct {
				Platform string `yaml:"platform"`
				Image    string `yaml:"image"`
			} `yaml:"artifacts"`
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
	if doc.Metadata.Version != "0.1.0" {
		t.Fatalf("metadata.version = %q, want 0.1.0", doc.Metadata.Version)
	}
	if len(doc.Spec.CollectorKinds) != 1 || doc.Spec.CollectorKinds[0] != "git" {
		t.Fatalf("spec.collectorKinds = %v, want [git]", doc.Spec.CollectorKinds)
	}
	if doc.Spec.Runtime.SDKProtocol != collector.ProtocolVersionV1Alpha4 {
		t.Fatalf("spec.runtime.sdkProtocol = %q, want %q", doc.Spec.Runtime.SDKProtocol, collector.ProtocolVersionV1Alpha4)
	}
	if len(doc.Spec.Artifacts) != 1 || doc.Spec.Artifacts[0].Platform != "linux/amd64,linux/arm64" {
		t.Fatalf("spec.artifacts = %+v, want single multi-arch linux/amd64,linux/arm64 index entry", doc.Spec.Artifacts)
	}
	if len(doc.Spec.EmittedFacts) < 30 {
		t.Fatalf("spec.emittedFacts count = %d, want >= 30", len(doc.Spec.EmittedFacts))
	}

	const sampleRef = "ghcr.io/eshu-hq/eshu-collector-git@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	stamped, err := seed.ManifestFor(ManifestYAML, sampleRef)
	if err != nil {
		t.Fatalf("seed.ManifestFor failed: %v", err)
	}
	if !bytes.Contains(stamped, []byte(sampleRef)) {
		t.Fatal("stamped manifest does not contain image ref")
	}
}
