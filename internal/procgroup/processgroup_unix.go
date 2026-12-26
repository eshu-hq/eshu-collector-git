// SPDX-License-Identifier: MIT
// Copyright (c) 2025-2026 eshu-hq

//go:build aix || darwin || dragonfly || freebsd || linux || netbsd || openbsd || solaris

package procgroup

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

const (
	groupKillRetries       = 20
	groupKillRetryInterval = 5 * time.Millisecond
)

// NewProcessGroupCommand builds a cancellable command whose whole process tree
// dies with the context so cancelled git or indexer subprocesses never strand
// helper grandchildren.
func NewProcessGroupCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...) // #nosec G204 -- callers pass internally constructed binaries and arguments, never user text
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		killProcessGroup(cmd.Process.Pid)
		return nil
	}
	return cmd
}

func killProcessGroup(pgid int) {
	_ = syscall.Kill(-pgid, syscall.SIGKILL)
	for i := 0; i < groupKillRetries; i++ {
		time.Sleep(groupKillRetryInterval)
		if syscall.Kill(-pgid, 0) != nil {
			return
		}
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	}
}
