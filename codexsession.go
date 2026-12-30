// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"errors"
)

// ---- the Engine seam ----

// Initialize runs the handshake and opens the thread every later call needs.
//
// Three steps, in order, because codex requires all of them before a turn:
// the initialize request, the initialized notification that completes it, and
// thread/start (or thread/resume). The thread id lives at result.thread.id —
// not result.threadId, which is the shape a reader would assume.
func (e *codexEngine) Initialize() error {
	if _, err := e.call("initialize", map[string]any{
		"clientInfo":   map[string]string{"name": clientName, "version": clientVersion},
		"capabilities": map[string]any{"experimentalApi": true},
	}); err != nil {
		return err
	}
	if err := e.notify("initialized", map[string]any{}); err != nil {
		return err
	}
	if err := e.openThread(); err != nil {
		return err
	}
	// The model list is a request, not part of the stream, so it cannot reach
	// the UI the way claude's does (its list rides the initialize reply, which
	// the adapter already sees). Fetch it and forward it as a frame, so the
	// picker is populated by the same path either way. Non-blocking: a session
	// works without it, and `fire` surfaces a failure rather than hiding it.
	return e.fire("model/list", map[string]any{}, e.emitModels)
}

// emitModels turns a model/list reply into the frame the adapter consumes.
// Hidden entries are dropped: codex marks superseded models that way, and the
// picker should offer what the CLI itself would offer.
func (e *codexEngine) emitModels(res json.RawMessage) {
	var out struct {
		Data []struct {
			ID          string `json:"id"`
			DisplayName string `json:"displayName"`
			Description string `json:"description"`
			Hidden      bool   `json:"hidden"`
		} `json:"data"`
	}
	if json.Unmarshal(res, &out) != nil {
		return
	}
	models := make([]ModelChoice, 0, len(out.Data))
	for _, m := range out.Data {
		if m.Hidden || m.ID == "" {
			continue
		}
		models = append(models, ModelChoice{Value: m.ID, DisplayName: m.DisplayName, Description: m.Description})
	}
	if len(models) == 0 {
		return
	}
	b, err := json.Marshal(models)
	if err != nil {
		return
	}
	e.emit(codexFrame{Method: codexModelsMethod, Params: b})
}

// openThread starts a fresh thread, or resumes one when main was given an id.
func (e *codexEngine) openThread() error {
	e.mu.Lock()
	resume, mode, cwd := e.resumeID, e.mode, e.cwd
	e.mu.Unlock()

	policy, sandbox := codexPolicyForMode(mode)
	params := map[string]any{
		"approvalPolicy": policy,
		"sandbox":        sandbox,
	}
	// State the working root rather than relying on the inherited one. diff.go
	// reads a file's "before" off disk on the assumption that the agent runs in
	// the TUI's cwd, so the two must not be free to differ.
	if cwd != "" {
		params["cwd"] = cwd
	}
	method := "thread/start"
	if resume != "" {
		method, params["threadId"] = "thread/resume", resume
	}
	res, err := e.call(method, params)
	if err != nil {
		return err
	}
	var out struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if err := json.Unmarshal(res, &out); err != nil {
		return err
	}
	if out.Thread.ID == "" {
		return errors.New("codex: " + method + " returned no thread id")
	}
	// Before the id, without which Send refuses, so that no turn is in the
	// thread yet when the UI gets its history.
	if resume != "" {
		e.emitResumed(res)
	}
	e.mu.Lock()
	e.threadID = out.Thread.ID
	e.mu.Unlock()
	return nil
}

// Send opens one turn. Non-blocking: turn/start replies as soon as the turn is
// accepted, long before it finishes. The reply names the turn too, but it is
// handled beside the reader and could put back a turn that has ended (noteTurn).
func (e *codexEngine) Send(text string) error {
	e.mu.Lock()
	thread, mode, model := e.threadID, e.mode, e.model
	e.mu.Unlock()
	if thread == "" {
		return errors.New("codex: no thread yet — Initialize first")
	}

	policy, sandbox := codexPolicyForMode(mode)
	params := map[string]any{
		"threadId":       thread,
		"input":          []map[string]any{{"type": "text", "text": text}},
		"approvalPolicy": policy,
		"sandboxPolicy":  codexSandboxPolicy(sandbox),
	}
	if model != "" {
		params["model"] = model
	}
	return e.open("turn/start", params)
}

// open asks for a turn, or for a place in the one that is running.
func (e *codexEngine) open(method string, params any) error {
	e.mu.Lock()
	e.opening = e.turnID == ""
	e.mu.Unlock()
	err := e.fire(method, params, nil)
	if err != nil {
		e.mu.Lock()
		e.opening = false
		e.mu.Unlock()
	}
	return err
}

// Interrupt aborts the running turn. codex needs the turn id as well as the
// thread id, so a turn that has not started yet is aborted when it does
// (noteTurn), and with no turn at all there is nothing to do.
func (e *codexEngine) Interrupt() error {
	e.mu.Lock()
	thread, turn := e.threadID, e.turnID
	e.stopNext = turn == "" && e.opening
	e.mu.Unlock()
	if thread == "" || turn == "" {
		return nil // no turn running; the UI clears busy either way
	}
	return e.fire("turn/interrupt", map[string]any{"threadId": thread, "turnId": turn}, nil)
}

// SetPermissionMode records the mode for the next turn.
//
// It sends nothing. codex has no mid-session equivalent of claude's
// set_permission_mode control request — approvalPolicy and sandbox are
// parameters of turn/start — so the change lands when the next turn opens.
// Shift+Tab therefore takes effect on the next turn, not the running one.
func (e *codexEngine) SetPermissionMode(mode string) error {
	e.mu.Lock()
	e.mode = mode
	e.mu.Unlock()
	return nil
}

// SetModel records the model for the next turn, for the same reason.
func (e *codexEngine) SetModel(model string) error {
	e.mu.Lock()
	e.model = model
	e.mu.Unlock()
	return nil
}
