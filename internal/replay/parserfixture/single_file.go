// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package parserfixture

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/eshu-hq/eshu-collector-git/internal/replay"
	"github.com/eshu-hq/eshu-parser"
)

// SingleFileFixture is the canonical JSON output of single-file fixture
// recording (used for lockstep fixtures such as incident_routing_evidence's
// pagerduty.tf). It carries the SHA-256 of the raw source bytes so core tests
// fail closed when the source file and recorded fixture drift out of lockstep.
type SingleFileFixture struct {
	SchemaVersion string         `json:"schema_version"`
	SourceFile    string         `json:"source_file"`
	SourceSHA256  string         `json:"source_sha256"`
	Language      string         `json:"language"`
	Payload       map[string]any `json:"payload"`
}

// RecordSingleFileBytes parses filePath with the default eshu-parser engine
// and returns canonical JSON carrying the source file's SHA-256 digest and
// parsed payload. If repoRoot is set, absolute paths under repoRoot are
// tokenized with the portable repo-root sentinel.
func RecordSingleFileBytes(filePath, repoRoot string) ([]byte, error) {
	if strings.TrimSpace(filePath) == "" {
		return nil, errors.New("parserfixture: file path is required")
	}
	absFile, err := filepath.Abs(filePath)
	if err != nil {
		return nil, fmt.Errorf("parserfixture: resolve file %q: %w", filePath, err)
	}
	rawBytes, err := os.ReadFile(absFile) // #nosec G304 -- operator-supplied fixture file path
	if err != nil {
		return nil, fmt.Errorf("parserfixture: read file %q: %w", absFile, err)
	}
	sum := sha256.Sum256(rawBytes)
	sourceSHA := hex.EncodeToString(sum[:])

	registry := parser.DefaultRegistry()
	engine, err := parser.NewEngine(registry, parser.NewRuntime())
	if err != nil {
		return nil, fmt.Errorf("parserfixture: build parser engine: %w", err)
	}
	parsed, err := engine.ParsePath(filepath.Dir(absFile), absFile, false, parser.Options{})
	if err != nil {
		return nil, fmt.Errorf("parserfixture: parse file %q: %w", absFile, err)
	}
	lang, _ := parsed["lang"].(string)
	sourceLabel := filepath.Base(absFile)
	if strings.TrimSpace(repoRoot) != "" {
		if absRoot, err := filepath.Abs(repoRoot); err == nil {
			if rel, relErr := filepath.Rel(absRoot, absFile); relErr == nil && !strings.HasPrefix(rel, "..") {
				sourceLabel = filepath.ToSlash(rel)
			}
		}
	}
	doc := SingleFileFixture{
		SchemaVersion: SchemaVersionV1,
		SourceFile:    sourceLabel,
		SourceSHA256:  sourceSHA,
		Language:      lang,
		Payload:       parsed,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("parserfixture: marshal single-file fixture: %w", err)
	}
	canonical, err := replay.Canonicalize(raw, canonicalOptions())
	if err != nil {
		return nil, fmt.Errorf("parserfixture: canonicalize single-file fixture: %w", err)
	}
	if strings.TrimSpace(repoRoot) != "" {
		canonical, err = portableize(canonical, repoRoot)
		if err != nil {
			return nil, err
		}
	}
	return canonical, nil
}
