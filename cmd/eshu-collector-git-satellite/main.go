// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/eshu-hq/eshu-sdk/collector/seed"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv); err != nil {
		fmt.Fprintf(os.Stderr, "eshu-collector-git-satellite: %v\n", err)
		if errors.Is(err, seed.ErrUsage) {
			os.Exit(2)
		}
		os.Exit(1)
	}
}

func run(
	ctx context.Context,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	getenv func(string) string,
) error {
	if len(args) == 0 {
		return runCollect(ctx, nil, stdin, stdout, stderr)
	}
	switch args[0] {
	case "collect":
		return runCollect(ctx, args[1:], stdin, stdout, stderr)
	case "--sdk-stdio":
		return runCollect(ctx, args, stdin, stdout, stderr)
	case "version":
		return runVersion(args[1:], stdout, stderr)
	case "content-policy":
		return runContentPolicy(args[1:], stdout, stderr)
	case "admission-table":
		return runAdmissionTable(args[1:], stdout, stderr)
	case "record":
		return runRecord(ctx, args[1:], stdout, stderr)
	case "seed":
		return runSeed(args[1:], stdout, getenv)
	default:
		if len(args[0]) > 0 && args[0][0] == '-' {
			return runCollect(ctx, args, stdin, stdout, stderr)
		}
		return fmt.Errorf("unknown subcommand %q (supported: collect, version, content-policy, admission-table, record, seed)", args[0])
	}
}
