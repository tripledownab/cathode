// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// How a stand-in claude answers the request for a note. Asked anything else it
// is the session's engine, and only reads.
const (
	claudeWritesNote = `echo "$*" >"$0.asked"; echo '{"type":"result","result":"THE-NOTE","total_cost_usd":0.25}'`
	claudeRefuses    = `printf '%s\n' '{"type":"result","is_error":true,"result":"usage limit reached\nmore"}'; exit 1`
	claudeHangs      = `exec sleep 30`
)

// discard is a program that takes every message and does nothing.
type discard struct{}

func (discard) Init() tea.Cmd                         { return nil }
func (d discard) Update(tea.Msg) (tea.Model, tea.Cmd) { return d, nil }
func (discard) View() string                          { return "" }

// handingOver is a claude session with a conversation, and codex to switch to.
func handingOver(t *testing.T, claude string) (model, *fakeEngine, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	m, f := switchable(t, backendClaude)
	// A program that runs, because an engine's messages block until one reads.
	p := tea.NewProgram(discard{}, tea.WithInput(nil), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	go func() { _, _ = p.Run() }()
	t.Cleanup(p.Quit)
	m.prog.set(p)
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \" $* \" in *\" --fork-session \"*) cat >/dev/null\n" + claude + "\n;; *) exec cat >/dev/null;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m.splash = false
	m.session = "conv-1"
	m.add(entUser, "BUILD-THE-GATE")
	m.add(entThinking, "HIDDEN")
	m.add(entAgent, "GATE-HALF-DONE")
	return m, f, bin
}

func step(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	return next.(model), cmd
}

// ready completes the new engine's handshake and closes it when the test ends.
func ready(t *testing.T, m model) model {
	t.Helper()
	t.Cleanup(m.engine.Close)
	m, _ = step(t, m, requestModels(m.engine)())
	return m
}

func transcript(m model) string {
	var all []string
	for _, e := range m.entries {
		all = append(all, e.text)
	}
	return strings.Join(all, "\n")
}

func TestABackendSwitchHandsOverANote(t *testing.T) {
	m, f, bin := handingOver(t, claudeWritesNote)
	cmd := m.commitBackend(backendCodex)
	if m.engine != f || m.backend != backendClaude || !strings.Contains(transcript(m), "claude is writing a handoff note for codex") {
		t.Fatalf("the switch did not wait for the note:\n%s", transcript(m))
	}
	m, _ = step(t, m, cmd())
	if m.backend != backendCodex || m.busy {
		t.Fatalf("backend %q, busy %v before codex was ready", m.backend, m.busy)
	}
	m = ready(t, m)
	last := m.entries[len(m.entries)-1]
	if last.kind != entUser || !strings.HasPrefix(last.text, "You are taking over this work from another agent, claude.") ||
		!strings.Contains(last.text, "THE-NOTE") || !m.busy || m.opening != "" {
		t.Errorf("busy %v, last entry %+v", m.busy, last)
	}
	if !strings.Contains(transcript(m), "switched to codex · handed over a note ($0.25)") {
		t.Errorf("the transcript does not say what was handed over:\n%s", transcript(m))
	}
	if _, recalled := m.hist.Move(-1, ""); recalled {
		t.Error("the note is in the prompt history, though nobody typed it")
	}
	asked, _ := os.ReadFile(filepath.Join(bin, "claude.asked"))
	for _, want := range []string{"--resume conv-1", "--no-session-persistence", "--strict-mcp-config", "--tools  --", `{"disableAllHooks":true}`} {
		if !strings.Contains(string(asked), want) {
			t.Errorf("claude was asked without %q: %s", want, asked)
		}
	}
}

func TestTheMessagesGoWhenThereIsNoNote(t *testing.T) {
	m, _, _ := handingOver(t, claudeRefuses)
	cmd := m.commitBackend(backendCodex)
	m, _ = step(t, m, cmd())
	m = ready(t, m)
	got := m.entries[len(m.entries)-1].text
	if !strings.Contains(got, "It left no note") || !strings.Contains(got, "user: BUILD-THE-GATE\n\nagent: GATE-HALF-DONE") || strings.Contains(got, "HIDDEN") {
		t.Errorf("codex was given %q", got)
	}
	if !strings.Contains(transcript(m), "no note: usage limit reached —") {
		t.Errorf("the transcript does not say why:\n%s", transcript(m))
	}
}

// TestEscSwitchesWithoutTheNote, and a second esc that lands before the first
// turn starts must not quit.
func TestEscSwitchesWithoutTheNote(t *testing.T) {
	m, _, _ := handingOver(t, claudeHangs)
	cmd := m.commitBackend(backendCodex)
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	esc := tea.KeyMsg{Type: tea.KeyEsc}
	m, _ = step(t, m, esc)
	select {
	case msg := <-got:
		m, _ = step(t, m, msg)
	case <-time.After(5 * time.Second):
		t.Fatal("esc did not end the wait")
	}
	if m.backend != backendCodex || !strings.Contains(m.opening, "GATE-HALF-DONE") || !strings.Contains(transcript(m), "not waited for") {
		t.Errorf("backend %q, opening %q", m.backend, m.opening)
	}
	if _, cmd, handled := m.handleEsc(); !handled || cmd != nil {
		t.Error("an esc between the switch and its first turn quits")
	}
	ready(t, m)
}

func TestCtrlCStaysOnTheBackend(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	cmd := m.commitBackend(backendCodex)
	m.input.SetValue("half a thought")
	m, _ = step(t, m, tea.KeyMsg{Type: tea.KeyCtrlC})
	if m.input.Value() != "half a thought" {
		t.Error("staying cost the draft")
	}
	m, _ = step(t, m, cmd())
	if m.engine != f || m.backend != backendClaude || m.handoff != nil || f.shutdown {
		t.Errorf("backend %q, handoff %v, old engine closed %v", m.backend, m.handoff, f.shutdown)
	}
	if m.session != "conv-1" {
		t.Errorf("session = %q, want the one that was kept", m.session)
	}
}

// TestNothingIsSentWhileTheNoteIsWritten: a turn for the agent that is leaving
// would be lost with it, so the draft waits in the prompt.
func TestNothingIsSentWhileTheNoteIsWritten(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	m.commitBackend(backendCodex)
	m.input.SetValue("one more thing")
	m, _ = step(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	m, _ = step(t, m, tea.KeyMsg{Type: tea.KeyCtrlT})
	if len(f.sent) != 0 || m.input.Value() != "one more thing" || m.picker != nil {
		t.Errorf("sent %q, draft %q, picker %v", f.sent, m.input.Value(), m.picker)
	}
	m.input.SetValue("/quit")
	if _, cmd := step(t, m, tea.KeyMsg{Type: tea.KeyEnter}); !isQuit(cmd) {
		t.Error("/quit was held back")
	}
	h := m.handoff
	if cmd := m.commitBackend(backendCodex); cmd != nil || m.handoff != h {
		t.Error("a second switch started a second note")
	}
	h.cancel()
}

// TestAnAgentThatStartedWorkingIsNotReplaced: claude can open a turn itself,
// when something it left in the background ends.
func TestAnAgentThatStartedWorkingIsNotReplaced(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	cmd := m.commitBackend(backendCodex)
	m, _ = step(t, m, streamMsg{env: Envelope{Type: "assistant", Message: &APIMessage{}}})
	m, _ = step(t, m, cmd())
	if m.engine != f || m.backend != backendClaude || !strings.Contains(transcript(m), "started working again") {
		t.Errorf("backend %q:\n%s", m.backend, transcript(m))
	}
	// Asking again in that turn must not get a note, or a switch.
	if cmd := m.commitBackend(backendCodex); cmd != nil || m.handoff != nil || !strings.Contains(transcript(m), "is still working") {
		t.Error("a second try was let through")
	}
	m, _ = step(t, m, streamMsg{env: Envelope{Type: "result"}})
	// An approval left without an answer is also a turn that still runs.
	cmd = m.commitBackend(backendCodex)
	m.pending = &approvalReq{}
	if m, _ = step(t, m, cmd()); m.engine != f {
		t.Error("the switch dropped an approval")
	}
	m.pending = nil
	cmd = m.commitBackend(backendCodex)
	m, _ = step(t, m, streamMsg{env: Envelope{Type: "system", Subtype: "init", Session: "conv-1"}})
	m, _ = step(t, m, streamMsg{env: Envelope{Type: "result"}})
	m, _ = step(t, m, cmd())
	if m.backend != backendCodex {
		t.Errorf("a turn that ended still holds the switch:\n%s", transcript(m))
	}
	ready(t, m)
}

func TestNoNoteIsAskedForWithoutTheOtherCLI(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	codexCommand = filepath.Join(t.TempDir(), "missing")
	if m.commitBackend(backendCodex); m.handoff != nil || m.engine != f || !strings.Contains(transcript(m), "could not start codex") {
		t.Errorf("handoff %v:\n%s", m.handoff, transcript(m))
	}
}

func TestLeavingStopsTheNote(t *testing.T) {
	m, _, _ := handingOver(t, claudeHangs)
	cmd := m.commitBackend(backendCodex)
	go cmd()
	time.Sleep(100 * time.Millisecond) // let the run start
	m.running.shutDown()
	select {
	case <-m.handoff.done:
	default:
		t.Error("the run was still going")
	}
}

// TestCodexWritesItsNote: its last message is all it prints, and what it says
// on stderr is the reason when it fails.
func TestCodexWritesItsNote(t *testing.T) {
	fakeAppServer(t, `cat >/dev/null; echo "$*" >"$0.asked"; echo THE-NOTE`)
	n := writeHandoff(context.Background(), backendCodex, "th-1", nil)
	if n.instead != nil || strings.TrimSpace(n.text) != "THE-NOTE" || n.outcome() != "handed over a note" {
		t.Errorf("note = %+v", n)
	}
	asked, _ := os.ReadFile(codexCommand + ".asked")
	for _, want := range []string{"--ephemeral", "--sandbox read-only", "--disable shell_tool", "--ignore-user-config", "fork th-1 -"} {
		if !strings.Contains(string(asked), want) {
			t.Errorf("codex was asked without %q: %s", want, asked)
		}
	}
	fakeAppServer(t, `echo warming up >&2; echo not logged in >&2; exit 1`)
	n = writeHandoff(context.Background(), backendCodex, "th-1", nil)
	if n.opening(backendCodex) != "" || n.outcome() != "the conversation does not carry over: not logged in" {
		t.Errorf("note = %+v", n)
	}
}

// TestANoteIsBoundedInTimeAndSize, and an answer that says nothing is no note.
func TestANoteIsBoundedInTimeAndSize(t *testing.T) {
	said := []string{"user: GOAL"}
	fakeAppServer(t, `cat >/dev/null; echo`)
	if n := writeHandoff(context.Background(), backendCodex, "th-1", said); n.text != "user: GOAL" || n.instead == nil {
		t.Errorf("an empty answer gave %+v", n)
	}
	fakeAppServer(t, `cat >/dev/null; head -c 100000 /dev/zero | tr '\0' x`)
	if n := writeHandoff(context.Background(), backendCodex, "th-1", said); len(n.text) != noteLimit || n.instead != nil {
		t.Errorf("a long note is %d bytes, %v", len(n.text), n.instead)
	}
	// The sleep is a child, which holds the output open unless it ends as well.
	fakeAppServer(t, "sleep 30\necho late")
	const limit = 2 * time.Second // time enough for the child to start
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	start := time.Now()
	n := writeHandoff(ctx, backendCodex, "th-1", said)
	if n.instead == nil || !strings.Contains(n.instead.Error(), "no answer within") {
		t.Errorf("a late note gave %+v", n)
	}
	if took := time.Since(start) - limit; took > handoffStopWait/2 {
		t.Errorf("it took %s to end the run, so its child was left behind", took)
	}
}

func TestLastMessagesKeepsTheGoalAndTheEnd(t *testing.T) {
	long := strings.Repeat("é", noteLimit)
	many := []string{"user: GOAL"}
	for i := 0; i < 100; i++ {
		many = append(many, strings.Repeat("m", 1000))
	}
	for name, tc := range map[string]struct{ said, want []string }{
		"all of it":         {[]string{"user: GOAL", "b", "c"}, []string{"user: GOAL\n\nb\n\nc"}},
		"a long middle":     {append(many, "THE-END"), []string{"user: GOAL\n\n[...]", "THE-END"}},
		"a long last reply": {[]string{"user: GOAL", "b", long}, []string{"user: GOAL\n\n[...]", "é"}},
	} {
		got := lastMessages(tc.said)
		if len(got) > noteLimit || strings.ToValidUTF8(got, "?") != got {
			t.Errorf("%s: %d bytes, or half a character", name, len(got))
		}
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: %q is missing", name, w)
			}
		}
	}
}

// TestAFirstPromptWaitsForTheAgent and is sent once, by the engine it is for.
func TestAFirstPromptWaitsForTheAgent(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &fakeEngine{}
	m := newModel(launchConfig{Engine: f, Mode: "ask", Spinner: "bar", Opening: "fix the test"})
	m.input.SetValue("and then this")
	for i := 0; i < 2; i++ { // the first key only ends the splash
		m, _ = step(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	}
	if m.input.Value() != "and then this" {
		t.Error("a typed prompt went before the first one")
	}
	m, _ = step(t, m, engineReadyMsg{engine: &fakeEngine{}})
	if len(f.sent) != 0 {
		t.Fatalf("sent %q for another engine's handshake", f.sent)
	}
	m, _ = step(t, m, engineReadyMsg{engine: f})
	m, _ = step(t, m, engineReadyMsg{engine: f})
	if len(f.sent) != 1 || f.sent[0] != "fix the test" || m.splash || !m.busy {
		t.Errorf("sent %q, splash %v, busy %v", f.sent, m.splash, m.busy)
	}
}

func TestAFirstPromptThatCannotBeSentIsReported(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	m := newModel(launchConfig{Engine: &fakeEngine{}, Mode: "ask", Spinner: "bar", Opening: "fix the test"})
	m, _ = step(t, m, engineInitErrMsg{engine: &fakeEngine{}, err: os.ErrClosed})
	if m.opening == "" || strings.Contains(transcript(m), "handshake failed") {
		t.Errorf("a replaced engine's handshake dropped the prompt:\n%s", transcript(m))
	}
	m.input.SetValue("and then this")
	m, _ = step(t, m, engineInitErrMsg{engine: m.engine, err: os.ErrClosed})
	if m.opening != "" || m.input.Value() != "fix the test\n\nand then this" || !strings.Contains(transcript(m), "first prompt was not sent") {
		t.Errorf("opening %q:\n%s", m.opening, transcript(m))
	}
}

// TestARestartDoesNotRepeatTheFirstPrompt: a restart keeps the argv, and the
// prompt in it has been answered already.
func TestARestartDoesNotRepeatTheFirstPrompt(t *testing.T) {
	for _, tc := range []struct {
		argv string
		left int
	}{
		{"cathode -spinner scan -- fix it", 2},
		{"cathode -spinner scan fix it", 2},
		{"cathode -spinner scan --", 0},
		{"cathode -spinner scan", 0},
	} {
		got := strings.Join(withoutPrompt(strings.Fields(tc.argv), tc.left), " ")
		if got != "cathode -spinner scan" {
			t.Errorf("%q restarts as %q", tc.argv, got)
		}
	}
}

// TestASwitchBeforeTheFirstTurnIsImmediate: there is nothing to write a note
// about, and the transcript says the new session is empty.
func TestASwitchBeforeTheFirstTurnIsImmediate(t *testing.T) {
	m, _, _ := handingOver(t, claudeWritesNote)
	m.session = ""
	m.opening = "fix the test" // given at launch, and not sent yet
	m.commitBackend(backendCodex)
	t.Cleanup(m.engine.Close)
	if m.backend != backendCodex || m.handoff != nil || m.opening != "fix the test" || !strings.Contains(transcript(m), "does not carry over") {
		t.Errorf("backend %q, opening %q:\n%s", m.backend, m.opening, transcript(m))
	}
}

// TestLeavingEndsEveryEngine: the one in use, and one that a switch replaced
// and that may not be gone yet.
func TestLeavingEndsEveryEngine(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	m.session = ""
	// A codex in the middle of a turn does not end when its input does.
	fakeAppServer(t, "exec sleep 30")
	m.commitBackend(backendCodex)
	m.running.shutDown()
	if m.engine.(*codexEngine).cmd.ProcessState == nil {
		t.Error("codex was left running")
	}
	if !f.shutdown {
		t.Error("claude was left running")
	}
}

// TestASwitchAwaitsApprovalsOnce: two waiters on one queue let a second
// approval take the place of the first.
func TestASwitchAwaitsApprovalsOnce(t *testing.T) {
	m, _, _ := handingOver(t, claudeWritesNote)
	m.session = ""
	m.approvals = &Approvals{pending: make(chan approvalReq)}
	cmd := m.commitBackend(backendCodex)
	// A batch of one is that command itself: only the handshake is left.
	if msg, ok := cmd().(engineReadyMsg); !ok {
		t.Errorf("the switch returned %T", msg)
	}
	m.engine.Close()
	if m.nextApproval() != nil {
		t.Error("an answer on codex waits on claude's queue as well")
	}
	if m.backend = backendClaude; m.nextApproval() == nil {
		t.Error("nobody waits for claude's next approval")
	}
}

// TestAnUnsentFirstPromptIsNotDropped by a switch or a restart that would
// replace the agent it is for.
func TestAnUnsentFirstPromptIsNotDropped(t *testing.T) {
	m, f, _ := handingOver(t, claudeWritesNote)
	m.opening = "fix the test"
	if cmd := m.commitBackend(backendCodex); cmd != nil || m.engine != f || m.handoff != nil {
		t.Error("the backend was switched")
	}
	if cmd := m.restartResuming("conv-0"); cmd != nil || m.resumeID != "" {
		t.Error("cathode was restarted")
	}
	if m.opening != "fix the test" || strings.Count(transcript(m), "first prompt is not sent") != 2 {
		t.Errorf("opening %q:\n%s", m.opening, transcript(m))
	}
}

func TestARestartKeepsTheBackend(t *testing.T) {
	for in, want := range map[string]string{
		"cathode -spinner scan":                             "cathode -spinner scan -backend codex",
		"cathode -backend claude -model sonnet -mode plan":  "cathode -mode plan -backend codex",
		"cathode --backend=claude -model=sonnet -mode=plan": "cathode -mode=plan -backend codex",
	} {
		if got := strings.Join(withBackend(strings.Fields(in), backendCodex), " "); got != want {
			t.Errorf("%q restarts as %q, want %q", in, got, want)
		}
	}
}

func TestLeavingEndsTheEngineFromLaunch(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &fakeEngine{}
	newModel(launchConfig{Engine: f, Mode: "ask", Spinner: "bar"}).running.shutDown()
	if !f.shutdown {
		t.Error("it was left running")
	}
}
