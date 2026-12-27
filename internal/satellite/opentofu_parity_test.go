// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
)

// createOpenTofuGitRepo builds a deterministic Git repository whose only
// IaC files use the OpenTofu and JSON Terraform spellings parser v0.2.0
// admits (.tofu, .tf.json, .tofu.json).
func createOpenTofuGitRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	runGitFixture(t, dir, "init", "-b", "main")
	files := map[string]string{
		"infra/main.tofu": `
terraform {
  encryption {
    key_provider "pbkdf2" "main" {
      passphrase = "encryption-secret-pass"
    }
    method "aes_gcm" "main" {
      keys = key_provider.pbkdf2.main
    }
  }
  backend "gcs" {
    bucket = "tofu-gcp-state"
    prefix = "apps/orders"
  }
}
ephemeral "random_password" "db" {
  length = 16
  lifecycle {
    enabled = true
  }
}
resource "aws_db_instance" "main" {
  identifier  = "orders-db"
  password    = "hunter2-secret"
  password_wo = "wo-secret"
  lifecycle {
    enabled = var.on
  }
}
resource "aws_s3_bucket" "orders" {
  bucket = "eshu-orders-tofu"
  versioning {
    enabled = true
  }
}
`,
		"infra/backend.tf.json": `{
  "terraform": {"backend": {"s3": {"bucket": "json-state", "key": "apps/orders.tfstate", "region": "us-east-1", "use_lockfile": true}}},
  "resource": {"aws_s3_bucket": {"logs": {"bucket": "eshu-logs-json", "versioning": [{"enabled": true}]}}},
  "ephemeral": {"random_password": {"api": {"length": 16}}}
}
`,
		"infra/remote.tofu.json": `{
  "terraform": {"cloud": {"organization": "acme-org", "hostname": "app.terraform.io", "workspaces": {"name": "prod-orders"}}},
  "resource": {"aws_s3_bucket": {"assets": {"bucket": "eshu-assets-tofu-json"}}}
}
`,
		"README.md": "# Orders\n",
	}
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	runGitFixture(t, dir, "add", "-A")
	runGitFixture(t, dir, "commit", "-m", "opentofu fixture")
	return dir
}

// TestOpenTofuFilesFlowThroughRealCollectionPipeline proves .tofu,
// .tf.json, and .tofu.json files are discovered, admitted, and parsed
// end to end through the satellite pipeline, and that ephemeral,
// write-only redaction, encryption, lifecycle enabled, structured
// attributes, and modern backends survive into emitted file facts.
// Redaction is structured-row only: terraform_resources and
// terraform_ephemeral_resources attributes redact schema-known secrets
// and _wo write-only values, while the raw file source stays unchanged
// by design (it is not checked for secrets here).
func TestOpenTofuFilesFlowThroughRealCollectionPipeline(t *testing.T) {
	t.Parallel()

	repoDir := createOpenTofuGitRepo(t)
	contract := contractFromManifest(t)
	const remoteURL = "https://github.com/acme/orders.git"
	repoMeta, err := repositoryidentity.MetadataFor("orders", repoDir, remoteURL)
	if err != nil {
		t.Fatalf("MetadataFor: %v", err)
	}

	facts, _, terminal, _, _ := runStreamCollect(t, makeClaim("scope:tofu", "gen-tofu"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": remoteURL,
	})
	if terminal.State != "complete" {
		t.Fatalf("terminal.State = %q, want complete", terminal.State)
	}

	parsedByPath := map[string]string{}
	structuredByPath := map[string]string{}
	for _, fact := range facts {
		if fact.Kind != "file" {
			continue
		}
		raw, marshalErr := json.Marshal(fact.Payload["parsed_file_data"])
		if marshalErr != nil {
			t.Fatalf("marshal parsed_file_data for %s: %v", fact.StableKey, marshalErr)
		}
		rel := strings.TrimPrefix(fact.StableKey, "file:"+repoMeta.ID+":")
		parsedByPath[rel] = string(raw)
		// Structured buckets exclude the raw "source" field: structured
		// Terraform row redaction applies to terraform_resources and
		// terraform_ephemeral_resources attributes (schema-known secrets
		// and _wo write-only values), while raw file source stays
		// unchanged by design and may still contain the authored values.
		parsed, _ := fact.Payload["parsed_file_data"].(map[string]any)
		structured := map[string]any{}
		for _, bucket := range []string{
			"terraform_resources", "terraform_ephemeral_resources",
			"terraform_backends", "terraform_blocks", "terraform_data_sources",
		} {
			structured[bucket] = parsed[bucket]
		}
		structuredRaw, marshalErr := json.Marshal(structured)
		if marshalErr != nil {
			t.Fatalf("marshal structured buckets for %s: %v", fact.StableKey, marshalErr)
		}
		structuredByPath[rel] = string(structuredRaw)
	}

	for _, rel := range []string{"infra/main.tofu", "infra/backend.tf.json", "infra/remote.tofu.json"} {
		if _, ok := parsedByPath[rel]; !ok {
			t.Errorf("missing file fact for %q (saw %v)", rel, parsedByPath)
		}
	}

	tofu := parsedByPath["infra/main.tofu"]
	for _, want := range []string{
		"terraform_ephemeral_resources",
		"random_password.db",
		"redacted_attributes",
		"password_wo",
		"write_only_attributes",
		"has_encryption",
		"tofu-gcp-state",
		"eshu-orders-tofu",
		"orders-db",
		"versioning.enabled",
		"enabled",
	} {
		if !strings.Contains(tofu, want) {
			t.Errorf("main.tofu parsed_file_data missing %q", want)
		}
	}
	for _, secret := range []string{"hunter2-secret", "wo-secret", "encryption-secret-pass"} {
		if strings.Contains(structuredByPath["infra/main.tofu"], secret) {
			t.Errorf("main.tofu structured terraform rows leaked secret %q", secret)
		}
	}

	tfJSON := parsedByPath["infra/backend.tf.json"]
	for _, want := range []string{"eshu-logs-json", "random_password.api", "use_lockfile", "json-state"} {
		if !strings.Contains(tfJSON, want) {
			t.Errorf("backend.tf.json parsed_file_data missing %q", want)
		}
	}

	tofuJSON := parsedByPath["infra/remote.tofu.json"]
	for _, want := range []string{"eshu-assets-tofu-json", "acme-org", "prod-orders", "cloud"} {
		if !strings.Contains(tofuJSON, want) {
			t.Errorf("remote.tofu.json parsed_file_data missing %q", want)
		}
	}
}
