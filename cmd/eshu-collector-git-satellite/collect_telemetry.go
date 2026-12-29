// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/eshu-hq/eshu-collector-git/internal/satellite"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-collector-git/internal/tfstate"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
	sdkotel "github.com/eshu-hq/eshu-sdk/otel"
)

const (
	collectorServiceName = "eshu-collector-git"
	collectorScopeName   = "github.com/eshu-hq/eshu-collector-git"
)

// newCollectRuntime bootstraps canonical collector telemetry for one request:
// W3C trace context from req.TraceContext (TRACEPARENT/TRACESTATE env
// fallback), an in-process ManualReader meter provider, optional bounded
// OTLP span export, and the canonical JSON logger on stderr. Every satellite
// instrument (telemetry.NewInstruments plus the Terraform-state discovery
// candidates counter) is registered on the bootstrapped meter so its deltas
// relay to the host through Terminal.Telemetry.
func newCollectRuntime(
	ctx context.Context,
	req collector.Request,
	stderr io.Writer,
) (context.Context, *sdkotel.CollectorRuntime, *telemetry.Instruments, error) {
	if stderr == nil {
		stderr = os.Stderr
	}
	rtCtx, rt, err := sdkotel.BootstrapCollector(ctx, sdkotel.CollectorConfig{
		ServiceName:    collectorServiceName,
		ServiceVersion: satellite.Version(),
		Component:      "collector",
		RuntimeRole:    "collector",
		LogWriter:      stderr,
	}, req)
	if err != nil {
		return ctx, nil, nil, fmt.Errorf("collect: bootstrap telemetry: %w", err)
	}
	meter := rt.Meter(collectorScopeName)
	instruments, err := telemetry.NewInstruments(meter)
	if err != nil {
		_ = rt.Shutdown(context.WithoutCancel(rtCtx))
		return ctx, nil, nil, fmt.Errorf("collect: register instruments: %w", err)
	}
	if _, err := tfstate.NewDiscoveryMetrics(meter); err != nil {
		_ = rt.Shutdown(context.WithoutCancel(rtCtx))
		return ctx, nil, nil, fmt.Errorf("collect: register discovery metrics: %w", err)
	}
	return rtCtx, rt, instruments, nil
}

// bootstrappedCollectHandler wraps satellite.Handler with per-request
// telemetry bootstrap. Bootstrap must happen inside the stream handler
// because only there is the decoded collector.Request (and its W3C
// TraceContext) available; stream.Run owns stdin decoding. After the handler
// returns, metric deltas are attached to Terminal.Telemetry and spans are
// flushed through the bounded, non-fatal CollectorRuntime.Shutdown.
func bootstrappedCollectHandler(stderr io.Writer, maxFrameBytes int64) stream.Handler {
	return func(ctx context.Context, req collector.Request, emitter *stream.Emitter) (stream.Terminal, error) {
		rtCtx, rt, instruments, err := newCollectRuntime(ctx, req, stderr)
		if err != nil {
			return stream.Terminal{}, err
		}
		defer func() {
			if shutdownErr := rt.Shutdown(context.WithoutCancel(rtCtx)); shutdownErr != nil && rt.Logger != nil {
				rt.Logger.WarnContext(rtCtx, "telemetry shutdown incomplete; span export may be partial")
			}
		}()

		handler := satellite.Handler{
			Tracer:        rt.Tracer(collectorScopeName),
			Instruments:   instruments,
			Logger:        rt.Logger,
			MaxFrameBytes: maxFrameBytes,
		}
		terminal, err := handler.Handle(rtCtx, req, emitter)
		if err != nil {
			return terminal, err
		}
		deltas, telErr := rt.CollectTelemetry(context.WithoutCancel(rtCtx))
		if telErr != nil {
			if rt.Logger != nil {
				rt.Logger.WarnContext(rtCtx, "telemetry snapshot failed; terminal carries no metric deltas")
			}
			return terminal, nil
		}
		terminal.Telemetry = deltas
		return terminal, nil
	}
}
