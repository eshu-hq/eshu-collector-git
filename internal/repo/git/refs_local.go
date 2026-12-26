// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package git

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// LocalGitRefs discovers git refs from a local repository using
// `git for-each-ref`.
func LocalGitRefs(ctx context.Context, repoPath string) ([]GitRef, error) {
	cmd := newGitCommand(ctx, "-C", repoPath,
		"for-each-ref",
		"--format=%(objectname) %(refname) %(*objectname)",
		"refs/heads/",
		"refs/tags/",
	)
	output, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list local git refs for %q: %w", repoPath, err)
	}
	return ParseLocalGitRefs(string(output), repoPath)
}

// ParseLocalGitRefs parses git for-each-ref output into GitRef entries.
func ParseLocalGitRefs(output string, repoPath string) ([]GitRef, error) {
	branchesByName := make(map[string]GitRef)
	tagsByName := make(map[string]GitRef)
	peeledTagSHAs := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sha := strings.TrimSpace(fields[0])
		refspec := fields[1]
		peeled := ""
		if len(fields) >= 3 {
			peeled = strings.TrimSpace(fields[2])
		}
		if sha == "" {
			continue
		}
		if strings.HasPrefix(refspec, "refs/heads/") {
			branch, err := NormalizeGitBranchName(strings.TrimPrefix(refspec, "refs/heads/"))
			if err != nil || branch == "" {
				continue
			}
			branchesByName[branch] = GitRef{Name: branch, Kind: "branch", HeadSHA: sha}
		} else if strings.HasPrefix(refspec, "refs/tags/") {
			tagName, err := NormalizeGitTagName(strings.TrimPrefix(refspec, "refs/tags/"))
			if err != nil || tagName == "" {
				continue
			}
			if peeled != "" {
				peeledTagSHAs[tagName] = peeled
			}
			headSHA := sha
			if peeled != "" {
				headSHA = peeled
			}
			tagsByName[tagName] = GitRef{Name: tagName, Kind: "tag", HeadSHA: headSHA}
		}
	}
	for tagName, peeledSHA := range peeledTagSHAs {
		if existing, ok := tagsByName[tagName]; ok {
			existing.HeadSHA = peeledSHA
			tagsByName[tagName] = existing
		}
	}

	defaultBranch := ""
	cmd := newGitCommand(context.Background(), "-C", repoPath, "symbolic-ref", "HEAD")
	if out, err := cmd.Output(); err == nil {
		headLine := strings.TrimSpace(string(out))
		if strings.HasPrefix(headLine, "refs/heads/") {
			defaultBranch = strings.TrimPrefix(headLine, "refs/heads/")
		}
	}

	return sortedGitRefs(branchesByName, tagsByName, defaultBranch), nil
}

// ParseRemoteGitRefs parses `git ls-remote --symref origin HEAD refs/heads/* refs/tags/*` output.
func ParseRemoteGitRefs(output string) ([]GitRef, error) {
	defaultBranch := ""
	branchesByName := make(map[string]GitRef)
	tagsByName := make(map[string]GitRef)
	peeledTagSHAs := make(map[string]string)
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if fields[0] == "ref:" && strings.HasPrefix(fields[1], "refs/heads/") {
			branch, err := NormalizeGitBranchName(strings.TrimPrefix(fields[1], "refs/heads/"))
			if err != nil {
				return nil, err
			}
			defaultBranch = branch
			continue
		}
		if strings.HasPrefix(fields[1], "refs/heads/") {
			branch, err := NormalizeGitBranchName(strings.TrimPrefix(fields[1], "refs/heads/"))
			if err != nil {
				return nil, err
			}
			headSHA := strings.TrimSpace(fields[0])
			if branch == "" || headSHA == "" {
				continue
			}
			branchesByName[branch] = GitRef{Name: branch, Kind: "branch", HeadSHA: headSHA}
			continue
		}
		if strings.HasPrefix(fields[1], "refs/tags/") {
			refspec := fields[1]
			if strings.HasSuffix(refspec, "^{}") {
				tagName, err := NormalizeGitTagName(strings.TrimSuffix(strings.TrimPrefix(refspec, "refs/tags/"), "^{}"))
				if err != nil {
					return nil, err
				}
				if tagName != "" {
					peeledTagSHAs[tagName] = strings.TrimSpace(fields[0])
				}
				continue
			}
			tagName, err := NormalizeGitTagName(strings.TrimPrefix(refspec, "refs/tags/"))
			if err != nil {
				return nil, err
			}
			if tagName == "" {
				continue
			}
			headSHA := strings.TrimSpace(fields[0])
			if peeled, ok := peeledTagSHAs[tagName]; ok {
				headSHA = peeled
			}
			if headSHA == "" {
				continue
			}
			tagsByName[tagName] = GitRef{Name: tagName, Kind: "tag", HeadSHA: headSHA}
		}
	}
	for tagName, peeledSHA := range peeledTagSHAs {
		if existing, ok := tagsByName[tagName]; ok {
			existing.HeadSHA = peeledSHA
			tagsByName[tagName] = existing
		}
	}
	return sortedGitRefs(branchesByName, tagsByName, defaultBranch), nil
}

func sortedGitRefs(branchesByName, tagsByName map[string]GitRef, defaultBranch string) []GitRef {
	branchNames := make([]string, 0, len(branchesByName))
	for name := range branchesByName {
		branchNames = append(branchNames, name)
	}
	sort.Strings(branchNames)

	tagNames := make([]string, 0, len(tagsByName))
	for name := range tagsByName {
		tagNames = append(tagNames, name)
	}
	sort.Strings(tagNames)

	refs := make([]GitRef, 0, len(branchNames)+len(tagNames))
	for _, name := range branchNames {
		ref := branchesByName[name]
		ref.Default = name == defaultBranch
		refs = append(refs, ref)
	}
	for _, name := range tagNames {
		ref := tagsByName[name]
		ref.Default = false
		refs = append(refs, ref)
	}
	return refs
}

// NormalizeGitBranchName validates a Git branch name against argument injection
// and invalid ref characters.
func NormalizeGitBranchName(branch string) (string, error) {
	branch = strings.TrimSpace(branch)
	branch = strings.TrimPrefix(branch, "refs/heads/")
	if branch == "" {
		return "", nil
	}
	if strings.HasPrefix(branch, "-") ||
		strings.Contains(branch, ":") ||
		strings.Contains(branch, "..") ||
		strings.Contains(branch, "\\") ||
		strings.Contains(branch, "^{}") ||
		strings.ContainsAny(branch, " \t\r\n") {
		return "", fmt.Errorf("invalid git branch name %q", branch)
	}
	return branch, nil
}

// NormalizeGitTagName validates a Git tag name against argument injection and
// invalid ref characters.
func NormalizeGitTagName(tag string) (string, error) {
	tag = strings.TrimSpace(tag)
	tag = strings.TrimPrefix(tag, "refs/tags/")
	if tag == "" {
		return "", nil
	}
	if strings.HasPrefix(tag, "-") ||
		strings.Contains(tag, ":") ||
		strings.Contains(tag, "..") ||
		strings.Contains(tag, "\\") ||
		strings.Contains(tag, "^{}") ||
		strings.ContainsAny(tag, " \t\r\n") {
		return "", fmt.Errorf("invalid git tag name %q", tag)
	}
	return tag, nil
}
