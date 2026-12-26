// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/procgroup"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/deadline"
	"github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

// Credentials holds optional per-request authentication supplied exclusively
// from the stdin collector-sdk/v1alpha4 Request.Config. It is never read from
// process argv or environment variables, never logged, and never echoed in
// errors or terminal metadata.
type Credentials struct {
	Username      string
	Token         string
	SSHPrivateKey string
	SSHKnownHosts string
}

// GitOptions configures clone, fetch, and checkout operations for one request.
type GitOptions struct {
	CloneDepth int
	Deadlines  deadline.Limits
}

func newGitCommand(ctx context.Context, args ...string) *exec.Cmd {
	return procgroup.NewProcessGroupCommand(ctx, "git", args...)
}

// runGit executes a local or remote git command with sanitized error reporting
// and ephemeral credential injection via environment variables / temp SSH files.
func runGit(
	ctx context.Context,
	repoPath string,
	creds Credentials,
	args ...string,
) (string, error) {
	env, cleanup, err := buildGitEnv(creds)
	if err != nil {
		return "", err
	}
	defer cleanup()

	fullArgs := args
	if strings.TrimSpace(repoPath) != "" {
		fullArgs = append([]string{"-C", repoPath}, args...)
	}
	cmd := newGitCommand(ctx, fullArgs...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", firstArg(args), err, sanitizeStderr(stderr.String(), creds))
	}
	return stdout.String(), nil
}

// buildGitEnv builds a clean subprocess environment carrying optional HTTP or
// SSH auth without embedding credentials in URLs or command arguments.
func buildGitEnv(creds Credentials) ([]string, func(), error) {
	base := filteredBaseEnv()
	base = append(base, "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	var cleanups []func()
	cleanup := func() {
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
	}

	if token := strings.TrimSpace(creds.Token); token != "" {
		user := strings.TrimSpace(creds.Username)
		if user == "" {
			user = "x-access-token"
		}
		headerVal := "AUTHORIZATION: Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+token))
		base = append(base,
			"GIT_CONFIG_COUNT=1",
			"GIT_CONFIG_KEY_0=http.extraHeader",
			"GIT_CONFIG_VALUE_0="+headerVal,
		)
	}

	if sshKey := strings.TrimSpace(creds.SSHPrivateKey); sshKey != "" {
		tmpDir, err := os.MkdirTemp("", "eshu-git-ssh-*")
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("create temp ssh dir: %w", err)
		}
		cleanups = append(cleanups, func() { _ = os.RemoveAll(tmpDir) })

		keyPath := filepath.Join(tmpDir, "id_key")
		if !strings.HasSuffix(sshKey, "\n") {
			sshKey += "\n"
		}
		if err := os.WriteFile(keyPath, []byte(sshKey), 0o600); err != nil { // #nosec G306 -- ephemeral 0600 private key file removed on return
			cleanup()
			return nil, func() {}, fmt.Errorf("write ephemeral ssh key: %w", err)
		}

		sshArgs := []string{"ssh", "-i", keyPath, "-o", "BatchMode=yes", "-o", "IdentitiesOnly=yes"}
		if kh := strings.TrimSpace(creds.SSHKnownHosts); kh != "" {
			khPath := filepath.Join(tmpDir, "known_hosts")
			if err := os.WriteFile(khPath, []byte(kh+"\n"), 0o600); err != nil { // #nosec G306 -- ephemeral known_hosts file removed on return
				cleanup()
				return nil, func() {}, fmt.Errorf("write ephemeral known_hosts: %w", err)
			}
			sshArgs = append(sshArgs, "-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile="+khPath)
		} else {
			sshArgs = append(sshArgs, "-o", "StrictHostKeyChecking=accept-new")
		}
		base = append(base, "GIT_SSH_COMMAND="+strings.Join(sshArgs, " "))
	}

	return base, cleanup, nil
}

// filteredBaseEnv strips any ambient git credential variables from the process
// environment so satellite git commands never accidentally inherit host env
// secrets (credentials must come strictly from stdin Request.Config).
func filteredBaseEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "GIT_CONFIG_") ||
			strings.HasPrefix(upper, "GIT_ASKPASS=") ||
			strings.HasPrefix(upper, "GIT_SSH_COMMAND=") ||
			strings.HasPrefix(upper, "GITHUB_TOKEN=") ||
			strings.HasPrefix(upper, "GITLAB_TOKEN=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func sanitizeStderr(raw string, creds Credentials) string {
	sanitized := strings.TrimSpace(raw)
	if tok := strings.TrimSpace(creds.Token); tok != "" {
		sanitized = strings.ReplaceAll(sanitized, tok, "[REDACTED]")
	}
	fields := strings.Fields(sanitized)
	for i, f := range fields {
		trimmed := strings.Trim(f, "'\".,;()<>")
		if urlredact.CarriesUserinfo(trimmed) {
			fields[i] = "[REDACTED-URL]"
		}
	}
	sanitized = strings.Join(fields, " ")
	if len(sanitized) > 512 {
		sanitized = sanitized[:512]
	}
	return sanitized
}

func firstArg(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
