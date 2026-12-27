// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package tfstate_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/tfstate"
	"github.com/eshu-hq/eshu-parser"
)

// parseBackendsThroughRealParser parses one file through the real
// eshu-parser engine and returns its terraform_backends rows.
func parseBackendsThroughRealParser(t *testing.T, name, body string) []map[string]any {
	t.Helper()
	dir := t.TempDir()
	filePath := filepath.Join(dir, name)
	if err := os.WriteFile(filePath, []byte(body), 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}
	engine, err := parser.DefaultEngine()
	if err != nil {
		t.Fatalf("DefaultEngine: %v", err)
	}
	parsed, err := engine.ParsePath(dir, filePath, false, parser.Options{})
	if err != nil {
		t.Fatalf("ParsePath(%s): %v", name, err)
	}
	backends, _ := parsed["terraform_backends"].([]map[string]any)
	return backends
}

func candidatesByLocator(result tfstate.BackendConfigResult) map[string]tfstate.DiscoveryCandidate {
	out := map[string]tfstate.DiscoveryCandidate{}
	for _, candidate := range result.Candidates {
		out[candidate.State.Locator] = candidate
	}
	return out
}

// TestEvaluateBackendConfigModernBackendsThroughRealParser proves the
// modern backends parser v0.2.0 emits (s3 use_lockfile, gcs, azurerm,
// remote, cloud) become exact discovery candidates with the locator
// shapes eshu-collector-terraform-state v0.2.0 reads.
func TestEvaluateBackendConfigModernBackendsThroughRealParser(t *testing.T) {
	t.Parallel()

	backends := parseBackendsThroughRealParser(t, "backend.tofu", `
terraform {
  backend "s3" {
    bucket       = "tf-state-prod"
    key          = "apps/api/terraform.tfstate"
    region       = "us-east-1"
    use_lockfile = true
  }
}
terraform {
  backend "gcs" {
    bucket = "tf-state-gcp"
    prefix = "apps/api"
  }
}
terraform {
  backend "azurerm" {
    storage_account_name = "tfstateprod01"
    container_name       = "tfstate"
    key                  = "apps/api/terraform.tfstate"
    use_azuread_auth     = true
  }
}
terraform {
  backend "remote" {
    hostname     = "app.terraform.io"
    organization = "acme-org"
    workspaces {
      name = "prod-api"
    }
  }
}
terraform {
  cloud {
    organization = "acme-org"
    hostname     = "app.terraform.io"
    workspaces {
      name = "prod-web"
    }
  }
}
`)
	if got, want := len(backends), 5; got != want {
		t.Fatalf("terraform_backends rows = %d, want %d: %#v", got, want, backends)
	}

	result := tfstate.EvaluateBackendConfig("platform-infra", tfstate.BackendConfigContext{
		Backends: backends,
	})
	if len(result.Warnings) != 0 {
		t.Fatalf("Warnings = %#v, want none", result.Warnings)
	}
	got := candidatesByLocator(result)
	want := map[string]tfstate.BackendKind{
		"s3://tf-state-prod/apps/api/terraform.tfstate":              tfstate.BackendS3,
		"gs://tf-state-gcp/apps/api/default.tfstate":                 tfstate.BackendGCS,
		"azurerm://tfstateprod01/tfstate/apps/api/terraform.tfstate": tfstate.BackendAzureRM,
		"tfe://app.terraform.io/acme-org/prod-api":                   tfstate.BackendRemote,
		"tfe://app.terraform.io/acme-org/prod-web":                   tfstate.BackendRemote,
	}
	if len(got) != len(want) {
		t.Fatalf("Candidates = %#v, want locators %v", result.Candidates, want)
	}
	for locator, kind := range want {
		candidate, ok := got[locator]
		if !ok {
			t.Errorf("missing candidate %q", locator)
			continue
		}
		if candidate.State.BackendKind != kind {
			t.Errorf("candidate %q kind = %q, want %q", locator, candidate.State.BackendKind, kind)
		}
		if err := candidate.Validate(); err != nil {
			t.Errorf("candidate %q Validate() = %v, want nil", locator, err)
		}
	}
}

// TestEvaluateBackendConfigModernBackendsFromJSONSyntax proves backends
// declared in .tf.json / .tofu.json syntax reach the same candidates.
func TestEvaluateBackendConfigModernBackendsFromJSONSyntax(t *testing.T) {
	t.Parallel()

	for _, name := range []string{"backend.tf.json", "backend.tofu.json"} {
		name := name
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			backends := parseBackendsThroughRealParser(t, name, `{
  "terraform": {"backend": {"gcs": {"bucket": "json-gcp", "prefix": "env/prod"}}}
}`)
			result := tfstate.EvaluateBackendConfig("platform-infra", tfstate.BackendConfigContext{Backends: backends})
			got := candidatesByLocator(result)
			if _, ok := got["gs://json-gcp/env/prod/default.tfstate"]; !ok {
				t.Fatalf("Candidates = %#v, want gs://json-gcp/env/prod/default.tfstate", result.Candidates)
			}
		})
	}
}

// TestEvaluateBackendConfigModernBackendUnresolvedWarns proves a present
// but unresolved modern-backend attribute yields a warning, not a
// guessed candidate.
func TestEvaluateBackendConfigModernBackendUnresolvedWarns(t *testing.T) {
	t.Parallel()

	backends := parseBackendsThroughRealParser(t, "backend.tf", `
terraform {
  backend "azurerm" {
    storage_account_name = var.acct
    container_name       = "tfstate"
    key                  = "apps/api/terraform.tfstate"
  }
}
terraform {
  backend "remote" {
    organization = "acme-org"
    workspaces {
      prefix = "app-"
    }
  }
}
`)
	result := tfstate.EvaluateBackendConfig("platform-infra", tfstate.BackendConfigContext{Backends: backends})
	if len(result.Candidates) != 0 {
		t.Fatalf("Candidates = %#v, want none", result.Candidates)
	}
	var warnings []string
	for _, warning := range result.Warnings {
		warnings = append(warnings, warning.BackendKind+"/"+warning.AttributeName)
	}
	joined := strings.Join(warnings, ",")
	if !strings.Contains(joined, "azurerm/storage_account_name") {
		t.Fatalf("Warnings = %v, want azurerm/storage_account_name", warnings)
	}
}

// TestModernBackendSeedsResolve proves operator seeds for the modern
// backends resolve through DiscoveryResolver with exact locators.
func TestModernBackendSeedsResolve(t *testing.T) {
	t.Parallel()

	resolver := tfstate.DiscoveryResolver{
		Config: tfstate.DiscoveryConfig{
			Seeds: []tfstate.DiscoverySeed{
				{Kind: tfstate.BackendGCS, Bucket: "seed-gcp", Key: "apps/api/default.tfstate"},
				{Kind: tfstate.BackendAzureRM, StorageAccountName: "tfstateprod01", ContainerName: "tfstate", Key: "apps/api/terraform.tfstate"},
				{Kind: tfstate.BackendRemote, Hostname: "app.terraform.io", Organization: "acme-org", Workspace: "prod-api"},
			},
		},
	}
	candidates, err := resolver.Resolve(t.Context())
	if err != nil {
		t.Fatalf("Resolve() = %v, want nil", err)
	}
	got := map[string]bool{}
	for _, candidate := range candidates {
		got[candidate.State.Locator] = true
	}
	for _, want := range []string{
		"gs://seed-gcp/apps/api/default.tfstate",
		"azurerm://tfstateprod01/tfstate/apps/api/terraform.tfstate",
		"tfe://app.terraform.io/acme-org/prod-api",
	} {
		if !got[want] {
			t.Errorf("missing seed candidate %q in %#v", want, candidates)
		}
	}
}

// TestParseDiscoveryConfigModernBackendSeeds proves the JSON discovery
// config carries modern-backend seed and filter fields, with cloud
// normalized to remote.
func TestParseDiscoveryConfigModernBackendSeeds(t *testing.T) {
	t.Parallel()

	config, err := tfstate.ParseDiscoveryConfig(`{
  "discovery": {
    "backend_filters": [{
      "backend_kind": "cloud",
      "hostname": "app.terraform.io",
      "organization": "acme-org",
      "workspace": "prod-api"
    }],
    "seeds": [{
      "kind": "gcs",
      "bucket": "seed-gcp",
      "prefix": "apps/api",
      "key": "default.tfstate"
    }, {
      "kind": "azurerm",
      "storage_account_name": "tfstateprod01",
      "container_name": "tfstate",
      "key": "apps/api/terraform.tfstate"
    }]
  }
}`)
	if err != nil {
		t.Fatalf("ParseDiscoveryConfig() = %v, want nil", err)
	}
	if len(config.BackendFilters) != 1 || config.BackendFilters[0].BackendKind != tfstate.BackendRemote {
		t.Fatalf("BackendFilters = %#v, want one remote filter", config.BackendFilters)
	}
	if got := config.BackendFilters[0]; got.Hostname != "app.terraform.io" || got.Organization != "acme-org" || got.Workspace != "prod-api" {
		t.Fatalf("BackendFilters[0] = %#v, want hostname/organization/workspace carried", got)
	}
	if len(config.Seeds) != 2 {
		t.Fatalf("Seeds = %#v, want 2", config.Seeds)
	}
	if got := config.Seeds[0]; got.Kind != tfstate.BackendGCS || got.Prefix != "apps/api" || got.Key != "default.tfstate" {
		t.Fatalf("Seeds[0] = %#v, want gcs seed with prefix and key", got)
	}
	if got := config.Seeds[1]; got.Kind != tfstate.BackendAzureRM || got.StorageAccountName != "tfstateprod01" || got.ContainerName != "tfstate" {
		t.Fatalf("Seeds[1] = %#v, want azurerm seed with account and container", got)
	}
}

// TestTerragruntModernBackendCandidate proves Terragrunt remote_state
// rows resolve to modern-backend candidates, not only s3/local.
func TestTerragruntModernBackendCandidate(t *testing.T) {
	t.Parallel()

	candidate, ok := tfstate.TerragruntRemoteStateCandidate("platform-infra", "", map[string]any{
		"backend_kind":      "gcs",
		"bucket":            "tg-gcp",
		"bucket_is_literal": true,
		"prefix":            "apps/api",
		"prefix_is_literal": true,
	})
	if !ok {
		t.Fatal("TerragruntRemoteStateCandidate(gcs) ok = false, want true")
	}
	if got, want := candidate.State.Locator, "gs://tg-gcp/apps/api/default.tfstate"; got != want {
		t.Fatalf("Locator = %q, want %q", got, want)
	}
	if got, want := candidate.State.BackendKind, tfstate.BackendGCS; got != want {
		t.Fatalf("BackendKind = %q, want %q", got, want)
	}
}
