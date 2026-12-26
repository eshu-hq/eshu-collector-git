// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-sdk/collector/urlredact"
)

var (
	// ErrUnsafeTargetDir indicates a managed copy or clone destination overlaps
	// its source directory, is the filesystem root, or would clobber an existing
	// directory.
	ErrUnsafeTargetDir = errors.New("workspace: unsafe target directory")
	// ErrInvalidRemoteURL indicates a remote_url carries embedded userinfo
	// credentials, violates HTTPS requirements for bearer tokens, or is
	// malformed.
	ErrInvalidRemoteURL = errors.New("workspace: invalid remote_url")
)

// CanonicalPath resolves p to an absolute, cleaned path with symlinks resolved
// along the longest existing prefix (so non-existent targets under symlinked
// parents such as /var -> /private/var resolve deterministically).
func CanonicalPath(p string) (string, error) {
	trimmed := strings.TrimSpace(p)
	if trimmed == "" {
		return "", fmt.Errorf("%w: path is empty", ErrUnsafeTargetDir)
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: resolve path: %w", ErrUnsafeTargetDir, err)
	}
	abs = filepath.Clean(abs)

	// Walk upward until we find an existing prefix we can EvalSymlinks on.
	cur := abs
	var tail []string
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			parts := make([]string, 0, 1+len(tail))
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
		if !os.IsNotExist(err) {
			return abs, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// ValidateDistinctTargetDir verifies that targetRoot is neither the filesystem
// root, equal to sourceRoot, an ancestor of sourceRoot, nor located inside
// sourceRoot. Both paths are canonicalized across symlinks before comparison.
func ValidateDistinctTargetDir(sourceRoot, targetRoot string) error {
	canonSrc, err := CanonicalPath(sourceRoot)
	if err != nil {
		return fmt.Errorf("%w: resolve source: %w", ErrUnsafeTargetDir, err)
	}
	canonDst, err := CanonicalPath(targetRoot)
	if err != nil {
		return fmt.Errorf("%w: resolve target: %w", ErrUnsafeTargetDir, err)
	}
	if canonDst == filepath.Dir(canonDst) {
		return fmt.Errorf("%w: target must not be filesystem root", ErrUnsafeTargetDir)
	}
	if canonDst == canonSrc {
		return fmt.Errorf("%w: target must not equal source directory", ErrUnsafeTargetDir)
	}
	if isPathWithin(canonDst, canonSrc) {
		return fmt.Errorf("%w: target must not reside inside source directory", ErrUnsafeTargetDir)
	}
	if isPathWithin(canonSrc, canonDst) {
		return fmt.Errorf("%w: target must not be an ancestor of source directory", ErrUnsafeTargetDir)
	}
	return nil
}

// ValidateSafeSingleSegment verifies that name is a clean single directory
// entry (non-empty, not "." or "..", and containing no path separators).
func ValidateSafeSingleSegment(name string) error {
	if name == "" || name == "." || name == ".." {
		return fmt.Errorf("%w: invalid directory segment %q", ErrUnsafeTargetDir, name)
	}
	if strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		return fmt.Errorf("%w: directory segment %q must be a single path component", ErrUnsafeTargetDir, name)
	}
	return nil
}

// SafePathSlug returns a sanitized single path segment derived from preferred
// (falling back to fallback) plus a deterministic 12-hex SHA-256 suffix over
// key so distinct repositories never collide under a shared parent directory.
func SafePathSlug(preferred, key, fallback string) string {
	base := sanitizeSegment(preferred)
	if base == "" {
		base = sanitizeSegment(fallback)
	}
	if base == "" {
		base = "repo"
	}
	sum := sha256.Sum256([]byte(key))
	return base + "-" + hex.EncodeToString(sum[:])[:12]
}

// SafeBaseName returns a sanitized single path segment suitable as a leaf
// repository directory name without modifying clean ASCII names.
func SafeBaseName(raw, fallback string) string {
	cleaned := sanitizeSegment(raw)
	if cleaned == "" {
		cleaned = sanitizeSegment(fallback)
	}
	if cleaned == "" {
		return "repo"
	}
	return cleaned
}

func sanitizeSegment(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed == "." || trimmed == ".." {
		return ""
	}
	var b strings.Builder
	for _, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z',
			r >= 'A' && r <= 'Z',
			r >= '0' && r <= '9',
			r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.TrimLeft(b.String(), ".")
	out = strings.Trim(out, "-")
	if len(out) > 64 {
		out = strings.TrimRight(out[:64], "-.")
	}
	if out == "" || out == "." || out == ".." {
		return ""
	}
	return out
}

func isPathWithin(candidate, root string) bool {
	rel, err := filepath.Rel(root, candidate)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// ValidateRemoteURL enforces credential-hygiene rules on a git remote_url:
//   - Rejects leading "-" (git option injection).
//   - Rejects embedded userinfo credentials (e.g. https://user:pass@host/repo
//     or https://token@host/repo) so secrets never arrive in remote_url or
//     persist into .git/config. Standard passwordless SSH remotes
//     (git@host:org/repo or ssh://git@host/org/repo) remain allowed when no
//     HTTP token is supplied.
//   - When an HTTPS bearer/PAT token credential is supplied, strictly requires
//     an https:// scheme so Authorization headers are never transmitted over
//     plaintext http:// or non-HTTPS transports.
func ValidateRemoteURL(remoteURL string, creds Credentials) error {
	trimmed := strings.TrimSpace(remoteURL)
	if trimmed == "" {
		return fmt.Errorf("%w: remote_url is required", ErrInvalidRemoteURL)
	}
	if strings.HasPrefix(trimmed, "-") {
		return fmt.Errorf("%w: remote_url must not begin with '-'", ErrInvalidRemoteURL)
	}

	hasToken := strings.TrimSpace(creds.Token) != ""

	if strings.Contains(trimmed, "://") {
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return fmt.Errorf("%w: malformed URL", ErrInvalidRemoteURL)
		}
		scheme := strings.ToLower(parsed.Scheme)
		if scheme == "ssh" {
			if parsed.User != nil {
				if _, hasPass := parsed.User.Password(); hasPass {
					return fmt.Errorf("%w: ssh remote_url must not embed password userinfo", ErrInvalidRemoteURL)
				}
			}
		} else {
			if parsed.User != nil || urlredact.CarriesUserinfo(trimmed) {
				return fmt.Errorf("%w: remote_url must not embed userinfo credentials", ErrInvalidRemoteURL)
			}
		}
		if hasToken && scheme != "https" {
			return fmt.Errorf("%w: token credentials require https:// remote_url", ErrInvalidRemoteURL)
		}
		return nil
	}

	// Non-scheme remote (either SCP-style SSH git@host:org/repo or local path).
	if isPasswordlessSCPRemote(trimmed) {
		if hasToken {
			return fmt.Errorf("%w: token credentials require https:// remote_url", ErrInvalidRemoteURL)
		}
		return nil
	}
	if strings.Contains(trimmed, "@") || urlredact.CarriesUserinfo(trimmed) {
		return fmt.Errorf("%w: remote_url must not embed userinfo credentials", ErrInvalidRemoteURL)
	}
	if hasToken {
		return fmt.Errorf("%w: token credentials require https:// remote_url", ErrInvalidRemoteURL)
	}
	return nil
}

// isPasswordlessSCPRemote reports whether raw is a standard passwordless SCP
// Git remote such as "git@github.com:org/repo.git".
func isPasswordlessSCPRemote(raw string) bool {
	user, rest, hasAt := strings.Cut(raw, "@")
	if !hasAt || user == "" || strings.ContainsAny(user, ":/\\ \t\r\n") {
		return false
	}
	host, path, hasColon := strings.Cut(rest, ":")
	if !hasColon || host == "" || path == "" {
		return false
	}
	if strings.ContainsAny(host, "@/\\ \t\r\n") || strings.ContainsAny(path, "\r\n") {
		return false
	}
	return true
}
