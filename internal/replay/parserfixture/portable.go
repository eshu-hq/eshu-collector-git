// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package parserfixture

import (
	"bytes"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const repoRootSentinel = "{{REPO_ROOT}}"

var errNoRepoRoot = errors.New("parserfixture: repo root is required to rehydrate a portable fixture")

func cleanRoot(repoRoot string) (string, error) {
	trimmed := strings.TrimSpace(repoRoot)
	if trimmed == "" {
		return "", fmt.Errorf("parserfixture: repo root is empty")
	}
	root := strings.TrimRight(filepath.Clean(trimmed), string(filepath.Separator))
	if root == "" || root == "." {
		return "", fmt.Errorf("parserfixture: repo root %q is empty after cleaning", repoRoot)
	}
	return root, nil
}

func portableize(canonical []byte, repoRoot string) ([]byte, error) {
	root, err := cleanRoot(repoRoot)
	if err != nil {
		return nil, err
	}
	anchored := root + string(filepath.Separator)
	out := bytes.ReplaceAll(canonical, []byte(anchored), []byte(repoRootSentinel+string(filepath.Separator)))
	if bytes.Contains(out, []byte(anchored)) {
		return nil, fmt.Errorf("parserfixture: fixture still contains repository root %q after portableizing", root)
	}
	return out, nil
}

func rehydrate(data []byte, repoRoot string) ([]byte, error) {
	if !bytes.Contains(data, []byte(repoRootSentinel)) {
		return data, nil
	}
	root, err := cleanRoot(repoRoot)
	if err != nil {
		return nil, err
	}
	sep := string(filepath.Separator)
	return bytes.ReplaceAll(data, []byte(repoRootSentinel+sep), []byte(root+sep)), nil
}
