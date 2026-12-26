// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workspace"
	"github.com/eshu-hq/eshu-sdk/collector"
)

func TestCollectManagedCopyRefusesOverlappingManagedCopyDir(t *testing.T) {
	t.Parallel()

	parent := t.TempDir()
	src := filepath.Join(parent, "orders")
	if err := os.MkdirAll(filepath.Join(src, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	sentinel := filepath.Join(src, "main.go")
	if err := os.WriteFile(sentinel, []byte("package main\nfunc main() {}\n"), 0o644); err != nil {
		t.Fatalf("write sentinel: %v", err)
	}
	sibling := filepath.Join(parent, "keep.txt")
	if err := os.WriteFile(sibling, []byte("keep-sibling\n"), 0o644); err != nil {
		t.Fatalf("write sibling: %v", err)
	}
	contract := contractFromManifest(t)

	for _, tc := range []struct {
		name           string
		managedCopyDir string
	}{
		{name: "equals_filesystem_root", managedCopyDir: src},
		{name: "ancestor_of_filesystem_root", managedCopyDir: parent},
		{name: "inside_filesystem_root", managedCopyDir: filepath.Join(src, "sub", "copy")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, term, _, _ := runStreamCollect(t, makeClaim("scope:unsafe-copy-"+tc.name, "gen-1"), contract, map[string]any{
				"filesystem_root":  src,
				"managed_copy_dir": tc.managedCopyDir,
			})
			if term.State == collector.ResultComplete {
				t.Fatalf("collect with managed_copy_dir=%q succeeded, want error", tc.managedCopyDir)
			}
			if got := term.Metadata["failure_class"]; got != "workspace_prepare_failed" {
				t.Fatalf("failure_class = %v, want workspace_prepare_failed", got)
			}
			if data, err := os.ReadFile(sentinel); err != nil || !strings.Contains(string(data), "package main") {
				t.Fatalf("source sentinel damaged after refused managed copy: data=%q err=%v", string(data), err)
			}
			if data, err := os.ReadFile(sibling); err != nil || string(data) != "keep-sibling\n" {
				t.Fatalf("sibling file damaged after refused managed copy: data=%q err=%v", string(data), err)
			}
		})
	}
}

func TestCollectFailedClonePreservesPopulatedReposDir(t *testing.T) {
	t.Parallel()

	reposDir := t.TempDir()
	existingFile := filepath.Join(reposDir, "existing-note.txt")
	if err := os.WriteFile(existingFile, []byte("user-owned-data\n"), 0o644); err != nil {
		t.Fatalf("write existing file: %v", err)
	}
	otherRepoDir := filepath.Join(reposDir, "other-repo")
	if err := os.MkdirAll(otherRepoDir, 0o755); err != nil {
		t.Fatalf("mkdir other-repo: %v", err)
	}
	otherFile := filepath.Join(otherRepoDir, "README.md")
	if err := os.WriteFile(otherFile, []byte("# Other\n"), 0o644); err != nil {
		t.Fatalf("write other README: %v", err)
	}

	contract := contractFromManifest(t)
	_, _, term, _, _ := runStreamCollect(t, makeClaim("scope:failed-clone", "gen-1"), contract, map[string]any{
		"remote_url": filepath.Join(t.TempDir(), "does-not-exist.git"),
		"repos_dir":  reposDir,
	})
	if term.State == collector.ResultComplete {
		t.Fatal("failed clone unexpectedly reported complete")
	}
	if got := term.Metadata["failure_class"]; got != "workspace_prepare_failed" {
		t.Fatalf("failure_class = %v, want workspace_prepare_failed", got)
	}

	// Pre-existing files in repos_dir must be completely intact.
	if data, err := os.ReadFile(existingFile); err != nil || string(data) != "user-owned-data\n" {
		t.Fatalf("existing file in repos_dir damaged: data=%q err=%v", string(data), err)
	}
	if data, err := os.ReadFile(otherFile); err != nil || string(data) != "# Other\n" {
		t.Fatalf("other-repo in repos_dir damaged: data=%q err=%v", string(data), err)
	}

	// No partial repo checkout directory may remain under repos_dir.
	entries, err := os.ReadDir(reposDir)
	if err != nil {
		t.Fatalf("read repos_dir: %v", err)
	}
	if len(entries) != 2 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("repos_dir entries = %v, want only pre-existing [existing-note.txt other-repo]", names)
	}
}

func TestDecodeRequestConfigRejectsUserinfoAndPlaintextHTTPToken(t *testing.T) {
	t.Parallel()

	const secretCanary = "ghp_REJECTED_SECRET_CANARY_4242"
	cases := []struct {
		name string
		raw  map[string]any
	}{
		{
			name: "https_user_and_password_in_remote_url",
			raw: map[string]any{
				"remote_url": "https://user:" + secretCanary + "@github.com/acme/orders.git",
			},
		},
		{
			name: "https_token_userinfo_in_remote_url",
			raw: map[string]any{
				"remote_url": "https://" + secretCanary + "@github.com/acme/orders.git",
			},
		},
		{
			name: "token_over_plain_http",
			raw: map[string]any{
				"remote_url": "http://github.com/acme/orders.git",
				"credentials": map[string]any{
					"username": "x-access-token",
					"token":    secretCanary,
				},
			},
		},
	}

	contract := contractFromManifest(t)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := DecodeRequestConfig(tc.raw); !errors.Is(err, workspace.ErrInvalidRemoteURL) {
				t.Fatalf("DecodeRequestConfig(%s) err = %v, want ErrInvalidRemoteURL", tc.name, err)
			}
			_, _, term, _, wire, logs := runStreamCollectWithLogs(t, makeClaim("scope:reject-"+tc.name, "gen-1"), contract, tc.raw)
			if term.State != collector.ResultTerminal {
				t.Fatalf("terminal state = %q, want terminal", term.State)
			}
			if got := term.Metadata["failure_class"]; got != "invalid_config" {
				t.Fatalf("failure_class = %v, want invalid_config", got)
			}
			if strings.Contains(wire, secretCanary) {
				t.Fatal("secret canary leaked in wire NDJSON on rejected config")
			}
			if strings.Contains(logs, secretCanary) {
				t.Fatal("secret canary leaked in slog output on rejected config")
			}
		})
	}
}
