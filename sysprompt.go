// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
)

// ---- extra system prompt (`/sysprompt`) ----
//
// claude takes extra standing instructions as a *launch* flag. The text is the
// user's, this file owns the toggle, and outputstyle.go owns the delivery: the
// prompt is rendered into a claude output style and selected with
// --settings '{"outputStyle":"cathode"}'. It used to be appended with
// --append-system-prompt-file, which delivered the text but not the behaviour —
// read outputstyle.go for why, before changing the flag back.
//
// There is no runtime equivalent: the engine's intent switch accepts only turn,
// interrupt, set_model, set_permission_mode, set_max_thinking_tokens,
// apply_flag_settings and seed_read_state — none of which rebuild the system
// prompt. So toggling it has to restart the subprocess.
//
// Rather than build a second restart path, this reuses the one the session
// picker already uses (main.go:restartResuming): persist the setting, hand main
// the live session id, quit. The fresh process rewrites the style file, adds
// the flag, and resumes the same session. claude's context survives in full,
// but the visible transcript is replayed from the session log and capped at
// replayMax entries, so a long scrollback comes back shortened.
//
// The text lives in its own file rather than settings.json because it's prose:
// multi-line, edited by hand, and awkward as a JSON string. Only the on/off bit
// is persisted with the other settings.

const sysPromptFile = "system-prompt.md"

// sysPromptPath is the prompt file inside the state dir. Goes through
// stateFilePath like every other store (see CLAUDE.md); "" if unresolvable.
func sysPromptPath() string {
	p, err := stateFilePath(sysPromptFile)
	if err != nil {
		return ""
	}
	return p
}

// loadSysPrompt reads the prompt text, seeding the file from defaultSysPrompt
// if it doesn't exist yet. Returns "" when there's nothing to append — a
// missing state dir, an unreadable file, or a file that's all whitespace.
func loadSysPrompt() string {
	p := sysPromptPath()
	if p == "" {
		return ""
	}
	b, err := os.ReadFile(p)
	if os.IsNotExist(err) {
		if defaultSysPrompt == "" {
			return ""
		}
		_ = os.WriteFile(p, []byte(defaultSysPrompt), 0o644)
		return defaultSysPrompt
	}
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// sysPromptSummary describes the current prompt for the picker: its first line
// and size, or a pointer to where to write one.
func sysPromptSummary() string {
	text := loadSysPrompt()
	if text == "" {
		if p := sysPromptPath(); p != "" {
			return "no prompt yet — write one to " + p
		}
		return "no prompt yet (no state dir)"
	}
	first, _, multi := strings.Cut(text, "\n")
	first = strings.TrimSpace(first)
	// Runes, not bytes: a pasted prompt is prose, and slicing at a byte offset
	// cuts an em-dash or a curly quote in half and emits invalid UTF-8.
	if r := []rune(first); len(r) > 48 {
		first = string(r[:47]) + "…"
	}
	if multi {
		first += " …"
	}
	return first
}

// sysPromptArgs is the launch flag pair that selects the user's instructions,
// or nil when the toggle is off or there's nothing to apply. It writes the
// style file as a side effect, so the launch and the file that launch names
// cannot disagree. The error is the style file's — main reports it and starts
// without the prompt, because a session without the user's style still works.
// Called once from main.
//
// applied is the text the returned flag actually selects, and "" whenever the
// flag is not returned — including the write failure, where the toggle is on
// and the file has text but no style reached claude. It is the single answer to
// "what standing instructions is the live subprocess running with", which is
// why main hands it straight to newModel rather than letting the model re-derive
// it from the setting. Two places deciding that separately is how the reminder
// (remind.go) and the edited-file check (sysPromptEdited) would come to
// disagree with the launch.
func sysPromptArgs(on bool) (args []string, applied string, err error) {
	if !on {
		return nil, "", nil
	}
	text := loadSysPrompt()
	if text == "" {
		return nil, "", nil
	}
	if err := writeOutputStyle(text); err != nil {
		return nil, "", err
	}
	return []string{"--settings", outputStyleSettings()}, text, nil
}

// Toggle ids for the picker.
const (
	sysPromptOn  = "on"
	sysPromptOff = "off"
)

// sysPromptItems builds the toggle picker. Pass sysPromptEdited() so the "on"
// row says what selecting it will do: turn it on, or reload an edited file.
func sysPromptItems(edited bool) []pickerItem {
	on := "apply it as claude's response style — " + sysPromptSummary()
	if edited {
		on = "edited since launch · select to reload — " + sysPromptSummary()
	}
	return []pickerItem{
		{id: sysPromptOn, title: "on", subtitle: on},
		{id: sysPromptOff, title: "off", subtitle: "run with claude's default system prompt and style"},
	}
}

// sysPromptEdited reports whether the prompt file differs from the text the
// running claude got at launch. claude reads the file once, so an edit made
// mid-session has no effect until a restart — and the user has no way to see
// that from the transcript. Only meaningful while the toggle is on.
func (m *model) sysPromptEdited() bool {
	return m.settings.SysPrompt && loadSysPrompt() != m.sysPromptSeen
}

// sysPromptEditedNote flags a pending edit in the /settings row, so the user
// sees it without opening the toggle.
func sysPromptEditedNote(edited bool) string {
	if edited {
		return " (edited)"
	}
	return ""
}

func sysPromptLabel(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// commitSysPrompt persists the toggle and restarts into it. Returns tea.Quit
// when a restart is actually going to happen — main re-execs from resumeID (see
// the file header). Callers must return the Cmd.
//
// Selecting "on" while it is already on is not a no-op: it reloads an edited
// prompt file. That is the only way to apply an edit, because claude reads the
// file at launch. Every path that declines to restart says why — a silent
// return reads as "applied" and is not.
func (m *model) commitSysPrompt(id string) tea.Cmd {
	on := id == sysPromptOn
	edited := on && m.sysPromptEdited()

	if on == m.settings.SysPrompt && !edited {
		why := " · nothing to apply"
		if on {
			why = " · prompt file unchanged since launch"
		}
		m.add(entInfo, "→ extra system prompt: already "+sysPromptLabel(on)+why)
		return nil
	}
	if on && loadSysPrompt() == "" {
		// Restarting to apply an empty prompt would be a no-op the user reads as
		// a bug. Say where to put the text instead. This also covers emptying the
		// file mid-session, which counts as an edit.
		m.add(entError, "no system prompt to apply — write one to "+sysPromptPath()+" first")
		return nil
	}
	m.settings.SysPrompt = on
	saveSettings(m.settings)

	what := "extra system prompt: " + sysPromptLabel(on)
	if edited {
		what = "extra system prompt: reloading the edited prompt"
	}
	// The flag is read at startup, so it can't take effect until we restart.
	switch {
	case m.busy:
		m.add(entInfo, "→ "+what+" · applies on restart (busy — not interrupting this turn)")
		return nil
	case m.opening != "":
		m.add(entInfo, "→ "+what+" · applies on restart (the first prompt is not sent yet)")
		return nil
	case m.session == "":
		// No session id yet (init hasn't landed), so there's nothing to resume
		// into; a restart here would drop the conversation.
		m.add(entInfo, "→ "+what+" · applies on next launch")
		return nil
	}
	m.add(entInfo, "→ "+what+" · restarting…")
	return m.restartResuming(m.session)
}
