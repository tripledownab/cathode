// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// Items in the shape codex 0.180.0 returns them, newest first.
const (
	priorReply  = `{"type":"agentMessage","id":"m1","text":"GATE-DONE"}`
	priorEdit   = `{"type":"fileChange","id":"f1","changes":[{"path":"/work/gate.go","kind":{"type":"add"},"diff":"package gate"}]}`
	priorShell  = `{"type":"commandExecution","id":"c1","command":"go vet && go test <in >out"}`
	priorThink  = `{"type":"reasoning","id":"r1","summary":["HIDDEN"],"content":[]}`
	priorPrompt = `{"type":"userMessage","id":"u1","content":[{"type":"text","text":"BUILD-THE-GATE\n\n<cathode-reminder>\nHIDDEN\n</cathode-reminder>"},{"type":"localImage","path":"/x.png"}]}`
)

// resumingServer answers a resume with the given turns, oldest first. The reply
// is read from a file, because a shell cannot hold a long one as an argument.
func resumingServer(t *testing.T, turns ...string) string {
	t.Helper()
	for i := range turns {
		turns[i] = `{"id":"t","items":[` + turns[i] + `]}`
	}
	file := filepath.Join(t.TempDir(), "reply")
	reply := `{"thread":{"id":"th-1","model":"fake-model","cwd":"/work","turns":[` + strings.Join(turns, ",") + `]}}`
	if err := os.WriteFile(file, []byte(reply), 0o600); err != nil {
		t.Fatal(err)
	}
	return `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"initialize"'*)    printf '{"id":%s,"result":{}}\n' "$id" ;;
    *'"thread/resume"'*) printf '{"id":%s,"result":' "$id"; cat '` + file + `'; echo '}' ;;
  esac
done
`
}

// resumed opens the session the way cathode does with -resume, up to the point
// where the handshake is done.
func resumed(t *testing.T, server string) model {
	t.Helper()
	fakeAppServer(t, server)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	e, err := newCodexEngine(codexEngineConfig{Mode: "ask", Cwd: "/work", ResumeID: "th-1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	m := newModel(launchConfig{Engine: e, Backend: backendCodex, Mode: "ask", Spinner: "bar", ResumeID: "th-1"})
	frames := make(chan codexFrame, 16)
	sinkTo(e, frames, nil)
	if err := e.Initialize(); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case f := <-frames:
			m.handleCodexEvent(f)
			if f.Method == codexResumeMethod {
				return m
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the UI was not told about the resume")
		}
	}
}

func TestAResumedCodexThreadShowsWhatWasSaid(t *testing.T) {
	m := resumed(t, resumingServer(t, priorPrompt+","+priorThink+","+priorShell, priorEdit+","+priorReply))
	want := []entryKind{entInfo, entUser, entTool, entDiff, entAgent, entInfo}
	if len(m.entries) != len(want) {
		t.Fatalf("%d entries, want %d:\n%s", len(m.entries), len(want), transcript(m))
	}
	for i, k := range want {
		if m.entries[i].kind != k {
			t.Fatalf("entry %d is %+v, want kind %v", i, m.entries[i], k)
		}
	}
	if m.entries[0].text != "— resumed · replaying last 4 entries —" {
		t.Errorf("it starts with %q", m.entries[0].text)
	}
	if got := m.entries[1].text; got != "BUILD-THE-GATE\n[localImage]" {
		t.Errorf("the user said %q", got)
	}
	if got := string(m.entries[2].toolInput); got != priorShell {
		t.Errorf("the card shows %s", got)
	}
	if m.entries[2].toolName != "commandExecution" || m.entries[3].diffs[0].file != "gate.go" || m.entries[4].text != "GATE-DONE" {
		t.Errorf("replayed %+v", m.entries[2:5])
	}
	if m.session != "th-1" || m.modelID != "fake-model" || m.agentCwd != "/work" || m.busy {
		t.Errorf("session %q, model %q, cwd %q, busy %v", m.session, m.modelID, m.agentCwd, m.busy)
	}
}

func TestAResumeWithoutHistorySaysSo(t *testing.T) {
	m := resumed(t, resumingServer(t))
	if m.session != "th-1" || !strings.Contains(transcript(m), "returned no earlier messages") {
		t.Errorf("session %q:\n%s", m.session, transcript(m))
	}
}

// TestAReplayIsTheNewestEntries, counted after what does not show is left out.
func TestAReplayIsTheNewestEntries(t *testing.T) {
	old := strings.Repeat(priorShell+",", replayMax) + priorShell
	m := resumed(t, resumingServer(t, priorPrompt, old, priorEdit+","+priorThink, priorThink+","+priorReply))
	if len(m.entries) != replayMax+2 || m.entries[1].kind != entTool ||
		m.entries[replayMax-1].kind != entDiff || m.entries[replayMax].text != "GATE-DONE" {
		t.Errorf("%d entries, want the newest %d between two lines", len(m.entries), replayMax)
	}
}

// TestALongReplyDoesNotEndTheSession: a few images are enough for one.
func TestALongReplyDoesNotEndTheSession(t *testing.T) {
	image := `{"type":"imageView","id":"i1","data":"` + strings.Repeat("A", 9<<20) + `"}`
	m := resumed(t, resumingServer(t, image+","+priorReply))
	if m.session != "th-1" || strings.Contains(transcript(m), "session ended") || !strings.Contains(transcript(m), "GATE-DONE") {
		t.Errorf("session %q", m.session)
	}
}

// TestAPromptDuringTheHandshakeIsKept: codex has no thread to put it in, and on
// screen it would stand above the conversation it follows.
func TestAPromptDuringTheHandshakeIsKept(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &fakeEngine{}
	m := newModel(launchConfig{Engine: f, Backend: backendCodex, Mode: "ask", Spinner: "bar", ResumeID: "th-1"})
	m.input.SetValue("too soon")
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if m, _ = step(t, m, enter); len(f.sent) != 0 || m.input.Value() != "too soon" || !strings.Contains(transcript(m), "is starting") {
		t.Errorf("sent %q, the input holds %q", f.sent, m.input.Value())
	}
	m, _ = step(t, m, engineReadyMsg{engine: f})
	if m, _ = step(t, m, enter); len(f.sent) != 1 || m.input.Value() != "" {
		t.Errorf("sent %q after the handshake, the input holds %q", f.sent, m.input.Value())
	}
}

// TestTheThreadIsClosedUntilTheReplayIsHandedOver, so no turn is in it twice.
func TestTheThreadIsClosedUntilTheReplayIsHandedOver(t *testing.T) {
	fakeAppServer(t, resumingServer(t, priorReply))
	e, err := newCodexEngine(codexEngineConfig{Mode: "ask", ResumeID: "th-1"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	var sent error
	e.mu.Lock()
	e.sink = func(msg tea.Msg) {
		if cm, ok := msg.(codexMsg); ok && cm.frame.Method == codexResumeMethod {
			sent = e.Send("too soon")
		}
	}
	e.mu.Unlock()
	if err := e.Initialize(); err != nil {
		t.Fatal(err)
	}
	if sent == nil {
		t.Error("a prompt was taken before the replay was handed over")
	}
}

// TestCodexItemsReachTheScreen: an entry shows only once it is rendered.
func TestCodexItemsReachTheScreen(t *testing.T) {
	m := resumed(t, resumingServer(t, priorPrompt))
	m, _ = step(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	m, _ = step(t, m, codexMsg{frame: codexFrame{Method: "item/completed", Params: []byte(`{"item":` + priorReply + `}`)}})
	if view := m.View(); !strings.Contains(view, "BUILD-THE-GATE") || !strings.Contains(view, "GATE-DONE") {
		t.Errorf("the screen shows:\n%s", view)
	}
}

// TestTheLastWordsOfCodexAreRead, also when it dies before the line ends.
func TestTheLastWordsOfCodexAreRead(t *testing.T) {
	fakeAppServer(t, `printf '{"method":"error","params":{"message":"LAST WORDS"}}'`)
	e, err := newCodexEngine(codexEngineConfig{Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		e.mu.Lock()
		held := append([]tea.Msg(nil), e.backlog...)
		e.mu.Unlock()
		if n := len(held); n > 0 && held[n-1].(codexMsg).frame.Method == codexClosedMethod {
			if n != 2 || !strings.Contains(string(held[0].(codexMsg).frame.Params), "LAST WORDS") {
				t.Errorf("the UI gets %+v", held)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("codex did not end")
		}
	}
}
