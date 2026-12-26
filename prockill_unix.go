// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

// killWithChildren makes a cancelled run end whole. A CLI installed through npm
// is a wrapper around the program that does the work, and killing only that
// leaves the turn running, and billing.
func killWithChildren(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
}
