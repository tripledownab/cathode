// Copyright 2026 Triple Down AB
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
)

// codexItem renders one conversation item. started says whether this is the
// opening event, which is the one that carries a tool item's content.
func (m *model) codexItem(f codexFrame, started bool) {
	var p struct {
		Item json.RawMessage `json:"item"`
	}
	if json.Unmarshal(f.Params, &p) != nil || len(p.Item) == 0 {
		return
	}
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if json.Unmarshal(p.Item, &head) != nil {
		return
	}

	switch head.Type {
	case "userMessage":
		// Already in the transcript: sendTurn adds the typed text before the
		// turn opens, the same reason stream.go hides claude's echo.
		return
	case "contextCompaction":
		m.noteCodexCompaction(started)
		return
	case "agentMessage", "reasoning":
		if started {
			return // text arrives on completion
		}
	default:
		// A tool item. Its content is on the opening event, and the id pairs it
		// with the approval request that may follow, so noteToolCard keeps the
		// two from both drawing (toolcard.go).
		if !started {
			return
		}
		if head.ID != "" && !m.noteToolCard(head.ID) {
			return
		}
	}
	if e, ok := codexEntry(head.Type, p.Item, m.agentCwd); ok {
		m.entries = append(m.entries, e)
		m.rebuild()
	}
}

// codexEntry is how one item looks in the transcript, live and on a replay. It
// reports false for an item with nothing to show.
func codexEntry(kind string, item json.RawMessage, root string) (entry, bool) {
	switch kind {
	case "agentMessage":
		var a struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(item, &a)
		t := strings.TrimSpace(a.Text)
		return entry{kind: entAgent, text: t}, t != ""
	case "reasoning":
		t := codexReasoningText(item)
		return entry{kind: entThinking, text: t}, t != ""
	case "contextCompaction":
		return entry{kind: entInfo, text: compactDoneText}, true
	case "fileChange":
		if ds := codexFileDiffs(item, root); len(ds) > 0 {
			return entry{kind: entDiff, diffs: ds}, true
		}
	}
	return entry{kind: entTool, toolName: kind, toolInput: item}, true
}

// codexFileDiffs turns an item/fileChange into diff cards.
//
// The `diff` field means two different things depending on the kind, which is
// the whole reason this function exists rather than one assignment:
//
//	add     the new file's CONTENT
//	delete  the removed file's CONTENT
//	update  an already-computed unified hunk ("@@ -1,3 +1,3 @@ …")
//
// All three were confirmed against the live CLI. An update carries no copy of
// the whole file, so there is no before/after pair to build — it goes through
// fileDiff.unified, which both renderers accept because they parse unified
// text anyway.
func codexFileDiffs(raw json.RawMessage, root string) []fileDiff {
	var it struct {
		Changes []struct {
			Path string `json:"path"`
			Kind struct {
				Type string `json:"type"`
			} `json:"kind"`
			Diff string `json:"diff"`
		} `json:"changes"`
	}
	if json.Unmarshal(raw, &it) != nil {
		return nil
	}
	var out []fileDiff
	for _, c := range it.Changes {
		if c.Path == "" {
			continue
		}
		d := fileDiff{file: codexShortPath(c.Path, root)}
		switch c.Kind.Type {
		case "add":
			d.new = c.Diff
		case "delete":
			d.old = c.Diff
		case "update":
			d.unified = c.Diff
		default:
			continue // an unknown kind: a plain card says more than a blank diff
		}
		out = append(out, d)
	}
	return out
}

// codexShortPath trims the session's working root off a change path.
//
// codex reports absolute paths. The card title is more readable relative, and
// a screenshot of a session then carries no home directory. root is what the
// agent reported for the thread, NOT os.Getwd: those are equal by convention
// only, and a session rooted elsewhere would render every path in full.
// Falls back to the original when root is unknown or the path sits outside it.
func codexShortPath(p, root string) string {
	if root == "" {
		return p
	}
	rel, err := filepath.Rel(root, p)
	if err != nil || rel == "" || strings.HasPrefix(rel, "..") {
		return p
	}
	return rel
}

// codexReasoningText flattens a reasoning item. The summary is what the
// interactive UI shows, so prefer it and fall back to the full content.
func codexReasoningText(raw json.RawMessage) string {
	var r struct {
		Summary []string `json:"summary"`
		Content []string `json:"content"`
	}
	if json.Unmarshal(raw, &r) != nil {
		return ""
	}
	if t := strings.TrimSpace(strings.Join(r.Summary, "\n\n")); t != "" {
		return t
	}
	return strings.TrimSpace(strings.Join(r.Content, "\n\n"))
}
