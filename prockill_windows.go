// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

//go:build windows

package main

import "os/exec"

// killWithChildren does nothing here: windows has no process group to signal,
// and cancelling ends the process that was started.
func killWithChildren(*exec.Cmd) {}
