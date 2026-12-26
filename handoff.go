// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// ---- waiting for the note that /backend hands over ----
//
// The old engine keeps running until the note is there, so a switch that is
// given up costs nothing. The note itself is handoffnote.go.

const (
	// handoffTimeout bounds the writing of a note. The person is waiting, and
	// what replaces a late note is good enough to start on.
	handoffTimeout = 3 * time.Minute

	// handoffStopWait is how long leaving cathode waits for the run to be
	// killed. Without a wait cathode can exit first and leave it running.
	handoffStopWait = 2 * time.Second
)

// handoff is a note being written.
type handoff struct {
	from, to string // backends
	cancel   context.CancelFunc
	done     chan struct{} // closed when the run is over
}

// waiting says what the switch waits for, and the ways out.
func (h *handoff) waiting() string {
	return "→ " + agentName(h.from) + " is writing a handoff note for " + agentName(h.to) +
		" · esc switches without it · ctrl+c stays"
}

// stop ends the run and waits for it to be gone.
func (h *handoff) stop() {
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(handoffStopWait):
	}
}

// handoffMsg says the note is ready, or that there is something in its place.
type handoffMsg struct {
	h    *handoff
	note handoffNote
}

// askForHandoff has the running agent write the note.
func (m *model) askForHandoff(to string) tea.Cmd {
	ctx, cancel := context.WithTimeout(context.Background(), handoffTimeout)
	h := &handoff{from: sessionBackend(m.backend), to: to, cancel: cancel, done: make(chan struct{})}
	m.handoff, m.running.note = h, h
	m.add(entInfo, h.waiting())
	session, said := m.session, saidIn(m.entries)
	return func() tea.Msg {
		defer close(h.done)
		defer cancel()
		return handoffMsg{h: h, note: writeHandoff(ctx, h.from, session, said)}
	}
}

// finishHandoff makes the switch the note was written for.
func (m *model) finishHandoff(msg handoffMsg) tea.Cmd {
	if m.handoff != msg.h {
		return nil // ctrl+c: the person stayed
	}
	m.handoff = nil
	// An agent can start a turn by itself, when something it left in the
	// background ends. Replacing it then would drop that turn, and an approval
	// may be waiting on it.
	if m.turnOpen || m.busy || m.pending != nil || m.question != nil {
		m.add(entInfo, "→ backend: "+agentName(msg.h.from)+" started working again, so the switch was not made")
		return nil
	}
	return m.swapBackend(msg.h.to, msg.note.opening(msg.h.from), msg.note.outcome())
}

// startOpening sends the first turn, once the engine it is for is ready.
func (m *model) startOpening(ready Engine) tea.Cmd {
	if m.opening == "" || ready != m.engine {
		return nil
	}
	text := m.opening
	m.opening, m.splash = "", false
	return m.openTurn(text)
}
