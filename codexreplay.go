// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// ---- the transcript of a resumed codex thread ----
//
// codex loads the thread into its context itself. This only puts back on screen
// what was said, as transcript.go does for claude. It asks codex rather than
// reading its files, whose format is codex's own business.

// codexResumed is what emitResumed hands the UI. Thread has the shape that
// thread/started has, which codex does not send for a resume.
type codexResumed struct {
	Thread json.RawMessage   `json:"thread"`
	Items  []json.RawMessage `json:"items"` // the last ones that show, oldest first
}

// emitResumed sends the UI the thread and its last items, out of the reply to
// thread/resume. codex calls the turns in that reply deprecated, in favour of
// paged requests. But the page of items is refused for a thread from an early
// version, and a resume without turns gives such a thread no token count.
func (e *codexEngine) emitResumed(reply json.RawMessage) {
	var in struct {
		Thread map[string]json.RawMessage `json:"thread"`
	}
	var turns []struct {
		Items []json.RawMessage `json:"items"`
	}
	_ = json.Unmarshal(reply, &in) // openThread has decoded it already
	_ = json.Unmarshal(in.Thread["turns"], &turns)
	delete(in.Thread, "turns")

	var out codexResumed
	for i := len(turns) - 1; i >= 0; i-- {
		for j := len(turns[i].Items) - 1; j >= 0 && len(out.Items) < replayMax; j-- {
			if _, ok := codexPriorEntry(turns[i].Items[j], ""); ok {
				out.Items = append(out.Items, turns[i].Items[j])
			}
		}
	}
	slices.Reverse(out.Items)
	out.Thread, _ = json.Marshal(in.Thread)
	// Marshal would write & and < as escapes, and a tool card shows its JSON as
	// it is.
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
	e.emit(codexFrame{Method: codexResumeMethod, Params: b.Bytes()})
}

// replayCodex puts the resumed thread on screen.
func (m *model) replayCodex(f codexFrame) {
	var r codexResumed
	var t struct {
		Thread struct {
			Cwd string `json:"cwd"`
		} `json:"thread"`
	}
	if json.Unmarshal(f.Params, &r) != nil || json.Unmarshal(f.Params, &t) != nil {
		return
	}
	if len(r.Items) == 0 {
		m.add(entInfo, "— resumed · codex returned no earlier messages —")
	} else {
		m.add(entInfo, replayedLine(len(r.Items)))
	}
	for _, item := range r.Items {
		if e, ok := codexPriorEntry(item, t.Thread.Cwd); ok {
			m.entries = append(m.entries, e)
		}
	}
	m.noteCodexThread(f)
}

// codexPriorEntry is codexEntry for an item out of the history. What the user
// said is shown here, because nothing else has put it on screen. Reasoning is
// left out, as it is when a claude session is replayed.
func codexPriorEntry(item json.RawMessage, root string) (entry, bool) {
	var it struct {
		Type    string `json:"type"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	// content is a list of strings on some kinds, which leaves Type decoded.
	if err := json.Unmarshal(item, &it); err != nil && it.Type == "" {
		return entry{}, false
	}
	switch it.Type {
	case "", "reasoning":
		return entry{}, false
	case "userMessage":
		var said []string
		for _, c := range it.Content {
			t := stripReminder(c.Text)
			if c.Type != "text" {
				t = "[" + c.Type + "]"
			}
			said = append(said, t)
		}
		t := strings.TrimSpace(strings.Join(said, "\n"))
		return entry{kind: entUser, text: t}, t != ""
	}
	return codexEntry(it.Type, item, root)
}

// replayedLine heads a replay, on either backend.
func replayedLine(n int) string {
	return fmt.Sprintf("— resumed · replaying last %d entries —", n)
}
