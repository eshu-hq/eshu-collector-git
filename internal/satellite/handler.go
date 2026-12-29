// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/discovery"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/preparse"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/prescancache"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/scipprebuilt"
	"github.com/eshu-hq/eshu-collector-git/internal/repo/git/workspace"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

// Handler serves collector-sdk/v1alpha4 streaming collection claims for Git
// repositories.
type Handler struct {
	Tracer      trace.Tracer
	Instruments *telemetry.Instruments
	Logger      *slog.Logger
	Now         func() time.Time
	// MaxFrameBytes is the NDJSON frame byte budget the emitter enforces
	// (wired from the same -max-frame-bytes flag as stream.RunOptions).
	// Zero disables the oversized-body fast path; the ErrFrameTooLarge
	// fallback downgrade still applies.
	MaxFrameBytes int64
}

// contentWithheld counts metadata-only content downgrades in one generation.
type contentWithheld struct{ count int }

// Handle implements stream.Handler: decodes stdin Request.Config, prepares or
// inspects the repository workspace, evaluates delta/preparse decisions, runs
// discovery + eshu-parser + SCIP + content redaction + fact building, streams
// every fact via emitter.EmitFact, and closes with share-safe Terminal metadata.
func (h Handler) Handle(
	ctx context.Context,
	req collector.Request,
	emitter *stream.Emitter,
) (stream.Terminal, error) {
	startedAt := h.now()
	tracer := h.tracer()
	ctx, span := tracer.Start(ctx, "git.satellite.collect", trace.WithAttributes(
		attribute.String(telemetry.LogKeyScopeID, req.Claim.Scope.ID),
		attribute.String(telemetry.LogKeyGenerationID, req.Claim.GenerationID),
	))
	defer span.End()

	cfg, err := DecodeRequestConfig(req.Config)
	if err != nil {
		return h.terminalFailure(req, emitter, "invalid_config", false, startedAt)
	}

	if err := emitter.EmitStatus(collector.Status{Class: collector.StatusProgress}); err != nil {
		return stream.Terminal{}, err
	}

	prep, cleanup, err := h.prepareWorkspace(ctx, cfg)
	if cleanup != nil {
		defer cleanup()
	}
	if err != nil {
		return h.terminalFailure(req, emitter, "workspace_prepare_failed", true, startedAt)
	}

	repoName := cfg.DisplayName
	if repoName == "" {
		repoName = filepath.Base(prep.repoPath)
	}
	repoMeta, err := repositoryidentity.MetadataFor(repoName, prep.repoPath, cfg.RemoteURL)
	if err != nil {
		return h.terminalFailure(req, emitter, "repository_identity_failed", false, startedAt)
	}

	gitRefs := prep.gitRefs
	if len(gitRefs) == 0 && workspace.HasGitMarker(prep.gitTreePath) {
		if refs, refErr := git.LocalGitRefs(ctx, prep.gitTreePath); refErr == nil {
			gitRefs = refs
		}
	}

	preScanCacheDir := ""
	if cfg.ReposDir != "" {
		preScanCacheDir = filepath.Join(cfg.ReposDir, prescancache.CacheDirName)
	}

	snapshotter := git.NativeRepositorySnapshotter{
		DiscoveryOptions: discovery.Options{
			IgnoredPathGlobs:   cfg.IgnoredPathGlobs,
			PreservedPathGlobs: cfg.PreservedPathGlobs,
		},
		SCIP: git.SnapshotSCIPConfig{
			Enabled:   cfg.SCIPEnabled,
			Languages: cfg.SCIPLanguages,
		},
		ParseWorkers:      cfg.ParseWorkers,
		EmitDataflow:      cfg.EmitDataflow,
		SCIPArtifactPaths: cfg.SCIPArtifactPaths,
		GoTypesEnabled:    cfg.GoTypesEnabled,
		PreScanCacheDir:   preScanCacheDir,
		Now:               h.now,
		Tracer:            tracer,
		Instruments:       h.Instruments,
		Logger:            h.Logger,
	}

	if prebuiltArtifacts, _ := scipprebuilt.Discover(prep.repoPath, cfg.SCIPArtifactPaths); len(prebuiltArtifacts) > 0 {
		snapshotter.SCIPArtifactDigests = scipprebuilt.Digests(prebuiltArtifacts)
	}

	preparseCfg := git.PreparseConfigFor(snapshotter, git.PreparseSyncOptions{
		DependencyMode:     cfg.IsDependency,
		DependencyName:     cfg.DependencyName,
		DependencyLanguage: cfg.DependencyLanguage,
		GitlabHost:         cfg.GitlabHost,
	}, nil, nil)
	configDigest := preparse.ConfigDigest(preparseCfg)
	defaultBranch := git.RepositoryDefaultBranch(gitRefs)
	preparseID := preparse.Identity(git.GenerationContentVersion(), prep.sourceCommitSHA, defaultBranch, preparseCfg)

	preparseDecision := ""
	if cfg.Reconcile && cfg.MaxSkips > 0 {
		outcome := preparse.Decide(preparse.Input{
			Reason:            cfg.ReconcileReason,
			Active:            cfg.ActiveGeneration,
			RemoteCommit:      prep.sourceCommitSHA,
			Identity:          preparseID,
			HasSubmodules:     workspace.HasGitmodules(prep.repoPath),
			MaxSkips:          cfg.MaxSkips,
			StampWithoutParse: cfg.StampWithoutParse,
			StampProven:       cfg.StampProven,
		}, func() (bool, error) {
			if !workspace.HasGitMarker(prep.gitTreePath) {
				return false, nil
			}
			return workspace.IsCleanWorktree(ctx, prep.gitTreePath)
		})
		preparseDecision = string(outcome)
		if h.Instruments != nil && h.Instruments.ReconcileParseSkipDecisions != nil {
			h.Instruments.ReconcileParseSkipDecisions.Add(ctx, 1, metric.WithAttributes(
				attribute.String(telemetry.MetricDimensionOutcome, preparseDecision),
			))
		}
		if outcome == preparse.OutcomeSkipped || outcome == preparse.OutcomeStamped {
			if err := emitter.EmitStatus(collector.Status{
				Class:           collector.StatusComplete,
				SourceLatencyMS: latencyMS(startedAt, h.now()),
			}); err != nil {
				return stream.Terminal{}, err
			}
			return stream.Terminal{
				ProtocolVersion: collector.ProtocolVersionV1Alpha4,
				State:           collector.ResultUnchanged,
				Claim:           req.Claim,
				Generation: collector.Generation{
					ID:         req.Claim.GenerationID,
					ObservedAt: startedAt.UTC(),
				},
				Metadata: buildTerminalMetadata(
					prep.sourceCommitSHA,
					preparseID,
					preparseDecision,
					configDigest,
					false,
					"",
					"",
					nil,
					false,
					nil,
				),
			}, nil
		}
	}

	selected := git.SelectedRepository{
		RepoPath:             prep.repoPath,
		GitTreePath:          prep.gitTreePath,
		RemoteURL:            cfg.RemoteURL,
		IsDependency:         cfg.IsDependency,
		DisplayName:          repoName,
		Language:             cfg.Language,
		FileTargets:          cfg.FileTargets,
		DeletedRelativePaths: cfg.DeletedRelativePaths,
		GitRefs:              gitRefs,
		Reconcile:            cfg.Reconcile,
		ReconcileReason:      cfg.ReconcileReason,
		DefaultBranchChanged: cfg.DefaultBranchChanged,
		SourceCommitSHA:      prep.sourceCommitSHA,
		Ref:                  cfg.Ref,
	}

	deltaFallbackReason := ""
	if len(cfg.FileTargets) == 0 && (cfg.DeltaBaselineCommitSHA != "" || cfg.DeltaUnionBaseCommitSHA != "") {
		if workspace.HasGitMarker(prep.gitTreePath) {
			var delta workspace.DeltaResult
			if cfg.DeltaIncremental {
				delta = workspace.ResolveIncrementalDelta(
					ctx,
					prep.gitTreePath,
					cfg.DeltaBaselineCommitSHA,
					cfg.DeltaUnionBaseCommitSHA,
					prep.sourceCommitSHA,
					cfg.Reconcile,
					cfg.DefaultBranchChanged,
				)
			} else {
				delta = workspace.ResolveDelta(
					ctx,
					prep.gitTreePath,
					cfg.DeltaBaselineCommitSHA,
					cfg.DeltaUnionBaseCommitSHA,
					prep.sourceCommitSHA,
					cfg.Reconcile,
					cfg.DefaultBranchChanged,
				)
			}
			deltaFallbackReason = delta.FallbackReason
			if delta.Delta {
				selected.Delta = true
				selected.DeltaIncremental = cfg.DeltaIncremental
				selected.FileTargets = remapTargets(prep.gitTreePath, prep.repoPath, delta.ChangedFileTargets)
				selected.DeletedRelativePaths = delta.DeletedRelativePaths
				selected.DeltaBaselineCommitSHA = delta.BaselineCommitSHA
				selected.DeltaUnionBaseCommitSHA = delta.UnionBaseCommitSHA
			}
		} else {
			deltaFallbackReason = workspace.DeltaFallbackNoBaseline
		}
	} else if len(cfg.FileTargets) > 0 || len(cfg.DeletedRelativePaths) > 0 {
		selected.Delta = true
		selected.DeltaBaselineCommitSHA = cfg.DeltaBaselineCommitSHA
		selected.DeltaUnionBaseCommitSHA = cfg.DeltaUnionBaseCommitSHA
		if cfg.DeltaIncremental {
			switch {
			case cfg.DeltaBaselineCommitSHA != "" && workspace.HasGitMarker(prep.gitTreePath):
				// Validate host-supplied git baselines and the 50% cumulative
				// valve fail-closed before stamping delta_incremental.
				validated := workspace.ResolveIncrementalDelta(
					ctx,
					prep.gitTreePath,
					cfg.DeltaBaselineCommitSHA,
					cfg.DeltaUnionBaseCommitSHA,
					prep.sourceCommitSHA,
					cfg.Reconcile,
					cfg.DefaultBranchChanged,
				)
				if !validated.Delta {
					deltaFallbackReason = validated.FallbackReason
					selected.Delta = false
					selected.FileTargets = nil
					selected.DeletedRelativePaths = nil
					selected.DeltaBaselineCommitSHA = ""
					selected.DeltaUnionBaseCommitSHA = ""
				} else {
					selected.DeltaIncremental = true
					selected.DeltaBaselineCommitSHA = validated.BaselineCommitSHA
					selected.DeltaUnionBaseCommitSHA = validated.UnionBaseCommitSHA
				}
			case cfg.DeltaBaselineCommitSHA != "":
				selected.DeltaIncremental = true
			case !workspace.HasGitMarker(prep.gitTreePath) || prep.repoPath != prep.gitTreePath:
				// Unfenced host-computed filesystem delta (non-git or managed
				// copy validated by host fsmanifest's 50% threshold).
				selected.DeltaIncremental = true
			default:
				if clean, err := workspace.IsCleanWorktree(ctx, prep.gitTreePath); err == nil && !clean {
					selected.DeltaIncremental = true
				}
			}
		}
	}

	if !selected.Delta {
		selected.PreparseIdentity = preparseID
	}

	snapCtx, degradation := git.WithSnapshotDegradation(ctx)
	snapshot, err := snapshotter.SnapshotRepository(snapCtx, selected)
	if err != nil {
		return h.terminalFailure(req, emitter, "snapshot_failed", false, startedAt)
	}
	if _, degraded := degradation.Degraded(); degraded {
		snapshot.PreparseIdentity = ""
	}
	if h.Instruments != nil && h.Instruments.ReposSnapshotted != nil {
		h.Instruments.ReposSnapshotted.Add(ctx, 1, metric.WithAttributes(attribute.String("status", "success")))
	}
	if h.Instruments != nil && h.Instruments.RepoSnapshotDuration != nil {
		h.Instruments.RepoSnapshotDuration.Record(ctx, h.now().Sub(startedAt).Seconds())
	}

	recorder := &git.StreamRecorder{
		Instruments: h.Instruments,
		Logger:      h.Logger,
	}
	emitStart := h.now()
	withheld := &contentWithheld{}
	lastFactKind := ""
	summary, err := git.StreamFacts(
		ctx,
		prep.repoPath,
		repoMeta,
		req.Claim.SourceRunID,
		req.Claim.Scope.ID,
		req.Claim.GenerationID,
		startedAt.UTC(),
		snapshot,
		cfg.IsDependency,
		cfg.Ref,
		recorder,
		func(env facts.Envelope) error {
			lastFactKind = env.FactKind
			return h.emitFact(ctx, emitter, env, req, repoMeta, prep.repoPath, startedAt.UTC(), withheld)
		},
	)
	if err != nil {
		return h.streamFactsFailure(ctx, req, emitter, err, lastFactKind, startedAt)
	}
	h.logContentWithheldSummary(ctx, req, repoMeta, withheld)
	if h.Instruments != nil && h.Instruments.FactsEmitted != nil {
		h.Instruments.FactsEmitted.Add(ctx, summary.FactCount)
	}
	if h.Instruments != nil && h.Instruments.FactEmitDuration != nil {
		h.Instruments.FactEmitDuration.Record(ctx, h.now().Sub(emitStart).Seconds())
	}

	effectivePreparseID := snapshot.PreparseIdentity
	if summary.StreamDropped || selected.Delta {
		effectivePreparseID = ""
	}

	if err := emitter.EmitStatus(collector.Status{
		Class:           collector.StatusComplete,
		FactCount:       int(summary.FactCount),
		SourceLatencyMS: latencyMS(startedAt, h.now()),
	}); err != nil {
		return stream.Terminal{}, err
	}

	return stream.Terminal{
		ProtocolVersion: collector.ProtocolVersionV1Alpha4,
		State:           collector.ResultComplete,
		Claim:           req.Claim,
		Generation: collector.Generation{
			ID:            req.Claim.GenerationID,
			ObservedAt:    startedAt.UTC(),
			FreshnessHint: summary.FreshnessHint,
		},
		Metadata: buildTerminalMetadata(
			snapshot.HeadCommitSHA,
			effectivePreparseID,
			preparseDecision,
			configDigest,
			snapshot.Delta,
			deltaFallbackReason,
			summary.FreshnessHint,
			sanitizeAdvisory(snapshot.DiscoveryAdvisory, repoMeta),
			summary.StreamDropped,
			summary.DroppedPaths,
		),
	}, nil
}

// emitFact converts env and writes it, downgrading an oversized content body
// to metadata-only (content_body="") so one large file cannot kill the
// generation. The input payload is never mutated; file, content_entity,
// tombstone, and empty-body facts are never downgraded.
func (h Handler) emitFact(
	ctx context.Context, emitter *stream.Emitter, env facts.Envelope,
	req collector.Request, repo repositoryidentity.Metadata, repoPath string,
	observedAt time.Time, withheld *contentWithheld,
) error {
	if withheld == nil {
		withheld = &contentWithheld{}
	}
	body, downgradable := "", false
	if env.FactKind == "content" && !env.IsTombstone {
		body, downgradable = env.Payload["content_body"].(string)
		downgradable = downgradable && body != ""
	}
	if downgradable && h.MaxFrameBytes > 0 && int64(len(body)) > h.MaxFrameBytes {
		return h.emitWithheldContent(ctx, emitter, env, body, req, repo, repoPath, observedAt, withheld)
	}
	err := emitter.EmitFact(ConvertFact(env, req.Claim, repo, repoPath, observedAt))
	if err != nil && downgradable && errors.Is(err, stream.ErrFrameTooLarge) {
		return h.emitWithheldContent(ctx, emitter, env, body, req, repo, repoPath, observedAt, withheld)
	}
	return err
}

func (h Handler) emitWithheldContent(
	ctx context.Context, emitter *stream.Emitter, env facts.Envelope, body string,
	req collector.Request, repo repositoryidentity.Metadata, repoPath string,
	observedAt time.Time, withheld *contentWithheld,
) error {
	payload := cloneMapAll(env.Payload)
	payload["content_body"] = ""
	downgraded := env
	downgraded.Payload = payload
	if err := emitter.EmitFact(ConvertFact(downgraded, req.Claim, repo, repoPath, observedAt)); err != nil {
		return err
	}
	withheld.count++
	if h.Instruments != nil && h.Instruments.ContentBodyWithheld != nil {
		h.Instruments.ContentBodyWithheld.Add(ctx, 1, metric.WithAttributes(
			attribute.String(telemetry.MetricDimensionReason, "frame_limit")))
	}
	if h.Logger != nil && withheld.count <= 10 {
		path, _ := env.Payload["content_path"].(string)
		h.Logger.WarnContext(ctx, "content_body_withheld_frame_limit",
			slog.String("repository_id", repo.ID),
			slog.String("scope_id", req.Claim.Scope.ID),
			slog.String("generation_id", req.Claim.GenerationID),
			slog.String("content_path", path),
			slog.Int("body_bytes", len(body)),
			slog.Int64("frame_limit", h.MaxFrameBytes))
	}
	return nil
}

func (h Handler) logContentWithheldSummary(ctx context.Context, req collector.Request, repo repositoryidentity.Metadata, withheld *contentWithheld) {
	if h.Logger == nil || withheld == nil || withheld.count == 0 {
		return
	}
	h.Logger.WarnContext(ctx, "content_body_withheld_summary",
		slog.String("repository_id", repo.ID),
		slog.String("scope_id", req.Claim.Scope.ID),
		slog.String("generation_id", req.Claim.GenerationID),
		slog.Int("withheld_count", withheld.count),
		slog.Int64("frame_limit", h.MaxFrameBytes))
}

// streamFactsFailure classifies an unrecoverable StreamFacts error. Cancel
// and broken-writer errors cannot be framed, so they propagate untouched;
// anything else closes with a clean terminal failure. Never logs a body.
func (h Handler) streamFactsFailure(
	ctx context.Context, req collector.Request, emitter *stream.Emitter,
	err error, factKind string, startedAt time.Time,
) (stream.Terminal, error) {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
		errors.Is(err, stream.ErrWriteFailed) || errors.Is(err, stream.ErrEmitterClosed) {
		return stream.Terminal{}, err
	}
	failureClass := "stream_facts_failed"
	if errors.Is(err, stream.ErrFrameTooLarge) {
		failureClass = "frame_too_large"
	}
	if h.Logger != nil {
		h.Logger.WarnContext(ctx, "stream_facts_failed",
			slog.String("fact_kind", factKind),
			slog.String("failure_class", failureClass),
			slog.String("error", err.Error()))
	}
	return h.terminalFailure(req, emitter, failureClass, false, startedAt)
}

func (h Handler) now() time.Time {
	if h.Now != nil {
		return h.Now()
	}
	return time.Now()
}

func (h Handler) tracer() trace.Tracer {
	if h.Tracer != nil {
		return h.Tracer
	}
	return otel.Tracer("github.com/eshu-hq/eshu-collector-git/internal/satellite")
}
