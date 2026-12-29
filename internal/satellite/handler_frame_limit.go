// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package satellite

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/eshu-hq/eshu-collector-git/internal/facts"
	"github.com/eshu-hq/eshu-collector-git/internal/repositoryidentity"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

type rawBodyTarget struct {
	body         string
	path         string
	isFileSource bool
}

// extractRawBodyTarget identifies a downgradable whole-file raw body on a
// non-tombstone fact envelope: content_body on "content" facts, or
// parsed_file_data.source on "file" facts (which parsers such as JSON, YAML,
// and HCL echo alongside parsed metadata). Tombstones, empty bodies, and all
// other fact kinds return ok=false.
func extractRawBodyTarget(env facts.Envelope) (rawBodyTarget, bool) {
	if env.IsTombstone || env.Payload == nil {
		return rawBodyTarget{}, false
	}
	switch env.FactKind {
	case "content":
		body, ok := env.Payload["content_body"].(string)
		if !ok || body == "" {
			return rawBodyTarget{}, false
		}
		path, _ := env.Payload["content_path"].(string)
		return rawBodyTarget{body: body, path: path, isFileSource: false}, true
	case "file":
		parsed, ok := env.Payload["parsed_file_data"].(map[string]any)
		if !ok || parsed == nil {
			return rawBodyTarget{}, false
		}
		source, ok := parsed["source"].(string)
		if !ok || source == "" {
			return rawBodyTarget{}, false
		}
		path, _ := env.Payload["relative_path"].(string)
		return rawBodyTarget{body: source, path: path, isFileSource: true}, true
	default:
		return rawBodyTarget{}, false
	}
}

// emitFact converts env and writes it, downgrading an oversized whole-file raw
// body (content.content_body or file.parsed_file_data.source) to metadata-only
// ("") so one large file cannot kill the generation. The input payload and any
// nested parsed_file_data map are never mutated; content_entity, tombstone,
// empty-body, and non-raw-body facts are never downgraded.
func (h Handler) emitFact(
	ctx context.Context, emitter *stream.Emitter, env facts.Envelope,
	req collector.Request, repo repositoryidentity.Metadata, repoPath string,
	observedAt time.Time, withheld *contentWithheld,
) error {
	if withheld == nil {
		withheld = &contentWithheld{}
	}
	target, downgradable := extractRawBodyTarget(env)
	if downgradable && h.MaxFrameBytes > 0 && int64(len(target.body)) > h.MaxFrameBytes {
		return h.emitWithheldRawBody(ctx, emitter, env, target, req, repo, repoPath, observedAt, withheld)
	}
	err := emitter.EmitFact(ConvertFact(env, req.Claim, repo, repoPath, observedAt))
	if err != nil && downgradable && errors.Is(err, stream.ErrFrameTooLarge) {
		return h.emitWithheldRawBody(ctx, emitter, env, target, req, repo, repoPath, observedAt, withheld)
	}
	return err
}

func (h Handler) emitWithheldRawBody(
	ctx context.Context, emitter *stream.Emitter, env facts.Envelope, target rawBodyTarget,
	req collector.Request, repo repositoryidentity.Metadata, repoPath string,
	observedAt time.Time, withheld *contentWithheld,
) error {
	payload := cloneMapAll(env.Payload)
	if target.isFileSource {
		parsed, _ := env.Payload["parsed_file_data"].(map[string]any)
		parsedCopy := cloneMapAll(parsed)
		parsedCopy["source"] = ""
		payload["parsed_file_data"] = parsedCopy
	} else {
		payload["content_body"] = ""
	}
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
		h.Logger.WarnContext(ctx, "content_body_withheld_frame_limit",
			slog.String("repository_id", repo.ID),
			slog.String("scope_id", req.Claim.Scope.ID),
			slog.String("generation_id", req.Claim.GenerationID),
			slog.String("fact_kind", env.FactKind),
			slog.String("content_path", target.path),
			slog.Int("body_bytes", len(target.body)),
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
// anything else logs the failure class and returns terminalFailure. Never logs
// a body.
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
