// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package parserfixture

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/replay"
)

// SchemaVersionV1 is the parser-fixture schema version.
const SchemaVersionV1 = "1"

// File is the root document of a parser-fixture JSON file.
type File struct {
	Language      string `json:"language"`
	SchemaVersion string `json:"schema_version"`
	SourceSHA256  string `json:"source_sha256,omitempty"`
	Scope         Scope  `json:"scope"`
}

// Scope is one recorded scope+generation worth of parser-emitted facts.
type Scope struct {
	ScopeID       string    `json:"scope_id"`
	SourceSystem  string    `json:"source_system"`
	ScopeKind     string    `json:"scope_kind"`
	CollectorKind string    `json:"collector_kind"`
	GenerationID  string    `json:"generation_id"`
	ObservedAt    time.Time `json:"observed_at"`
	RepoID        string    `json:"repo_id"`
	Facts         []Fact    `json:"facts"`
}

// Fact is one recorded parser-emitted fact envelope.
type Fact struct {
	FactKind         string         `json:"fact_kind"`
	StableFactKey    string         `json:"stable_fact_key"`
	SchemaVersion    string         `json:"schema_version,omitempty"`
	CollectorKind    string         `json:"collector_kind,omitempty"`
	FencingToken     int64          `json:"fencing_token,omitempty"`
	SourceConfidence string         `json:"source_confidence,omitempty"`
	Payload          map[string]any `json:"payload"`
	SourceSystem     string         `json:"source_system,omitempty"`
	SourceURI        string         `json:"source_uri"`
	SourceRecordID   string         `json:"source_record_id,omitempty"`
}

func canonicalOptions() replay.CanonicalOptions {
	return replay.DefaultCanonicalOptions()
}

// LoadFile reads and validates a parser fixture from path.
func LoadFile(path string) (File, error) {
	data, err := os.ReadFile(path) // #nosec G304 -- operator-supplied fixture path
	if err != nil {
		return File{}, fmt.Errorf("read parser fixture %q: %w", path, err)
	}
	f, err := ParseAndValidate(data)
	if err != nil {
		return File{}, fmt.Errorf("parser fixture %q: %w", path, err)
	}
	return f, nil
}

// LoadFileRehydrated reads a portable parser fixture from path and rehydrates
// its repo-root sentinel against repoRoot before validating.
func LoadFileRehydrated(path, repoRoot string) (File, error) {
	if strings.TrimSpace(repoRoot) == "" {
		return File{}, errNoRepoRoot
	}
	data, err := os.ReadFile(path) // #nosec G304 -- operator-supplied fixture path
	if err != nil {
		return File{}, fmt.Errorf("read parser fixture %q: %w", path, err)
	}
	data, err = rehydrate(data, repoRoot)
	if err != nil {
		return File{}, fmt.Errorf("parser fixture %q: %w", path, err)
	}
	f, err := ParseAndValidate(data)
	if err != nil {
		return File{}, fmt.Errorf("parser fixture %q: %w", path, err)
	}
	return f, nil
}

// ParseAndValidate decodes parser-fixture bytes and validates structure.
func ParseAndValidate(data []byte) (File, error) {
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("parse parser fixture: %w", err)
	}
	if err := f.validate(); err != nil {
		return File{}, fmt.Errorf("invalid parser fixture: %w", err)
	}
	return f, nil
}

func (f File) validate() error {
	if f.SchemaVersion != SchemaVersionV1 {
		return fmt.Errorf("unsupported schema_version %q (want %q)", f.SchemaVersion, SchemaVersionV1)
	}
	return f.Scope.validate()
}

func (s Scope) validate() error {
	if strings.TrimSpace(s.ScopeID) == "" {
		return errors.New("scope_id is required")
	}
	if strings.TrimSpace(s.SourceSystem) == "" {
		return errors.New("source_system is required")
	}
	if strings.TrimSpace(s.ScopeKind) == "" {
		return errors.New("scope_kind is required")
	}
	if strings.TrimSpace(s.CollectorKind) == "" {
		return errors.New("collector_kind is required")
	}
	if strings.TrimSpace(s.GenerationID) == "" {
		return errors.New("generation_id is required")
	}
	if s.ObservedAt.IsZero() {
		return errors.New("observed_at is required and must be non-zero")
	}
	if len(s.Facts) == 0 {
		return errors.New("scope must contain at least one fact")
	}
	for i, fct := range s.Facts {
		if err := fct.validate(); err != nil {
			return fmt.Errorf("fact[%d]: %w", i, err)
		}
	}
	return nil
}

func (f Fact) validate() error {
	if strings.TrimSpace(f.FactKind) == "" {
		return errors.New("fact_kind is required")
	}
	if strings.TrimSpace(f.StableFactKey) == "" {
		return errors.New("stable_fact_key is required")
	}
	if f.Payload == nil {
		return errors.New("payload is required")
	}
	if strings.TrimSpace(f.SourceURI) == "" {
		return errors.New("source_uri is required")
	}
	return nil
}
