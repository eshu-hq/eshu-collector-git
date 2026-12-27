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
  backend "gcs" {
    bucket = var.bucket
    prefix = var.prefix
  }
}
terraform {
  backend "remote" {
    hostname     = var.host
    organization = "acme-org"
    workspaces {
      name = "prod-api"
    }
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
	for _, want := range []string{
		"azurerm/storage_account_name", "gcs/bucket", "gcs/prefix",
		"remote/hostname", "remote/workspace_prefix",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("Warnings = %v, want %q", warnings, want)
		}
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

func litRow(kind string, kv map[string]string) map[string]any {
	row := map[string]any{"backend_kind": kind}
	for k, v := range kv {
		row[k] = v
		row[k+"_is_literal"] = true
	}
	return row
}

func evalOne(t *testing.T, row map[string]any) (string, bool) {
	t.Helper()
	r := tfstate.EvaluateBackendConfig("repo", tfstate.BackendConfigContext{Backends: []map[string]any{row}})
	if len(r.Candidates) == 0 {
		return "", false
	}
	if err := r.Candidates[0].Validate(); err != nil {
		t.Fatalf("Validate() = %v for %q", err, r.Candidates[0].State.Locator)
	}
	return r.Candidates[0].State.Locator, true
}

func TestGCSDefaultPrefixRegression(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		kv   map[string]string
		want string
	}{
		{"omitted", map[string]string{"bucket": "bkt"}, "gs://bkt/default.tfstate"},
		{"empty", map[string]string{"bucket": "bkt", "prefix": ""}, "gs://bkt/default.tfstate"},
		{"slash", map[string]string{"bucket": "bkt", "prefix": "/"}, "gs://bkt/default.tfstate"},
		{"slashed", map[string]string{"bucket": "bkt", "prefix": "/apps/api/"}, "gs://bkt/apps/api/default.tfstate"},
		{"tfstate-suffix", map[string]string{"bucket": "bkt", "prefix": "foo/bar.tfstate"}, "gs://bkt/foo/bar.tfstate/default.tfstate"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := evalOne(t, litRow("gcs", tc.kv))
			if !ok || got != tc.want {
				t.Fatalf("locator = %q ok=%v, want %q", got, ok, tc.want)
			}
		})
	}
}

func TestModernBackendValidationRegression(t *testing.T) {
	t.Parallel()
	az := func(acct, ctr, key string) map[string]any {
		return litRow("azurerm", map[string]string{"storage_account_name": acct, "container_name": ctr, "key": key})
	}
	remote := func(host string) map[string]any {
		kv := map[string]string{"organization": "acme", "workspace": "prod"}
		if host != "\x00omit" {
			kv["hostname"] = host
		}
		return litRow("remote", kv)
	}
	cases := []struct {
		name string
		row  map[string]any
		want string
		ok   bool
	}{
		{"remote-omitted-host", remote("\x00omit"), "tfe://app.terraform.io/acme/prod", true},
		{"remote-ssrf-ip", remote("169.254.169.254"), "", false},
		{"remote-metadata", remote("metadata.google.internal"), "", false},
		{"remote-userinfo", remote("user:pass@app.terraform.io"), "", false},
		{"remote-url", remote("https://app.terraform.io/path"), "", false},
		{"az-uppercase", az("TFStateProd01", "tfstate", "a.tfstate"), "", false},
		{"az-hyphen", az("tf-state-prod", "tfstate", "a.tfstate"), "", false},
		{"az-too-short", az("ab", "tfstate", "a.tfstate"), "", false},
		{"az-too-long", az(strings.Repeat("a", 25), "tfstate", "a.tfstate"), "", false},
		{"az-leading-slash-key", az("tfstateprod01", "tfstate", "/apps/api/terraform.tfstate"), "azurerm://tfstateprod01/tfstate/apps/api/terraform.tfstate", true},
		{"az-slash-container", az("tfstateprod01", "a/b", "a.tfstate"), "", false},
		{"gcs-slash-bucket", litRow("gcs", map[string]string{"bucket": "a/b", "prefix": "x"}), "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := evalOne(t, tc.row)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("locator = %q ok=%v, want %q ok=%v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func resolveSeed(t *testing.T, seed tfstate.DiscoverySeed) (string, error) {
	t.Helper()
	cs, err := tfstate.DiscoveryResolver{Config: tfstate.DiscoveryConfig{Seeds: []tfstate.DiscoverySeed{seed}}}.Resolve(t.Context())
	if err != nil || len(cs) == 0 {
		return "", err
	}
	return cs[0].State.Locator, nil
}

func TestModernSeedRegression(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		seed    tfstate.DiscoverySeed
		want    string
		wantErr bool
	}{
		{"gcs-prefix-only", tfstate.DiscoverySeed{Kind: tfstate.BackendGCS, Bucket: "b", Prefix: "apps/api"}, "gs://b/apps/api/default.tfstate", false},
		{"gcs-prefix-slash-key", tfstate.DiscoverySeed{Kind: tfstate.BackendGCS, Bucket: "b", Prefix: "/apps/api/", Key: "/default.tfstate"}, "gs://b/apps/api/default.tfstate", false},
		{"gcs-both-blank", tfstate.DiscoverySeed{Kind: tfstate.BackendGCS, Bucket: "b"}, "", true},
		{"gcs-tflock", tfstate.DiscoverySeed{Kind: tfstate.BackendGCS, Bucket: "b", Key: "x.TFLOCK"}, "", true},
		{"gcs-slash-bucket", tfstate.DiscoverySeed{Kind: tfstate.BackendGCS, Bucket: "a/b", Key: "x.tfstate"}, "", true},
		{"az-tflock", tfstate.DiscoverySeed{Kind: tfstate.BackendAzureRM, StorageAccountName: "tfstateprod01", ContainerName: "c", Key: "x.Tflock"}, "", true},
		{"az-with-prefix", tfstate.DiscoverySeed{Kind: tfstate.BackendAzureRM, StorageAccountName: "tfstateprod01", ContainerName: "c", Prefix: "p", Key: "x.tfstate"}, "", true},
		{"az-leading-slash", tfstate.DiscoverySeed{Kind: tfstate.BackendAzureRM, StorageAccountName: "tfstateprod01", ContainerName: "c", Key: "/apps/api/terraform.tfstate"}, "azurerm://tfstateprod01/c/apps/api/terraform.tfstate", false},
		{"az-slash-container", tfstate.DiscoverySeed{Kind: tfstate.BackendAzureRM, StorageAccountName: "tfstateprod01", ContainerName: "a/b", Key: "x.tfstate"}, "", true},
		{"remote-omitted-host", tfstate.DiscoverySeed{Kind: tfstate.BackendRemote, Organization: "acme", Workspace: "prod"}, "tfe://app.terraform.io/acme/prod", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveSeed(t, tc.seed)
			if tc.wantErr && err == nil {
				t.Fatalf("Resolve() = %q, want error", got)
			}
			if !tc.wantErr && (err != nil || got != tc.want) {
				t.Fatalf("Resolve() = %q err=%v, want %q", got, err, tc.want)
			}
		})
	}
}

func TestTerragruntModernRegression(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		row  map[string]any
		want string
		ok   bool
	}{
		{"azurerm", litRow("azurerm", map[string]string{"storage_account_name": "tfstateprod01", "container_name": "c", "key": "a/b.tfstate"}), "azurerm://tfstateprod01/c/a/b.tfstate", true},
		{"azurerm-tflock", litRow("azurerm", map[string]string{"storage_account_name": "tfstateprod01", "container_name": "c", "key": "x.TFLOCK"}), "", false},
		{"azurerm-leading-slash", litRow("azurerm", map[string]string{"storage_account_name": "tfstateprod01", "container_name": "c", "key": "/apps/api/terraform.tfstate"}), "azurerm://tfstateprod01/c/apps/api/terraform.tfstate", true},
		{"azurerm-slash-container", litRow("azurerm", map[string]string{"storage_account_name": "tfstateprod01", "container_name": "a/b", "key": "x.tfstate"}), "", false},
		{"gcs-slash-bucket", litRow("gcs", map[string]string{"bucket": "a/b", "prefix": "x"}), "", false},
		{"remote-omitted-host", litRow("remote", map[string]string{"organization": "acme", "workspace": "prod"}), "tfe://app.terraform.io/acme/prod", true},
		{"cloud-omitted-host", litRow("cloud", map[string]string{"organization": "acme", "workspace": "prod"}), "tfe://app.terraform.io/acme/prod", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, ok := tfstate.TerragruntRemoteStateCandidate("repo", "", tc.row)
			got := ""
			if ok {
				got = c.State.Locator
				if err := c.Validate(); err != nil {
					t.Fatalf("Validate() = %v for %q", err, got)
				}
			}
			if ok != tc.ok || got != tc.want {
				t.Fatalf("locator = %q ok=%v, want %q ok=%v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
