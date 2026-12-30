# Cathode

A **Bubble Tea TUI over an agent CLI's own protocol** (wordmark: `cath0d3`).
Drives `claude` over Claude Code stream-json, or `codex` over its `app-server`
JSON-RPC — see [Backends](#backends).

<p align="center">
  <img src="assets/cathode-splash.svg" alt="cath0d3 boot splash" width="640"><br><br>
  <img src="assets/cathode-preview.svg" alt="cath0d3 reviewing an edit in ask mode" width="780">
</p>

<sub>Rendered in the built-in **Catppuccin Mocha** theme — the look is switchable, see <a href="#themes">Themes</a>.</sub>

The agent loop, context management, tool execution, and auth all live in the
official vendor binary, which runs as a long-lived subprocess. This program owns
only the terminal UI and the stdin/stdout plumbing — so you build your own
experience without re-implementing an agent, and you ride your **subscription**
because we never set an API key.

## Features

This list describes the claude backend, which is the complete one. The codex
backend shares the UI but not all of it — [Backends](#backends) says exactly
what differs.

- **Rides your subscription** — drives the real vendor CLI as a subprocess and scrubs the API-key variables from its env, so it never silently falls back to API billing. Pro/Max on claude, ChatGPT on codex.
- **Four permission modes** — `plan`, `ask`, `build` (auto-accept edits), `bypass`; cycle with `shift+tab` or `/mode`.
- **Inline approvals** — in `ask` mode every gated tool call raises a `[ENTER] allow · [ESC] deny` bar (served by a hand-rolled in-process MCP permission server); edits show the diff before you decide.
- **Answers the agent's questions** — when claude asks (its `AskUserQuestion` tool), the options pop up as a picker to choose from — always presented (never auto-approved, even in `build`/`bypass`), so a question actually waits for your answer instead of erroring out.
- **Visual diff cards** — `Edit` / `Write` / `MultiEdit` render as line-numbered red/green diffs instead of raw JSON, unified or side-by-side **split** (`/diff` or `/settings`).
- **Markdown replies** — the agent's output is rendered with Glamour and reflows on resize.
- **Clickable links** — `http(s)` URLs in the transcript are wrapped as OSC 8 terminal hyperlinks (Cmd/Ctrl-click, or a plain click with `/mouse` off).
- **Extended thinking** — the model's reasoning renders dim above its reply; a hook that blocks or fails surfaces too (routine ones stay quiet).
- **Session resume** — `ctrl+r` (or `/sessions`) fuzzy-filters your session history for the running backend and re-execs into the one you pick. Rows are two lines: the name on top, the id, repo, model and age beneath. `/title <name>` names the live session so the picker shows that instead of your first prompt.
- **Command palette** — `ctrl+t` (or `/commands`) browses every command — our in-process ones plus claude's built-ins, **skills**, and **plugin** commands (from the init handshake) — and runs or forwards the one you pick; `/agents` lists subagents. Any `/command` we don't own is forwarded to claude, so custom & plugin commands work.
- **11 themes + header animations** — `/theme` and `/settings`, with live preview, persisted across launches (see [Themes](#themes)).
- **Live status bar** — permission mode, session id, git branch, a context-pressure gauge that auto-grows 200K → 2M, output tokens, and running cost.
- **Info sidebar** — `ctrl+g` / `/sidebar` toggles an at-a-glance BBS info rail; `/sidebar left|right` (or `/settings`) sets the side it docks to (default right).
- **Bring your own tools** — point `-mcp` at a `.mcp.json` to wire extra MCP tools alongside the built-in approvals server.
- **Multi-line input** — Enter sends; insert a line break with `Alt+Enter`, `Ctrl+J`, or a trailing `\`. The prompt grows with your draft — line breaks *and* soft-wrap in narrow windows — up to 8 rows, then scrolls.
- **Jump back through your prompts** — `Shift+↑` / `Shift+↓` scroll the transcript one *turn* at a time, parking each of your past prompts at the top of the view; stepping past the newest one drops you back at the live bottom.
- **Prompt history & steering** — `↑` / `↓` recalls past prompts (use `Ctrl+↑/↓` while composing a multi-line draft, where `↑/↓` move between lines); type while the agent is busy and the message is injected into the running turn, so you can course-correct mid-flight instead of waiting for it to finish (`Esc` interrupts the turn to undo a mis-sent steer).

## Why this architecture (vs forking Crush/OpenCode)

Those are native API-client agents: to use Max they route a subscription OAuth
token through the API, the pattern Anthropic restricted in early 2026. Here the
engine *is* the vendor's own CLI — Claude Code, or codex — so subscription use
stays inside its intended path, and the same argument holds for both. We borrow
their **TUI craft** (all MIT-licensed) — markdown rendering, message cards,
plan/build modes — not their engine.

## Run it

```bash
claude login            # one-time, with your Pro/Max credentials only
go mod download         # fetch deps (go.sum is checked in)
go run .                # AUTO (build) by default; -mode ask | plan | bypass to switch
go run . -backend codex # or drive codex instead (needs `codex login`)
go run . -- "fix the failing test"   # start with a first prompt
```

Preflight: run `claude` once interactively and confirm `/status` shows the
subscription route (not API credits) before relying on this. On codex, run
`codex exec` once — `codex login status` reports stored state and claims success
even when the token has expired, so it is not a check.

## Build & install

`make` wraps the `go` commands (needs Go 1.22+):

```bash
make build      # compile ./cathode
make run        # build, then launch in ask mode
make test       # go test ./...
make tidy       # go mod tidy (refresh go.sum after dep changes)
make install    # build + copy to ~/.local/bin  (override: make install PREFIX=/usr/local/bin)
make uninstall  # remove the installed binary
make reinstall  # clean + install
make watch      # rebuild + reinstall on every *.go save (needs entr)
make clean      # remove ./cathode
```

`install` creates `$PREFIX` if needed and warns when it isn't on your `PATH`.

## Flags

| flag     | default | meaning                                                                   |
|----------|---------|---------------------------------------------------------------------------|
| `-backend`| `claude`| agent CLI to drive: `claude` or `codex`                                  |
| `-mode`  | `build` | `ask` (gated, shows approval pane) | `plan` (read-only) | `build` (auto-accept edits) | `bypass` |
| `-mcp`   | `""`    | path to a `.mcp.json` that wires your internal tools                      |
| `-model` | `""`    | pin a model (e.g. `sonnet`); empty uses the account default               |
| `-spinner`| `bar`  | working throbber: `bar` | `shade` | `block` | `arrow` | `scan`           |
| `-resume`| `""`    | session id to resume (set automatically when picking via `ctrl+r`)        |
| `-ctx`   | `200k`  | context-gauge window: `200k` / `500k` / `1m` or a raw count; auto-grows   |

## Backends

Cathode drives `claude` by default. `-backend codex` drives OpenAI's `codex`
CLI instead, over its `app-server` JSON-RPC protocol. Both run on a
subscription: cathode never sets an API key, and strips the variables that
would divert billing to one.

Codex needs `codex login` completed, the same way claude needs `claude login`.

`/backend` switches between them **inside a running session**, with no restart.
The transcript stays on screen. The new agent cannot open the old one's
conversation, so it gets a note instead: the agent you are leaving writes down
the goal, what was decided, what is done and the next step, with no means to
change a file. The new one gets that as its first prompt, says what it
understood, and waits for you.

While the note is written, `esc` switches without it and `ctrl+c` stays where you
are. When there is no note — you did not wait, or the old agent is at its usage
limit — the first and the latest messages on screen go instead.

The codex backend is newer and narrower than the claude one:

- All four modes work. `build` and `bypass` run tools without asking; `ask` and
  `plan` raise the same approval pane claude uses, and your answer becomes the
  decision codex is waiting on.
- File changes render as real diff cards, in both the unified and side-by-side
  styles. Other tool calls render as plain cards rather than the typed ones
  claude gets.
- Either agent can ask you a question, and both use the same picker. A codex
  question that offers no options, or asks for a secret, is left unanswered —
  the picker chooses between options and cannot take typed input.
- `/sysprompt` and `/mcp` are claude-only and are hidden on codex rather than
  offered and inert.
- `/compact` works on both. codex takes no prompt while it runs a `/compact`, so
  what you type stays in the input until it is done.
- `@path` inserts a path but does not inject the file. Only claude expands an
  `@` mention into file contents; codex reads the file itself with a tool.

`CATHODE_CODEX_LIVE=1 go test -run TestCodexLive ./...` exercises the backend
against the real CLI, and `/backend` against both. It spends turns on your
subscriptions, so it is off by default.
| `-debug` | `""`    | tee raw stream-json + MCP traffic to this logfile                         |

## Themes

The look is switchable at runtime — pick from the prompt, preview live as you move the
cursor, and it persists across launches:

- `/theme` — color palette. 12 built in: **BBS** (default neon), Dracula, Nord,
  Solarized Dark, Tokyo Night, Gruvbox, One Dark, Monokai, **Catppuccin Mocha**,
  GitHub Dark, Rosé Pine, **Cinder**. Cinder is graphite ash with one live
  ember — hueless chrome and a single orange accent. It is also the one theme
  that hides the banner and unfills its bars: the status row and the diff
  filename chip drop their solid backgrounds and become dim labels with light
  values, so the only filled surface left is the selection lightbar. Built for
  running inside another TUI that already shows its own context bar.
- `/settings` — the theme picker plus the **header animation** (rainbow sweep,
  single-hue shimmer cyan / amber / magenta, theme-color, pulse, or off) and
  the **banner** toggle (hiding it drops the wordmark and its session divider,
  giving the transcript four more rows). The color theme sets the banner, so
  switching themes turns it off and back on; the animation is yours and no
  theme touches it. An
  **animation FPS** cap (24 / 12 / 6 / 3) — lower means fewer idle redraws / less
  CPU, and setting the header animation to *off* stops idle repainting entirely —
  a **diff style** (unified single-column, or side-by-side *split* that falls
  back to unified on narrow terminals), and the **sidebar position** (right by
  default, or left).
  The animation also auto-pauses after ~45 s with no keypress, scroll, or output,
  so a session left untouched (e.g. overnight) stops repainting the banner and
  wakes on the next interaction.

The screenshots above are rendered in Catppuccin Mocha.

## Files

Small files by responsibility (the project keeps each one scannable).

**Process & protocol**

| file | role |
|------|------|
| `main.go` | flags, mode→permission mapping, wires engine + Bubble Tea program + reader goroutine |
| `backend.go` | the `Engine` seam: the calls the UI makes, and nothing about the wire format |
| `backendpick.go` | picks the backend `-backend` asked for |
| `backendswitch.go` | `/backend`: swaps the running subprocess for the other backend's |
| `handoff.go`, `handoffnote.go` | the wait for the note a switch hands over, and the run that writes it |
| `engine.go` | the long-lived `claude` subprocess: spawn, env-scrub, bidirectional NDJSON stdin/stdout |
| `codex*.go` | the codex backend: JSON-RPC framing, thread and turn lifecycle, event adapter |
| `codexcompact.go` | `/compact` on codex, and the compactions codex starts itself |
| `codexreplay.go` | puts the last messages of a resumed codex thread back on screen |
| `agentname.go` | every user-visible mention of the agent, so a label cannot name the wrong one |
| `events.go` | `Envelope` structs + parser for the stream-json output |
| `control.go` | control-request envelopes on stdin (set permission mode, interrupt) |
| `stream.go` | routes one parsed envelope into the model (`handleEvent`) |
| `debug.go` | the `-debug` raw-traffic logfile sink |

**UI loop (Bubble Tea)**

| file | role |
|------|------|
| `model.go` | the model struct, transcript entry kinds, `Init` |
| `update.go` | the `Update` dispatcher + lazy animation-tick arming |
| `view.go` | `View` + `renderBackground` (chrome + transcript + prompt + status) |
| `keys.go` | keyboard dispatch |
| `scroll.go` | the transcript viewport + scroll / auto-follow |
| `render.go` | `rebuild` / `renderEntry` — entries → viewport (per-entry render cache) |
| `linkify.go` | wraps URLs in OSC 8 hyperlinks so they're clickable |
| `promptwrap.go` | soft-wrap row counting so the prompt grows to fit its draft |
| `diff.go` | edit-tool detection + the unified line-numbered red/green diff card |
| `diff_split.go` | the side-by-side (split) diff card + the diff-style setting |
| `tools.go` | typed tool-call / tool-result cards |
| `transcript.go` | rehydrate prior turns from claude's session JSONL on resume |

**Chrome & theme**

| file | role |
|------|------|
| `chrome.go` | banner, scrollbar, spinner frames |
| `status.go` | the DOS-style status bar + context gauge + git branch |
| `sidebar.go` | the BBS info rail |
| `theme.go` | palettes, styles, `applyTheme`, the theme list |
| `rainbow.go` | header-wordmark animation (shimmer / rainbow + the fps tick) |
| `text.go` | leet / studly / flavor chrome-text helpers |
| `splash.go` | the boot/login splash screen |
| `logos.go` | figlet wordmark variants for the splash |

**Modals & input**

| file | role |
|------|------|
| `picker.go` | the fuzzy filter-and-pick modal (sessions / commands / theme / fps) + scrollbar |
| `overlay.go` | ANSI-aware splice that floats a modal over the transcript |
| `commands.go` | the slash-command table + help modal |
| `settings.go` | persisted settings (header / theme / fps / diff / sidebar) + their pickers |
| `approvals.go` | the in-process MCP permission server (`--permission-prompt-tool`) |
| `question.go` | intercepts claude's `AskUserQuestion` and answers it via a picker |

**State & persistence**

| file | role |
|------|------|
| `state.go` | `$XDG_STATE_HOME/cathode` resolution + legacy-dir migration |
| `sessions.go` | the resume index (recently-touched sessions) |
| `claude_sessions.go` | discovers claude's own session JSONLs for the resume picker |
| `history.go` | the prompt-history store |
| `models.go` | `/model` picker rows from the initialize handshake |

Unit tests live in `*_test.go` files (e.g. `approvals_test.go`, `render_test.go`, `animation_test.go`); the SVG marketing assets and the per-theme shots in `assets/themes/` are regenerated by the opt-in `asset_gen_test.go` (`CATHODE_GENASSETS=1 go test -run TestGenerate...`; see [Themes](#themes)).

## The BBS look (and reskinning)

The look is elite-ANSI-scene BBS: base-16 neon on black, CP437 double borders,
`░▒▓█` gradient flourishes, a block-letter wordmark, scene dividers
(`··──┼[ TAG ]┼──··`), `▪`/`°` ornaments, l33t numerals, and StUdLy caps. A boot
splash (`splash.go`) opens with the wordmark, a faux modem handshake, and a
`press [ENTER] to logon` prompt (dismissed by the first keypress).

Discipline: the leet/studly/ornament treatment runs on *chrome only* — banner,
dividers, status, labels, splash. The agent's replies and the diff code stay
plain and readable. The `leet`, `studly`, `flavor`, and `sceneDivider` helpers
live in `text.go`; reskin by adding or editing a palette row (ten colors) in
`theme.go` — that's how all 12 built-in themes are defined (see
[Themes](#themes)). The wordmark is the `appName` constant. A theme also states
whether it shows the banner: `cinder` is the one that hides it, dropping the
wordmark and its session divider for four more transcript rows. It states one
more thing — whether its bars are filled (`barfill.go`). A flat theme paints no
background of its own; the context gauge and the busy spinner keep their color,
because the fill was never what carried it.

The splash shows one of several wide block logos at random each launch
(`logoVariants` in `logos.go`), generated offline with figlet. Add or swap a
variant by running `figlet -f <font> -w 200 "cath0d3" | tr '\140' "'"` (any
font — `colossal`, `epic`, `poison`, `cosmic`, or `toilet -f pagga` for
shade-block CP437) and pasting the output as a new entry; narrow terminals fall
back to the compact `logoCompact`. While the agent works, an animated throbber runs in the
status bar; choose its frames with `-spinner` (the `shade` pulse `░▒▓█` and the
`scan` knight-rider are the most period-correct).

## Done vs next

Done: markdown rendering (Glamour), bordered message cards, plan/build/ask
modes, MCP tool-wiring hook, visual diff cards for `Edit`/`Write`/`MultiEdit`
(unified and side-by-side split), the inline permission/approval pane (in `ask`
mode each gated tool routes through our in-process MCP server and raises an
`[ENTER] allow / [ESC] deny` bar, diffs shown first), the agent's questions
answered via a picker, multi-line input, session resume, 11 themes, extended
thinking, clickable links, slash-command forwarding (skills & plugins), and the
merged command palette.

Next / deferred: (a) token-by-token streaming via `--include-partial-messages` (trades
off against markdown); (b) syntax-token highlighting inside the diff — chroma is
already in the tree via glamour, so per-line token coloring on top of the red/
green background is a natural follow-on; (c) multi-select and free-text "Other"
answers for the agent's questions (single-select works today).

## Known sharp edges

- The stdin envelope (`outUser` in engine.go) is the under-documented half of
  the protocol; its shape matches the Agent SDK streaming-input format.
- `ANTHROPIC_API_KEY` / `ANTHROPIC_AUTH_TOKEN` are stripped from the subprocess
  env on purpose — either present would silently bill the API.
- On codex, `OPENAI_API_KEY` and `OPENAI_BASE_URL` are stripped for symmetry.
  The key is belt-and-braces there: codex reads its credential from
  `~/.codex/auth.json` and an environment key does not divert billing, verified
  by probe. `OPENAI_BASE_URL` is the one that matters, because it decides which
  host the conversation is sent to.
- `CLAUDE_CODE_CHILD_SESSION` is stripped too. It is set inside a running Claude
  Code session and marks children as subsessions, which turns transcript saving
  off — so cathode started from inside one would leave `ctrl+r` empty and
  `--resume` with nothing to reload.
- `approvals.go` hand-rolls a minimal Streamable-HTTP MCP server. It answers a
  POST as either plain JSON or an SSE `message` event, chosen from the client's
  Accept header — so it covers a client that insists on `text/event-stream`
  (which Claude's does advertise). Both paths are unit-tested; the one thing not
  exercised here is the real `claude` client itself. If it needs more of the spec
  (a GET SSE channel, `Mcp-Session-Id` round-tripping), `handle` is the spot. The
  permission tool's input (`tool_name` + `input`) and result
  (`{"behavior":"allow"|"deny", ...}`) match the documented contract.
- The approval flow only fires for tools that no static allow/deny rule already
  settled, so don't `--allowedTools` the edit tools if you want to approve them.

## License

Apache License 2.0. See [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE).

Copyright 2026 Triple Down AB.
