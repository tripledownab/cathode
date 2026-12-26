// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// driven is the real model, with a way in and a way to look at it. The test
// runs on another goroutine, so it only touches the model through run.
type driven struct{ m model }

type runMsg func(*model) tea.Cmd

func (d driven) Init() tea.Cmd { return d.m.Init() }
func (driven) View() string    { return "" }
func (d driven) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if run, ok := msg.(runMsg); ok {
		cmd := run(&d.m)
		return d, cmd
	}
	next, cmd := d.m.Update(msg)
	d.m = next.(model)
	return d, cmd
}

// TestCodexLiveHandoff takes one conversation from claude to codex and back,
// through /backend. It proves what a stand-in cannot: that each CLI still takes
// the arguments for a note, and that codex writes one while its app-server has
// the thread open. Needs both CLIs logged in, and spends a little.
func TestCodexLiveHandoff(t *testing.T) {
	if os.Getenv("CATHODE_CODEX_LIVE") == "" {
		t.Skip("set CATHODE_CODEX_LIVE=1 to run against the real CLIs")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	home, err := os.Getwd()
	if err == nil {
		err = os.Chdir(t.TempDir())
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(home) })

	cfg := EngineConfig{PermissionMode: modeToPermission("plan")}
	engine, err := startEngine(backendClaude, cfg, "plan", "", "")
	if err != nil {
		t.Fatal(err)
	}
	prog := &progRef{}
	p := tea.NewProgram(driven{newModel(launchConfig{
		Engine: engine, Backend: backendClaude, EngineCfg: cfg, Prog: prog, Mode: "plan", Spinner: "bar",
		Opening: "We are choosing a name for a bird feeder. I decided on KINGFISHER. Reply with OK and nothing else.",
	})}, tea.WithInput(nil), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	prog.set(p)
	go engine.Pipe(p)
	over := make(chan model, 1)
	go func() {
		final, _ := p.Run()
		over <- final.(driven).m
	}()
	defer func() {
		p.Quit()
		m := <-over
		m.engine.Close()
	}()

	// answered waits for a reply from backend, and returns the whole transcript.
	answered := func(backend string) string {
		t.Helper()
		for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
			got := make(chan string, 1)
			var idle bool
			p.Send(runMsg(func(m *model) tea.Cmd {
				idle = m.backend == backend && m.handoff == nil && m.opening == "" && !m.busy &&
					m.session != "" && m.entries[len(m.entries)-1].kind != entUser
				got <- transcript(*m)
				return nil
			}))
			if said := <-got; idle {
				return said
			}
		}
		t.Fatalf("no answer from %s", backend)
		return ""
	}

	seen := len(answered(backendClaude))
	for _, to := range []string{backendCodex, backendClaude} {
		p.Send(runMsg(func(m *model) tea.Cmd { return m.commitBackend(to) }))
		all := answered(to)
		said := all[seen:]
		seen = len(all)
		t.Logf("to %s:\n%s", to, said)
		if !strings.Contains(said, "switched to "+to+" · handed over a note") {
			t.Errorf("%s was not given a note", to)
		}
		if _, reply, _ := strings.Cut(said, "</handoff>"); !strings.Contains(reply, "KINGFISHER") {
			t.Errorf("%s does not know what was decided", to)
		}
	}
}
