// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"go.opentelemetry.io/otel"

	collectorgit "github.com/eshu-hq/eshu-collector-git"
	"github.com/eshu-hq/eshu-collector-git/internal/replay/parserfixture"
	"github.com/eshu-hq/eshu-collector-git/internal/satellite"
	"github.com/eshu-hq/eshu-collector-git/internal/telemetry"
	"github.com/eshu-hq/eshu-parser"
	"github.com/eshu-hq/eshu-sdk/collector"
	"github.com/eshu-hq/eshu-sdk/collector/seed"
	"github.com/eshu-hq/eshu-sdk/collector/stream"
)

const defaultSatelliteMaxFrameBytes int64 = 16 << 20

type versionOutput struct {
	Version              string `json:"version"`
	ParserVersion        string `json:"parser_version"`
	ProtocolVersion      string `json:"protocol_version"`
	ContentPolicyPattern string `json:"content_policy_pattern"`
	ContentPolicyDigest  string `json:"content_policy_digest"`
}

type contentPolicyOutput struct {
	ContentPolicyPattern string `json:"content_policy_pattern"`
	ContentPolicyDigest  string `json:"content_policy_digest"`
}

func runCollect(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
) error {
	flags := flag.NewFlagSet("collect", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Bool("sdk-stdio", true, "read one collector-sdk/v1alpha4 request from stdin and stream NDJSON frames to stdout")
	maxReq := flags.Int64("max-request-bytes", stream.DefaultMaxRequestBytes, "maximum stdin request size in bytes")
	maxFrame := flags.Int64("max-frame-bytes", defaultSatelliteMaxFrameBytes, "maximum NDJSON frame size in bytes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("collect: unexpected argument %q", flags.Arg(0))
	}

	instruments, _ := telemetry.NewInstruments(otel.Meter("github.com/eshu-hq/eshu-collector-git"))
	logger := slog.New(slog.NewJSONHandler(stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	handler := satellite.Handler{
		Tracer:        otel.Tracer("github.com/eshu-hq/eshu-collector-git"),
		Instruments:   instruments,
		Logger:        logger,
		MaxFrameBytes: *maxFrame,
	}
	return stream.Run(ctx, stdin, stdout, handler.Handle, stream.RunOptions{
		MaxRequestBytes: *maxReq,
		MaxFrameBytes:   *maxFrame,
	})
}

func runVersion(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "emit version metadata as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("version: unexpected argument %q", flags.Arg(0))
	}

	info := versionOutput{
		Version:              satellite.Version(),
		ParserVersion:        satellite.ParserVersion(),
		ProtocolVersion:      collector.ProtocolVersionV1Alpha4,
		ContentPolicyPattern: satellite.ContentPolicyPattern(),
		ContentPolicyDigest:  satellite.ContentPolicyDigest(),
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		return enc.Encode(info)
	}
	_, err := fmt.Fprintf(stdout, "eshu-collector-git-satellite %s (parser=%s protocol=%s content_policy_sha256=%s)\n",
		info.Version, info.ParserVersion, info.ProtocolVersion, info.ContentPolicyDigest)
	return err
}

func runContentPolicy(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("content-policy", flag.ContinueOnError)
	flags.SetOutput(stderr)
	asJSON := flags.Bool("json", false, "emit content policy metadata as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("content-policy: unexpected argument %q", flags.Arg(0))
	}

	out := contentPolicyOutput{
		ContentPolicyPattern: satellite.ContentPolicyPattern(),
		ContentPolicyDigest:  satellite.ContentPolicyDigest(),
	}
	if *asJSON {
		enc := json.NewEncoder(stdout)
		enc.SetEscapeHTML(false)
		return enc.Encode(out)
	}
	_, err := fmt.Fprintf(stdout, "pattern=%s\nsha256=%s\n", out.ContentPolicyPattern, out.ContentPolicyDigest)
	return err
}

func runAdmissionTable(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("admission-table", flag.ContinueOnError)
	flags.SetOutput(stderr)
	checkFile := flags.String("check-file", "", "compare generated admission table markdown against an existing file and fail on drift")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("admission-table: unexpected argument %q", flags.Arg(0))
	}

	generated := parser.AdmissionTableMarkdown(parser.DefaultRegistry())
	if target := strings.TrimSpace(*checkFile); target != "" {
		existing, err := os.ReadFile(target) // #nosec G304 -- operator-supplied file path for drift verification
		if err != nil {
			return fmt.Errorf("admission-table: read %q: %w", target, err)
		}
		if strings.Contains(string(existing), parser.AdmissionTableBegin) {
			next, replaceErr := parser.ReplaceAdmissionTable(string(existing), generated)
			if replaceErr != nil {
				return fmt.Errorf("admission-table: %q: %w", target, replaceErr)
			}
			if next != string(existing) {
				return fmt.Errorf("admission-table: %q has drifted from parser.DefaultRegistry()", target)
			}
			return nil
		}
		if !bytes.Equal(existing, []byte(generated)) {
			return fmt.Errorf("admission-table: %q has drifted from parser.DefaultRegistry()", target)
		}
		return nil
	}
	_, err := io.WriteString(stdout, generated)
	return err
}

func runRecord(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("record", flag.ContinueOnError)
	flags.SetOutput(stderr)
	treePath := flags.String("tree", "", "source tree directory to record as a canonical parser fixture")
	filePath := flags.String("file", "", "single source file to record as a canonical lockstep fixture")
	scopeID := flags.String("scope-id", "parserfixture:local", "durable scope_id for tree recording")
	repoID := flags.String("repo-id", "repository:r_fixture00", "durable repo_id for tree recording")
	repoRoot := flags.String("repo-root", "", "optional repository root to replace with {{REPO_ROOT}} for portable fixtures")
	outPath := flags.String("out", "", "optional output file path (writes to stdout when omitted)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("record: unexpected argument %q", flags.Arg(0))
	}

	tree := strings.TrimSpace(*treePath)
	file := strings.TrimSpace(*filePath)
	if (tree == "" && file == "") || (tree != "" && file != "") {
		return fmt.Errorf("record: specify exactly one of --tree or --file")
	}

	var (
		canonical []byte
		err       error
	)
	if file != "" {
		canonical, err = parserfixture.RecordSingleFileBytes(file, *repoRoot)
	} else {
		emitter, emitErr := parserfixture.NewEmitter(parserfixture.EmitterOptions{
			ScopeID:  *scopeID,
			RepoID:   *repoID,
			TreePath: tree,
		})
		if emitErr != nil {
			return emitErr
		}
		canonical, err = parserfixture.RecordBytes(ctx, emitter, *repoRoot)
	}
	if err != nil {
		return err
	}

	if dest := strings.TrimSpace(*outPath); dest != "" {
		if err := os.WriteFile(dest, canonical, 0o644); err != nil { // #nosec G306 -- generated fixture file, not a secret
			return fmt.Errorf("record: write %q: %w", dest, err)
		}
		return nil
	}
	_, err = stdout.Write(canonical)
	return err
}

func runSeed(args []string, stdout io.Writer, getenv func(string) string) error {
	executablePath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("seed: locate executable: %w", err)
	}
	return seed.Run(args, stdout, getenv, executablePath, collectorgit.ManifestYAML)
}
