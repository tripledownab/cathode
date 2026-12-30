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

// Frames in the shape codex 0.180.0 sends them.
func compactionItem(event string) codexFrame {
	return codexFrame{Method: "item/" + event, Params: []byte(`{"item":{"type":"contextCompaction","id":"cc-1"}}`)}
}

func turnFrame(event, id string) codexFrame {
	return codexFrame{Method: "turn/" + event, Params: []byte(`{"turn":{"id":"` + id + `","durationMs":3409}}`)}
}

const (
	usageOfATurn       = `{"tokenUsage":{"total":{"totalTokens":90000,"outputTokens":5},"last":{"totalTokens":52005,"inputTokens":52000}}}`
	usageOfACompaction = `{"tokenUsage":{"total":{"totalTokens":90000,"outputTokens":5},"last":{"totalTokens":14892,"inputTokens":0}}}`
)

// onCodex is an idle codex session with 52K in its context.
func onCodex(t *testing.T) (model, *fakeEngine) {
	t.Helper()
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	f := &fakeEngine{}
	m := newModel(launchConfig{Engine: f, Backend: backendCodex, Mode: "ask", Spinner: "bar"})
	m, _ = step(t, m, engineReadyMsg{engine: f})
	return feed(t, m, codexFrame{Method: "thread/tokenUsage/updated", Params: []byte(usageOfATurn)}), f
}

func feed(t *testing.T, m model, frames ...codexFrame) model {
	t.Helper()
	for _, f := range frames {
		m, _ = step(t, m, codexMsg{frame: f})
	}
	return m
}

func typed(t *testing.T, m model, text string) model {
	t.Helper()
	m.splash = false // or the key would only close it
	m.input.SetValue(text)
	m, _ = step(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	return m
}

func TestCompactOnCodex(t *testing.T) {
	m, f := onCodex(t)
	m = typed(t, m, "/compact")
	if f.last() != "/compact" || !m.busy {
		t.Fatalf("asked for %q, busy %v", f.sent, m.busy)
	}
	m = feed(t, m, turnFrame("started", "tu-2"), compactionItem("started"))
	if !m.compacting() || !strings.Contains(transcript(m), "→ compacting context…") {
		t.Fatalf("no progress is shown:\n%s", transcript(m))
	}
	m.compactAt = m.compactAt.Add(-30 * time.Second)
	m, _ = step(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	if view := m.View(); !strings.Contains(view, " 30s") || strings.Contains(view, "typical") {
		t.Errorf("the bar claims a duration measured on claude, or is not there:\n%s", view)
	}
	m = feed(t, m, codexFrame{Method: "thread/tokenUsage/updated", Params: []byte(usageOfACompaction)}, compactionItem("completed"))
	if m.compacting() || m.ctxTokens != 14892 {
		t.Errorf("the bar is up: %v, the gauge shows %d", m.compacting(), m.ctxTokens)
	}
	if want := "✓ compacted 52.0K → 14.9K in 30s"; !strings.Contains(transcript(m), want) {
		t.Errorf("want %q in:\n%s", want, transcript(m))
	}
	m = feed(t, m, turnFrame("completed", "tu-2"))
	if m = typed(t, m, "go on"); f.last() != "go on" {
		t.Errorf("the next prompt was not sent: %q", f.sent)
	}
}

type wire struct{ strings.Builder }

func (*wire) Close() error { return nil }

// TestCompactOnClaude is a turn like any other, so prompts go through during it.
func TestCompactOnClaude(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	in := &wire{}
	m := newModel(launchConfig{Engine: &claudeEngine{stdin: in}, Mode: "ask", Spinner: "bar"})
	m = typed(t, m, "/compact")
	if !strings.Contains(in.String(), `"text":"/compact"`) || !m.busy {
		t.Errorf("claude got %q, busy %v", in.String(), m.busy)
	}
	m.startCompacting()
	m.compactAt = m.compactAt.Add(-30 * time.Second)
	m, _ = step(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	if view := m.View(); !strings.Contains(view, "typical") {
		t.Errorf("the bar does not say how long it takes:\n%s", view)
	}
	if m = typed(t, m, "and then"); !strings.Contains(in.String(), "and then") {
		t.Errorf("the prompt was held back:\n%s", transcript(m))
	}
}

// TestCodexCompactsByItself in the middle of a turn, which goes on after it and
// takes prompts all the time.
func TestCodexCompactsByItself(t *testing.T) {
	m, f := onCodex(t)
	m = typed(t, m, "do it")
	m = feed(t, m, turnFrame("started", "tu-2"), compactionItem("started"))
	if m = typed(t, m, "and this"); f.last() != "and this" {
		t.Errorf("the prompt was held back: %q", f.sent)
	}
	m = feed(t, m, compactionItem("completed"))
	if !strings.Contains(transcript(m), "✓ auto-compacted 52.0K") || strings.Contains(transcript(m), "→ 52.0K") {
		t.Errorf("no new size was reported, and the transcript is:\n%s", transcript(m))
	}
	if m.compacting() || !m.busy {
		t.Errorf("the bar is up: %v, busy: %v", m.compacting(), m.busy)
	}
}

// TestAPromptDuringACompactionIsKept: codex refuses it, so it would be lost.
func TestAPromptDuringACompactionIsKept(t *testing.T) {
	m, f := onCodex(t)
	m = typed(t, m, "/compact")
	held := func(when string) {
		t.Helper()
		m = typed(t, m, "too soon")
		if f.last() != "/compact" || m.input.Value() != "too soon" {
			t.Errorf("%s: sent %q, the input holds %q", when, f.sent, m.input.Value())
		}
	}
	held("before codex opens the turn")
	if m = typed(t, m.interrupt(), "/compact"); len(f.sent) != 1 {
		t.Errorf("a second compaction was asked for: %q", f.sent)
	}
	m = feed(t, m, turnFrame("started", "tu-2"), compactionItem("started"))
	held("while it compacts")
	m = m.interrupt()
	held("until the interrupt has landed")
	if m = typed(t, m, "/compact"); len(f.sent) != 1 {
		t.Errorf("a second compaction was asked for: %q", f.sent)
	}
	m = feed(t, m, turnFrame("completed", "tu-2"))
	if m = typed(t, m, "now"); f.last() != "now" {
		t.Errorf("it was held back after the turn: %q", f.sent)
	}
}

// TestCompactWaitsForAnInterruptedTurn, which ends a little after esc. Its end
// would pass for the end of the compaction.
func TestCompactWaitsForAnInterruptedTurn(t *testing.T) {
	m, f := onCodex(t)
	m = typed(t, m, "do it").interrupt() // before codex has opened it
	if m = typed(t, m, "/compact"); f.last() != "do it" {
		t.Errorf("sent %q before the turn", f.last())
	}
	m = feed(t, m, turnFrame("started", "tu-1")).interrupt()
	if m = typed(t, m, "/compact"); f.last() != "do it" {
		t.Errorf("sent %q in the turn", f.last())
	}
	// A prompt sent after esc can get a turn of its own, once the first has ended.
	m = feed(t, m, turnFrame("completed", "tu-1"), turnFrame("started", "tu-2")).interrupt()
	if m = typed(t, m, "/compact"); f.last() != "do it" {
		t.Errorf("sent %q in the second turn", f.last())
	}
	m = feed(t, m, turnFrame("completed", "tu-2"))
	if m = typed(t, m, "/compact"); f.last() != "/compact" {
		t.Errorf("sent %q after the turns", f.last())
	}
}

func TestACompactionThatDoesNotFinishLeavesNoBar(t *testing.T) {
	for name, end := range map[string]codexFrame{
		"the turn ends":   turnFrame("completed", "tu-2"),
		"the turn fails":  turnFrame("failed", "tu-2"),
		"codex goes away": {Method: codexClosedMethod},
	} {
		m, _ := onCodex(t)
		m = feed(t, typed(t, m, "/compact"), turnFrame("started", "tu-2"), compactionItem("started"), end)
		if m.compacting() || m.busy || m.compactAsked || m.codexTurn || strings.Contains(transcript(m), "✓") {
			t.Errorf("%s: bar %v, busy %v, asked %v:\n%s", name, m.compacting(), m.busy, m.compactAsked, transcript(m))
		}
	}
}

func TestCompactIsRefusedWhileItCannotRun(t *testing.T) {
	m, f := onCodex(t)
	m = typed(t, m, "do it")
	if m = typed(t, m, "/compact"); f.last() != "do it" || !strings.Contains(transcript(m), "busy") {
		t.Errorf("codex would stop the turn: %q", f.sent)
	}
	m, f = onCodex(t)
	m.started = nil
	if m = typed(t, m, "/compact"); len(f.sent) != 0 || m.busy || !strings.Contains(transcript(m), "is starting") {
		t.Errorf("there is no thread yet: %q, busy %v", f.sent, m.busy)
	}
}

// TestCodexCanBeLeftWhileATurnHangs: esc and then /backend has to work.
func TestCodexCanBeLeftWhileATurnHangs(t *testing.T) {
	m, _ := onCodex(t)
	m = feed(t, typed(t, m, "do it"), turnFrame("started", "tu-1")).interrupt()
	if m = typed(t, m, "/backend claude"); strings.Contains(transcript(m), "still working") {
		t.Errorf("the switch is refused:\n%s", transcript(m))
	}
}

// TestAnEarlyInterruptStopsTheTurn that codex accepted but has not started.
func TestAnEarlyInterruptStopsTheTurn(t *testing.T) {
	for _, c := range []struct {
		name  string
		start bool // ask for a turn first
		stop  bool
		want  bool
	}{{"esc", true, true, true}, {"no esc", true, false, false}, {"esc with no turn", false, true, false}} {
		log := filepath.Join(t.TempDir(), "log")
		fakeAppServer(t, "exec 3>'"+log+"'\n"+`
while IFS= read -r line; do
  printf '%s\n' "$line" >&3
  case "$line" in *'"go"'*) printf '{"method":"turn/started","params":{"turn":{"id":"tu-9"}}}\n' ;; esac
done
`)
		e, err := newCodexEngine(codexEngineConfig{Mode: "ask"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Close)
		frames := make(chan codexFrame, 16)
		sinkTo(e, frames, nil)
		e.mu.Lock()
		e.threadID = "th-1"
		e.mu.Unlock()
		if c.start {
			err = e.Compact()
		}
		if c.stop && err == nil {
			err = e.Interrupt()
		}
		if err != nil {
			t.Fatal(err)
		}
		_ = e.notify("go", map[string]any{})
		select {
		case <-frames:
		case <-time.After(5 * time.Second):
			t.Fatal("the turn did not start")
		}
		_ = e.notify("last", map[string]any{})
		var got string
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end) && !strings.Contains(got, `"last"`); time.Sleep(5 * time.Millisecond) {
			b, _ := os.ReadFile(log)
			got = string(b)
		}
		if sent := strings.Contains(got, `"turn/interrupt"`) && strings.Contains(got, `"tu-9"`); sent != c.want {
			t.Errorf("%s: interrupted %v, want %v:\n%s", c.name, sent, c.want, got)
		}
	}
}

func TestASwitchForgetsTheCompaction(t *testing.T) {
	m, _ := onCodex(t)
	m = typed(t, m, "/compact")
	m.resetForBackend()
	if m.compactAsked || m.codexTurn {
		t.Errorf("the next agent takes no prompts: %v", m.compactAsked)
	}
}

// TestARefusedRequestGivesThePromptBack: no turn starts, so none ends either.
func TestARefusedRequestGivesThePromptBack(t *testing.T) {
	refusing := strings.Replace(echoServer, `*'"turn/start"'*)   printf '{"id":%s,"result":{"turn":{"id":"tu-1"}}}\n' "$id"
                        printf '{"method":"turn/started","params":{"turn":{"id":"tu-1"}}}\n' ;;`,
		`*'"turn/start"'*|*'"thread/compact/start"'*'"th-1"'*) printf '{"id":%s,"error":{"code":-32600,"message":"REFUSED"}}\n' "$id" ;;`, 1)
	for _, text := range []string{"/compact", "do it"} {
		fakeAppServer(t, refusing)
		t.Setenv("XDG_STATE_HOME", t.TempDir())
		e, err := newCodexEngine(codexEngineConfig{Mode: "ask"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(e.Close)
		if e.Compact() == nil {
			t.Error("a compaction was taken without a thread")
		}
		frames := make(chan codexFrame, 16)
		sinkTo(e, frames, nil)
		if err := e.Initialize(); err != nil {
			t.Fatal(err)
		}
		m := newModel(launchConfig{Engine: e, Backend: backendCodex, Mode: "ask", Spinner: "bar"})
		m, _ = step(t, m, engineReadyMsg{engine: e})
		if m = typed(t, m, text); !m.busy {
			t.Fatalf("%s was not sent:\n%s", text, transcript(m))
		}
		for deadline := time.After(5 * time.Second); !strings.Contains(transcript(m), "REFUSED"); {
			select {
			case f := <-frames:
				m = feed(t, m, f)
			case <-deadline:
				t.Fatalf("%s: the refusal is not shown:\n%s", text, transcript(m))
			}
		}
		if m.busy || m.compactAsked || m.codexTurn {
			t.Errorf("%s: busy %v, asked %v", text, m.busy, m.compactAsked)
		}
		_ = e.Interrupt()
		e.mu.Lock()
		if e.stopNext {
			t.Errorf("%s: esc now would stop the next turn", text)
		}
		e.mu.Unlock()
	}
}

// TestAFailedCallDoesNotEndTheTurn: a prompt that could not join it, or a request
// that opens none.
func TestAFailedCallDoesNotEndTheTurn(t *testing.T) {
	fakeAppServer(t, echoServer)
	e, err := newCodexEngine(codexEngineConfig{Mode: "ask"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	frames := make(chan codexFrame, 16)
	sinkTo(e, frames, nil)
	e.emitRefusal("model/list", "BOOM")
	e.noteTurn(turnFrame("started", "tu-1"))
	e.emitRefusal("turn/start", "BOOM")
	for i := 0; i < 2; i++ {
		m, _ := onCodex(t)
		m = feed(t, typed(t, m, "/compact"), <-frames)
		if !m.busy || !m.compactAsked || !strings.Contains(transcript(m), "BOOM") {
			t.Errorf("busy %v, asked %v:\n%s", m.busy, m.compactAsked, transcript(m))
		}
	}
}

func TestAReplayedCompactionIsOneLine(t *testing.T) {
	m := resumed(t, resumingServer(t, priorPrompt+`,{"type":"contextCompaction","id":"cc-1"},`+priorReply))
	if len(m.entries) != 5 || m.entries[2].kind != entInfo || m.entries[2].text != compactDoneText {
		t.Errorf("replayed:\n%s", transcript(m))
	}
}

// TestCodexLiveCompact spends two turns and a compaction. What was said before
// has to be known after it.
func TestCodexLiveCompact(t *testing.T) {
	if os.Getenv("CATHODE_CODEX_LIVE") == "" {
		t.Skip("set CATHODE_CODEX_LIVE=1 to run against the real codex CLI")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	e, err := newCodexEngine(codexEngineConfig{Mode: "plan", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.Close)
	frames := make(chan codexFrame, 1024)
	sinkTo(e, frames, nil)
	if err := e.Initialize(); err != nil {
		t.Fatal(err)
	}
	m := newModel(launchConfig{Engine: e, Backend: backendCodex, Mode: "plan", Spinner: "bar"})
	m, _ = step(t, m, engineReadyMsg{engine: e})
	for _, text := range []string{"The code word is KINGFISHER. Reply OK and use no tools.", "/compact", "Reply with the code word only."} {
		m = typed(t, m, text)
		for deadline := time.After(90 * time.Second); m.busy; {
			select {
			case f := <-frames:
				m = feed(t, m, f)
			case <-deadline:
				t.Fatalf("%q did not end:\n%s", text, transcript(m))
			}
		}
		if m.ctxTokens == 0 {
			t.Errorf("the gauge is empty after %q", text)
		}
	}
	t.Log(transcript(m))
	if !strings.Contains(transcript(m), "✓ compacted") || m.compacting() {
		t.Error("the compaction is not reported")
	}
	last := ""
	for _, en := range m.entries {
		if en.kind == entAgent {
			last = en.text
		}
	}
	if !strings.Contains(last, "KINGFISHER") {
		t.Errorf("after the compaction it says %q", last)
	}
}
