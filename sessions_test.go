// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func newTestStore(t *testing.T) *sessionStore {
	t.Helper()
	return &sessionStore{
		entries: map[string]sessionInfo{},
		path:    filepath.Join(t.TempDir(), "sessions.jsonl"),
	}
}

// TestSessionTouchUpsertsAndBumps pins that Touch creates a new entry and that
// a follow-up Touch with empty fields preserves prior metadata while still
// bumping LastUsed — the picker depends on that ordering.
func TestSessionTouchUpsertsAndBumps(t *testing.T) {
	s := newTestStore(t)
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	s.Touch("abc123", "sonnet", "/work/repo", "fix the bug", backendClaude, t0)

	got := s.entries["abc123"]
	if got.Model != "sonnet" || got.Cwd != "/work/repo" || got.First != "fix the bug" {
		t.Fatalf("initial Touch lost metadata: %+v", got)
	}

	// Empty-field follow-up: must not overwrite existing values, must bump time.
	t1 := t0.Add(5 * time.Minute)
	s.Touch("abc123", "", "", "", backendClaude, t1)
	got = s.entries["abc123"]
	if got.Model != "sonnet" || got.Cwd != "/work/repo" || got.First != "fix the bug" {
		t.Fatalf("follow-up Touch clobbered metadata: %+v", got)
	}
	if !got.LastUsed.Equal(t1) {
		t.Fatalf("LastUsed not bumped: got %v want %v", got.LastUsed, t1)
	}
}

// TestSessionAllSortsByRecency pins that the picker gets newest-first ordering.
func TestSessionAllSortsByRecency(t *testing.T) {
	s := newTestStore(t)
	s.Touch("older", "m", "/a", "p1", backendClaude, time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC))
	s.Touch("middle", "m", "/b", "p2", backendClaude, time.Date(2026, 6, 15, 0, 0, 0, 0, time.UTC))
	s.Touch("newest", "m", "/c", "p3", backendClaude, time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC))

	got := s.All()
	if len(got) != 3 {
		t.Fatalf("len=%d, want 3", len(got))
	}
	if got[0].ID != "newest" || got[1].ID != "middle" || got[2].ID != "older" {
		t.Fatalf("order = %v, want [newest middle older]", []string{got[0].ID, got[1].ID, got[2].ID})
	}
}

// TestSessionItemsFiltersByCwd pins that the picker only shows sessions
// recorded against the caller's current directory — running doorway in
// /work/repoA must not surface sessions from /work/repoB.
func TestSessionItemsFiltersByCwd(t *testing.T) {
	s := newTestStore(t)
	t0 := time.Date(2026, 6, 15, 10, 0, 0, 0, time.UTC)
	s.Touch("here1", "m", "/work/repoA", "p", backendClaude, t0)
	s.Touch("here2", "m", "/work/repoA/", "p", backendClaude, t0) // trailing slash → same after Clean
	s.Touch("other", "m", "/work/repoB", "p", backendClaude, t0)
	s.Touch("legacy", "m", "", "p", backendClaude, t0) // pre-cwd entry

	items := sessionItems(s, "/work/repoA", backendClaude)
	if len(items) != 2 {
		t.Fatalf("len=%d, want 2 (here1, here2); got %+v", len(items), items)
	}
	ids := map[string]bool{}
	for _, it := range items {
		ids[it.id] = true
	}
	if !ids["here1"] || !ids["here2"] {
		t.Fatalf("missing expected ids: %+v", items)
	}
	if ids["other"] || ids["legacy"] {
		t.Fatalf("unwanted ids leaked through filter: %+v", items)
	}

	// Empty cwd disables the filter — used by tests that don't care about it.
	// It reads no session files either, wherever an empty path would resolve to.
	t.Setenv("HOME", t.TempDir())
	root, err := claudeProjectDir("")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray.jsonl"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if len(sessionItems(s, "", backendClaude)) != 4 {
		t.Fatalf("empty-cwd filter should return all entries")
	}
}

// TestBuildResumeArgvDropsExistingResume pins that re-exec doesn't accumulate
// stale -resume flags when chaining picks across sessions.
func TestBuildResumeArgvDropsExistingResume(t *testing.T) {
	in := []string{"/bin/cathode", "-mode", "ask", "-resume", "old-id", "-spinner", "shade"}
	out := buildResumeArgv(in, "new-id", "ask")
	want := []string{"/bin/cathode", "-spinner", "shade", "-resume", "new-id", "-mode", "ask"}
	if !sameArgv(out, want) {
		t.Fatalf("out = %v\nwant %v", out, want)
	}
}

// TestBuildResumeArgvAppendsWhenAbsent pins the first-time path.
func TestBuildResumeArgvAppendsWhenAbsent(t *testing.T) {
	in := []string{"/bin/cathode", "-mode", "ask"}
	out := buildResumeArgv(in, "fresh-id", "ask")
	want := []string{"/bin/cathode", "-resume", "fresh-id", "-mode", "ask"}
	if !sameArgv(out, want) {
		t.Fatalf("out = %v\nwant %v", out, want)
	}
}

// The mode is mutable in-session (Shift+Tab), so a re-exec must carry the live
// one, not whatever argv launched with. Before this, toggling /sysprompt from
// AUTO dropped you back to the launch mode without saying so.
func TestBuildResumeArgvCarriesLiveMode(t *testing.T) {
	in := []string{"/bin/cathode", "-mode", "ask", "-ctx", "1m"}
	out := buildResumeArgv(in, "id", "build")
	want := []string{"/bin/cathode", "-ctx", "1m", "-resume", "id", "-mode", "build"}
	if !sameArgv(out, want) {
		t.Fatalf("out = %v\nwant %v", out, want)
	}
	// The =-joined form has no separate value argument to skip; mishandling it
	// would swallow the *next* unrelated flag.
	eq := buildResumeArgv([]string{"/bin/cathode", "-mode=plan", "-spinner", "scan"}, "id", "build")
	wantEq := []string{"/bin/cathode", "-spinner", "scan", "-resume", "id", "-mode", "build"}
	if !sameArgv(eq, wantEq) {
		t.Fatalf("=-form: out = %v\nwant %v", eq, wantEq)
	}
}

func sameArgv(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The picker must only offer sessions this backend can actually resume.
//
// Handing a claude session id to codex is not a cosmetic mismatch: thread/resume
// has never seen that id and the handshake fails. Records written before cathode
// had a second backend carry no backend at all, and those are claude's.
func TestSessionItemsFilterByBackend(t *testing.T) {
	s := newTestStore(t)
	const cwd = "/work/repo"
	t0 := time.Date(2026, 6, 14, 0, 0, 0, 0, time.UTC)
	s.Touch("claude-one", "sonnet", cwd, "p", backendClaude, t0)
	s.Touch("codex-one", "gpt-x", cwd, "p", backendCodex, t0)
	s.Touch("legacy", "sonnet", cwd, "p", "", t0) // pre-dates the field

	ids := func(backend string) map[string]bool {
		out := map[string]bool{}
		for _, it := range sessionItems(s, cwd, backend) {
			out[it.id] = true
		}
		return out
	}

	c := ids(backendClaude)
	if !c["claude-one"] || !c["legacy"] {
		t.Errorf("claude picker = %v, want its own session and the untagged one", c)
	}
	if c["codex-one"] {
		t.Error("claude picker offers a codex thread")
	}

	x := ids(backendCodex)
	if !x["codex-one"] {
		t.Errorf("codex picker = %v, want its own thread", x)
	}
	if x["claude-one"] || x["legacy"] {
		t.Errorf("codex picker offers claude sessions: %v", x)
	}
}
