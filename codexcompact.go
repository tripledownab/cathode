// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"errors"
	"time"
)

// ---- compaction on codex ----
//
// codex runs a requested compaction as a turn with one contextCompaction item in
// it. When the context fills up it puts the same item in an ordinary turn. There
// is no progress in between, so the bar of compact.go serves both.

// Compact opens the turn. codex stops any turn that is running to do so, and
// refuses a prompt until it is done.
func (e *codexEngine) Compact() error {
	e.mu.Lock()
	thread := e.threadID
	e.mu.Unlock()
	if thread == "" {
		return errors.New("codex: no thread yet — Initialize first")
	}
	return e.open("thread/compact/start", map[string]any{"threadId": thread})
}

// noteCodexCompaction draws the item. The new size is on the gauge before the
// item completes, and an unchanged gauge means that codex did not report one.
func (m *model) noteCodexCompaction(started bool) {
	if started {
		m.startCompacting()
		m.add(entInfo, "→ compacting context…")
		return
	}
	meta := CompactMeta{PreTokens: m.compactFrom}
	if m.ctxTokens != m.compactFrom {
		meta.PostTokens = m.ctxTokens
	}
	if m.compacting() {
		meta.DurationMS = int(time.Since(m.compactAt).Milliseconds())
	}
	if !m.compactAsked {
		meta.Trigger = "auto"
	}
	m.stopCompacting()
	m.add(entInfo, compactSummary(meta))
}
