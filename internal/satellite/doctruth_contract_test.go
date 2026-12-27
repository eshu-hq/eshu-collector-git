// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/eshu-hq/eshu-sdk/collector"
)

func TestCollectAdmitsDoctruthDerivedFactsAgainstManifest(t *testing.T) {
	t.Parallel()

	repoDir := filepath.Join(t.TempDir(), "terraform-stack-awstransfer")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatalf("mkdir repoDir: %v", err)
	}
	runGitFixture(t, repoDir, "init", "-b", "main")
	runGitFixture(t, repoDir, "config", "user.name", "Eshu Test")
	runGitFixture(t, repoDir, "config", "user.email", "test@eshu.dev")

	files := map[string]string{
		"README.md": "# terraform-stack-awstransfer\n\n## Architecture\n\nThe `terraform-stack-awstransfer` repository deploys to `us-east-1` and is owned by `@platform-team`.\n\nSee [main.tf](main.tf) for the `aws_s3_bucket.transfer_data` bucket configuration.\n",
		"main.tf":   "resource \"aws_s3_bucket\" \"transfer_data\" {\n  bucket = \"example-transfer-data\"\n}\n",
	}
	for rel, content := range files {
		abs := filepath.Join(repoDir, rel)
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	runGitFixture(t, repoDir, "add", ".")
	runGitFixture(t, repoDir, "commit", "-m", "add docs and terraform")

	contract := contractFromManifest(t)
	factsOut, _, term, _, _ := runStreamCollect(t, makeClaim("scope:docs-derived", "gen-docs-derived"), contract, map[string]any{
		"repo_path":  repoDir,
		"remote_url": "https://github.com/acme/terraform-stack-awstransfer.git",
	})
	if term.State != collector.ResultComplete {
		t.Fatalf("terminal state = %q, want complete", term.State)
	}

	var sawDerivedMention bool
	for _, f := range factsOut {
		if f.Kind == "documentation_entity_mention" && f.SourceConfidence == collector.SourceConfidenceDerived {
			sawDerivedMention = true
			break
		}
	}
	if !sawDerivedMention {
		t.Fatalf("expected at least one derived documentation_entity_mention fact (got %d total facts)", len(factsOut))
	}
}
