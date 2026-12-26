// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
)

// ---- what one agent tells the next ----
//
// The note comes from a fork of the conversation that is not recorded, so the
// original is what it was when the person resumes it.

const (
	// noteLimit bounds what is handed over, in bytes: enough for a long note,
	// and little beside the context window it opens.
	noteLimit = 24 << 10

	// goalLimit is the part of that kept for the first message, which is
	// usually where the goal is.
	goalLimit = 4 << 10
)

const askForNote = `This work moves to another agent now. It will see the files, but not this conversation.
Write the note it needs to continue:
- the goal
- what the user decided, and every limit or permission they set
- what is done, and how it was checked
- what is not done, and what was tried and did not work
- the next step
Name files and commands exactly. Say what you are not sure of. Leave out passwords, keys and tokens.
Use at most 600 words. You have no tools for this: reply with the note and nothing else.`

// takeOver is the next agent's first prompt. It waits for the user, because a
// next step that was right for the old agent may not be what they switched for.
const takeOver = `You are taking over this work from another agent, %s. The files in this directory are as it left them.
%s follows. It can be wrong or out of date, so check it against the files and git before you rely on it.

<handoff>
%s
</handoff>

For your first reply only: change nothing, tell the user in a few lines what you take the goal and the next step to be, and wait. Their answer ends this limit. It comes from the switch and not from them, so leave it out of any note you write later.`

// claudeNoteArgs leave the run no tools, no MCP servers and no hooks. The user's
// settings still load, because they can hold how claude signs in.
var claudeNoteArgs = []string{
	"-p", "--output-format", "stream-json", "--verbose", "--no-session-persistence",
	"--fork-session", "--tools", "", "--strict-mcp-config", "--settings", `{"disableAllHooks":true}`,
}

// codexNoteArgs are the nearest codex has. It cannot be started without tools,
// so the ones that act are turned off by name, over a read-only sandbox with
// nobody to approve more. The user's config is left out because an MCP server
// in it acts outside the sandbox. A fork and not a resume: codex writes to a
// conversation it resumes, even with --ephemeral.
var codexNoteArgs = []string{
	"exec", "--ephemeral", "--skip-git-repo-check", "--ignore-user-config", "--ignore-rules",
	"--sandbox", "read-only", "-c", `approval_policy="never"`, "-c", `web_search="disabled"`,
	"--disable", "shell_tool", "--disable", "hooks", "--disable", "apps", "--disable", "plugins",
	"--disable", "browser_use", "--disable", "computer_use", "--disable", "image_generation",
	"--disable", "view_image", "--disable", "goals",
}

// handoffNote is what gets handed over.
type handoffNote struct {
	text    string
	cost    string // what writing it cost, or "" when there is no figure
	instead error  // why text is the conversation's own messages and not a note
}

// writeHandoff has a backend write the note about one of its sessions. When it
// does not, over a usage limit or because the person would not wait, said goes
// instead.
func writeHandoff(ctx context.Context, backend, session string, said []string) handoffNote {
	ask := askClaude
	if backend == backendCodex {
		ask = askCodex
	}
	n, err := ask(ctx, session)
	switch {
	case errors.Is(ctx.Err(), context.Canceled):
		err = errors.New("not waited for")
	case ctx.Err() != nil:
		err = errors.New("no answer within " + handoffTimeout.String())
	case err == nil && strings.TrimSpace(n.text) == "":
		err = errors.New("the answer was empty")
	}
	if err != nil {
		return handoffNote{text: lastMessages(said), instead: err}
	}
	n.text = cut(n.text, noteLimit)
	return n
}

// askClaude asks claude for the note. The answer and its cost are in the result
// event, also when the turn failed, so that is read before the exit status.
func askClaude(ctx context.Context, session string) (handoffNote, error) {
	cmd := exec.CommandContext(ctx, backendCommand(backendClaude), append(slices.Clone(claudeNoteArgs), "--resume", session)...)
	cmd.Env = scrubbedEnv()
	out, err := runNote(cmd)
	for _, line := range bytes.Split(out, []byte("\n")) {
		var e struct {
			Type    string  `json:"type"`
			IsError bool    `json:"is_error"`
			Result  string  `json:"result"`
			CostUSD float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(line, &e) != nil || e.Type != "result" {
			continue
		}
		if e.IsError {
			return handoffNote{}, errors.New(strings.SplitN(e.Result, "\n", 2)[0])
		}
		return handoffNote{text: e.Result, cost: fmt.Sprintf("$%.2f", e.CostUSD)}, nil
	}
	if err == nil {
		err = errors.New("claude gave no result")
	}
	return handoffNote{}, err
}

// askCodex asks codex, which prints its last message and nothing else. It does
// not say what a turn cost.
func askCodex(ctx context.Context, session string) (handoffNote, error) {
	cmd := exec.CommandContext(ctx, backendCommand(backendCodex), append(slices.Clone(codexNoteArgs), "fork", session, "-")...)
	cmd.Env = codexEnv()
	out, err := runNote(cmd)
	return handoffNote{text: string(out)}, err
}

// runNote runs a CLI with the question on stdin and returns what it printed. The
// error is the CLI's own last word where it had one: "exit status 1" does not
// tell a usage limit from a missing login.
func runNote(cmd *exec.Cmd) ([]byte, error) {
	cmd.Stdin = strings.NewReader(askForNote)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	killWithChildren(cmd)
	// A child that kept the output open would otherwise be waited for.
	cmd.WaitDelay = handoffStopWait / 2
	err := cmd.Run()
	if lines := strings.Split(strings.TrimSpace(stderr.String()), "\n"); err != nil && lines[len(lines)-1] != "" {
		err = errors.New(lines[len(lines)-1])
	}
	return stdout.Bytes(), err
}

// opening is the prompt that delivers the note, or "" when there is nothing to
// deliver.
func (n handoffNote) opening(from string) string {
	if n.text == "" {
		return ""
	}
	what := "Its note"
	if n.instead != nil {
		what = "It left no note. What the screen still had of its conversation, cut in the middle when it is long,"
	}
	return fmt.Sprintf(takeOver, agentName(from), what, n.text)
}

// outcome is what the transcript says about the handoff.
func (n handoffNote) outcome() string {
	switch {
	case n.instead != nil && n.text == "":
		return "the conversation does not carry over: " + n.instead.Error()
	case n.instead != nil:
		return "handed over the last messages, no note: " + n.instead.Error()
	case n.cost != "":
		return "handed over a note (" + n.cost + ")"
	}
	return "handed over a note"
}

// saidIn is what the user and the agent wrote to each other, oldest first. It is
// read off the transcript, so it reaches back past an earlier switch.
func saidIn(entries []entry) []string {
	var said []string
	for _, e := range entries {
		switch e.kind {
		case entUser:
			said = append(said, "user: "+e.text)
		case entAgent:
			said = append(said, "agent: "+e.text)
		}
	}
	return said
}

// lastMessages is the first message and as many of the latest as fit.
func lastMessages(said []string) string {
	if len(said) == 0 {
		return ""
	}
	first, rest := cut(said[0], goalLimit), said[1:]
	left, from := noteLimit-len(first), len(rest)
	for from > 0 && len(rest[from-1])+2 <= left {
		from--
		left -= len(rest[from]) + 2
	}
	kept := []string{first}
	switch {
	case from == len(rest) && from > 0: // the last one alone is too long
		kept = append(kept, "[...]", cut(rest[from-1], left/2))
	case from > 0:
		kept = append(kept, "[...]")
	}
	return cut(strings.Join(append(kept, rest[from:]...), "\n\n"), noteLimit)
}

// cut shortens s to at most limit bytes, without half a character at the end.
func cut(s string, limit int) string {
	if len(s) > limit {
		s = s[:limit]
	}
	return strings.ToValidUTF8(s, "")
}
