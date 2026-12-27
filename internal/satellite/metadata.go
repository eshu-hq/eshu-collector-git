// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime/debug"
	"strings"
	"sync"

	"github.com/eshu-hq/eshu-parser"
)

const (
	// DefaultVersion is the module version stamped when build ldflags do not
	// override it.
	DefaultVersion = "0.3.0"
	// DefaultParserVersion is the fallback parser module version when build
	// info is unavailable (for example under `go test`).
	DefaultParserVersion = "v0.2.0"
	// ParserModulePath is the pinned Go module path of eshu-parser.
	ParserModulePath = "github.com/eshu-hq/eshu-parser"
)

var (
	// BuildVersion may be overridden via -ldflags "-X github.com/eshu-hq/eshu-collector-git/internal/satellite.BuildVersion=...".
	BuildVersion = DefaultVersion

	cachedPolicyPattern = sync.OnceValue(func() string {
		return parser.DefaultRegistry().ContentStorePathPattern()
	})
	cachedPolicyDigest = sync.OnceValue(func() string {
		sum := sha256.Sum256([]byte(cachedPolicyPattern()))
		return hex.EncodeToString(sum[:])
	})
	cachedParserVersion = sync.OnceValue(func() string {
		info, ok := debug.ReadBuildInfo()
		if ok && info != nil {
			for _, dep := range info.Deps {
				if dep.Path == ParserModulePath && strings.TrimSpace(dep.Version) != "" {
					return dep.Version
				}
			}
		}
		return DefaultParserVersion
	})
)

// Version returns the effective satellite version string.
func Version() string {
	if trimmed := strings.TrimSpace(BuildVersion); trimmed != "" {
		return trimmed
	}
	return DefaultVersion
}

// ParserVersion returns the pinned github.com/eshu-hq/eshu-parser module version.
func ParserVersion() string {
	return cachedParserVersion()
}

// ContentPolicyPattern returns the canonical content-store path pattern from
// eshu-parser's default registry.
func ContentPolicyPattern() string {
	return cachedPolicyPattern()
}

// ContentPolicyDigest returns the lowercase hex SHA-256 of ContentPolicyPattern.
func ContentPolicyDigest() string {
	return cachedPolicyDigest()
}
