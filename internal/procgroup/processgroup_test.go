// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

package procgroup

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestNewProcessGroupCommandRunsAndCancels(t *testing.T) {
	t.Parallel()

	out, err := NewProcessGroupCommand(context.Background(), "git", "--version").Output()
	if err != nil {
		t.Fatalf("git --version failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(string(out)), "git version") {
		t.Fatalf("unexpected git --version output: %q", string(out))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	err = NewProcessGroupCommand(ctx, "sh", "-c", "sleep 5").Run()
	if err == nil {
		t.Fatal("expected cancelled command to return error")
	}
}
