// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package parserfixture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/replay"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git"
	"github.com/eshu-hq/eshu-parser"
	"github.com/eshu-hq/eshu-sdk/parsercontract/fingerprint"
)

const (
	parserFactSourceSystem  = "git"
	parserFactCollectorKind = "git"
	parserFactScopeKind     = "repository"
)

var emitterObservedAt = time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)

// EmitterOptions configures one record-time parser-fact emission pass over a
// source tree.
type EmitterOptions struct {
	ScopeID      string
	RepoID       string
	TreePath     string
	GenerationID string
}

// Emitter runs the real eshu-parser over a source tree and yields the
// file-fact envelopes produced by git.ParserFileFactEnvelope.
type Emitter struct {
	opts     EmitterOptions
	engine   *parser.Engine
	registry parser.Registry
}

// NewEmitter validates opts, constructs the default parser engine, and returns
// a ready Emitter.
func NewEmitter(opts EmitterOptions) (*Emitter, error) {
	if strings.TrimSpace(opts.ScopeID) == "" {
		return nil, errors.New("parserfixture: scope_id is required")
	}
	if strings.TrimSpace(opts.RepoID) == "" {
		return nil, errors.New("parserfixture: repo_id is required")
	}
	if strings.TrimSpace(opts.TreePath) == "" {
		return nil, errors.New("parserfixture: tree path is required")
	}
	info, err := os.Stat(opts.TreePath)
	if err != nil {
		return nil, fmt.Errorf("parserfixture: stat tree %q: %w", opts.TreePath, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("parserfixture: tree %q is not a directory", opts.TreePath)
	}
	absTree, err := filepath.Abs(opts.TreePath)
	if err != nil {
		return nil, fmt.Errorf("parserfixture: resolve tree %q: %w", opts.TreePath, err)
	}
	opts.TreePath = absTree
	if strings.TrimSpace(opts.GenerationID) == "" {
		opts.GenerationID = replay.DerivedGenerationID(opts.ScopeID)
	}
	registry := parser.DefaultRegistry()
	engine, err := parser.NewEngine(registry, parser.NewRuntime())
	if err != nil {
		return nil, fmt.Errorf("parserfixture: build parser engine: %w", err)
	}
	return &Emitter{opts: opts, engine: engine, registry: registry}, nil
}

// Emit parses every registry-recognized file under opts.TreePath in sorted
// order and returns the envelopes alongside a deterministic SHA-256 source
// digest over every parsed file's relative path and raw bytes.
func (e *Emitter) Emit(ctx context.Context) ([]facts.Envelope, string, error) {
	paths, err := e.parseablePaths()
	if err != nil {
		return nil, "", err
	}
	envelopes := make([]facts.Envelope, 0, len(paths))
	digest := sha256.New()
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, "", fmt.Errorf("parserfixture: %w", err)
		}
		parsed, parseErr := e.engine.ParsePath(e.opts.TreePath, path, false, parser.Options{})
		if parseErr != nil {
			continue
		}
		raw, readErr := os.ReadFile(path) // #nosec G304 -- path walked under operator-supplied tree root
		if readErr == nil {
			rel, _ := filepath.Rel(e.opts.TreePath, path)
			_, _ = digest.Write([]byte(filepath.ToSlash(rel) + "\x00"))
			_, _ = digest.Write(raw)
			_, _ = digest.Write([]byte{0})
		}
		env := git.ParserFileFactEnvelope(
			e.opts.TreePath,
			e.opts.RepoID,
			e.opts.ScopeID,
			e.opts.GenerationID,
			emitterObservedAt,
			parsed,
			false,
		)
		envelopes = append(envelopes, env)
	}
	if len(envelopes) == 0 {
		return nil, "", fmt.Errorf("parserfixture: no parseable files under %q", e.opts.TreePath)
	}
	return envelopes, hex.EncodeToString(digest.Sum(nil)), nil
}

func (e *Emitter) parseablePaths() ([]string, error) {
	var paths []string
	walkErr := filepath.WalkDir(e.opts.TreePath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if _, ok := e.registry.LookupByPath(path); !ok {
			return nil
		}
		paths = append(paths, path)
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("parserfixture: walk tree %q: %w", e.opts.TreePath, walkErr)
	}
	sort.Strings(paths)
	return paths, nil
}

// RecordBytes produces canonical parser-fixture JSON bytes for Emitter without
// writing to disk.
func RecordBytes(ctx context.Context, emitter *Emitter, repoRoot string) ([]byte, error) {
	if emitter == nil {
		return nil, errors.New("parserfixture: emitter is required")
	}
	envelopes, sourceSHA, err := emitter.Emit(ctx)
	if err != nil {
		return nil, err
	}
	recorded := make([]Fact, 0, len(envelopes))
	for _, env := range envelopes {
		recorded = append(recorded, toFact(env))
	}
	file := File{
		Language:      parserFactSourceSystem,
		SchemaVersion: SchemaVersionV1,
		SourceSHA256:  sourceSHA,
		Scope: Scope{
			ScopeID:       emitter.opts.ScopeID,
			SourceSystem:  parserFactSourceSystem,
			ScopeKind:     parserFactScopeKind,
			CollectorKind: parserFactCollectorKind,
			GenerationID:  emitter.opts.GenerationID,
			ObservedAt:    emitterObservedAt,
			RepoID:        emitter.opts.RepoID,
			Facts:         recorded,
		},
	}
	raw, err := json.Marshal(file)
	if err != nil {
		return nil, fmt.Errorf("parserfixture: marshal fixture: %w", err)
	}
	canonical, err := replay.Canonicalize(raw, canonicalOptions())
	if err != nil {
		return nil, fmt.Errorf("parserfixture: canonicalize fixture: %w", err)
	}
	if strings.TrimSpace(repoRoot) != "" {
		canonical, err = portableize(canonical, repoRoot)
		if err != nil {
			return nil, err
		}
	}
	if _, err := ParseAndValidate(canonical); err != nil {
		return nil, fmt.Errorf("parserfixture: recorded fixture is invalid: %w", err)
	}
	return canonical, nil
}

// Record writes canonical parser-fixture JSON to path.
func Record(ctx context.Context, emitter *Emitter, path, repoRoot string) error {
	if strings.TrimSpace(path) == "" {
		return errors.New("parserfixture: output path is required")
	}
	canonical, err := RecordBytes(ctx, emitter, repoRoot)
	if err != nil {
		return err
	}
	if err := os.WriteFile(path, canonical, 0o644); err != nil { // #nosec G306 -- committed test fixture, not a secret
		return fmt.Errorf("parserfixture: write %q: %w", path, err)
	}
	return nil
}

// DurablePayload collapses wall-clock fingerprint timing to zero for durable
// recordings.
func DurablePayload(payload map[string]any) map[string]any {
	pfd, ok := payload["parsed_file_data"].(map[string]any)
	if !ok {
		return payload
	}
	stats, ok := pfd[fingerprint.StatsKey].(map[string]any)
	if !ok {
		return payload
	}
	if _, ok := stats["micros_total"]; !ok {
		return payload
	}
	out := make(map[string]any, len(payload))
	for k, v := range payload {
		out[k] = v
	}
	pfdCopy := make(map[string]any, len(pfd))
	for k, v := range pfd {
		pfdCopy[k] = v
	}
	statsCopy := make(map[string]any, len(stats))
	for k, v := range stats {
		statsCopy[k] = v
	}
	statsCopy["micros_total"] = int64(0)
	pfdCopy[fingerprint.StatsKey] = statsCopy
	out["parsed_file_data"] = pfdCopy
	return out
}

func toFact(env facts.Envelope) Fact {
	sourceSystem := env.SourceRef.SourceSystem
	if sourceSystem == env.CollectorKind {
		sourceSystem = ""
	}
	sourceRecordID := env.SourceRef.SourceRecordID
	if sourceRecordID == env.StableFactKey {
		sourceRecordID = ""
	}
	return Fact{
		FactKind:         env.FactKind,
		StableFactKey:    env.StableFactKey,
		SchemaVersion:    env.SchemaVersion,
		CollectorKind:    env.CollectorKind,
		FencingToken:     env.FencingToken,
		SourceConfidence: env.SourceConfidence,
		Payload:          DurablePayload(env.Payload),
		SourceSystem:     sourceSystem,
		SourceURI:        env.SourceRef.SourceURI,
		SourceRecordID:   sourceRecordID,
	}
}
