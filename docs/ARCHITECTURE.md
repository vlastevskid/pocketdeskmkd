# Architecture

> Part of [PROJECT.md](../PROJECT.md). Last updated: 2026-12-18

## 1. Parts and files

| Part | Job |
|---|---|
| `pocketdeskmkd` (one Go binary, runs as me) | Telegram bot, one PTY + virtual screen per session, hook socket, answer reader |
| Claude Code (one process per open session) | Child of the app in a PTY, in the project folder |
| `~/.claude/projects/` | Claude's saved conversations: answers are read from here; `--continue` reopens them |
| Telegram | Carries messages between my phone and the bot |

| File | Holds |
|---|---|
| `~/.config/pocketdeskmkd/config.json` (0600) | `bot_token`, `projects_dir`, `owner_id` (written on first Allow), optional `cols`/`rows` (80×40) |
| `~/.config/pocketdeskmkd/hooks.json` | hook settings passed to Claude with `--settings` (written by the app) |
| `~/.config/pocketdeskmkd/app.log` | debug log |
| `$XDG_RUNTIME_DIR/pocketdeskmkd/app.pid` | lock + PID of the running app |
| `$XDG_RUNTIME_DIR/pocketdeskmkd/hook.sock` | Claude's hooks → app (folder 0700) |

No network port. Outgoing: `api.telegram.org:443` only.

## 2. Start and stop

The app icon (`~/.local/share/applications/pocketdeskmkd.desktop`) runs:
```
systemd-inhibit --what=sleep:idle:handle-lid-switch --who=pocketdeskmkd --why="Claude from phone" pocketdeskmkd
```
`systemd-inhibit` keeps the laptop awake for as long as the app runs.

**Start:**
1. Try to lock `app.pid` (`flock`).
   - **Locked by a running app** → `zenity --question "Stop pocketdeskmkd?"` → Yes → send `SIGTERM` to that PID → exit.
2. Read `config.json`. Missing, or `bot_token` empty → setup: `zenity --entry` for the token (checked with `getMe`), `zenity --file-selection --directory` for `projects_dir` → write `config.json`.
3. Top-bar icon (`fyne.io/systray`, StatusNotifierItem over D-Bus): status line, **Open @bot in Telegram**, **Settings…** (`zenity --list` of bot / folder / account → change token or folder → save → restart by `exec` of itself, same PID so `systemd-inhibit` holds; or unlink → `owner_id` 0), **Stop** (= `SIGTERM` to itself). Write `hooks.json`, open `hook.sock`.
4. Telegram: `getMe` → `deleteWebhook?drop_pending_updates=true` (drops old messages) → `startTime = now` → "🟢 Online" (to me, if linked) → `notify-send "pocketdeskmkd online"` → long polling.

**Stop** (`SIGTERM` from the top-bar Stop or the second click). Telegram rejects the token → `bot_token` cleared, error shown, restart → setup.
1. "🔴 Offline", then clear the chat above it (in the background, waited for up to 10 s at the end), stop polling.
2. Each session: `Esc` if busy, type `/exit`, wait up to 10 s; then `SIGHUP` to its process group, `SIGKILL` after 5 s.
3. Exit.

## 3. Telegram

- **Long polling:** `getUpdates?timeout=50`. Telegram answers as soon as a message arrives. Network error → retry after 1, 2, 4 … 30 s.
- **Linking (once):** while `owner_id` is empty, a `/start` in a private chat opens
  `zenity --question --no-markup --ok-label=Allow --cancel-label=Deny --text "Allow <name> (@<username>, id <id>)?"`
  (one dialog at a time). Allow → `owner_id` saved → "Linked ✓". Deny → nothing saved.
- **Every update** is ignored unless: `date >= startTime`, private chat, `from.id == owner_id`, `chat.id == from.id`. Same for button taps. Unknown user → `notify-send` (at most once per minute per id).
- **Sending:** one queue, about 1 message per second; on HTTP 429 wait `retry_after`; live edits merged. Over 4096 characters → split; over ~12 000 → `answer.md`.

| Command | Action |
|---|---|
| `/projects` | folders in `projects_dir` + status → buttons |
| folder tap | folder view sent first, then everything above it deleted (so the chat never goes empty). Folder view: listing, subfolder buttons, Up, **[Continue last]** (if `~/.claude/projects/<dir>/*.jsonl` exists) **[New]**; open session → **[New]** = `/clear` typed, **[Close]** |
| `/clear` | send "🧹 Chat cleared" first, then delete every message above it down to the last clear (first time: 3000 back), 100 per `deleteMessages`; a failing batch (too old) → one by one, stop at the first that fails. Deletes go straight to Telegram (not the send queue), so new messages aren't held up; 429 → wait and retry |
| `/screen` | virtual screen as text in `<pre>` |
| `/keys` | buttons: Enter, Esc, Ctrl+C, 1, 2, 3, ↑, ↓, Shift+Tab |
| `/stop` | send "Closing…", clear the chat above it, type `/exit` → reply `cd <project> && claude --continue` |
| photo / file | `getFile` → download to `~/.cache/pocketdeskmkd/uploads/<time>-<n>-<name>` → typed in as `caption\n\nAttached: <path>`; same `media_group_id` within 1.5 s = one prompt |
| anything else | typed into Claude (also `/compact`, `/model`, …) |

## 4. Terminal

```
Telegram message ─► ptmx.Write ─► PTY ─► claude's keyboard
/screen, choices ◄─ virtual screen ◄─ ptmx.Read ◄─ PTY ◄─ claude's screen
```
Writing to the PTY = typing. Reading = what Claude prints; the read blocks until output appears (no polling). Claude is started once per session and stays running.

**Start a session:**
```go
args := []string{"--settings", hooksJSON}
if continueLast { args = append(args, "--continue") }
cmd := exec.Command("claude", args...)
cmd.Dir = projectDir
cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PD_SESSION="+name)
ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 40})
```
- Any folder inside `projects_dir`, named by its relative path (`shop/api`): no hidden parts, no `..`, real path (symlinks resolved) must be inside `projects_dir`.
- Before starting: any of my `claude` processes (from `/proc`) whose working folder is this project and that isn't the app's own → "Claude is already open in boothpost on the PC. Continue anyway?"
- First prompt waits for the `SessionStart` hook. No `SessionStart` after 10 s (e.g. Claude asks "Trust this folder?", which comes before it) → screen snapshot + key buttons.

**Typing:**
| What | Bytes |
|---|---|
| Prompt | `ESC[200~` + text (paste markers removed) + `ESC[201~`, then `\r` |
| Enter / Esc / Ctrl+C / Shift+Tab | `\r` / `\x1b` / `\x03` / `\x1b[Z` |
| ↑ / ↓ | `\x1b[A` / `\x1b[B` |
| 1 / 2 / 3 | `1` / `2` / `3` |

**Virtual screen:** every byte read goes into the terminal emulator (`vt10x`, 80×40 grid; a UTF-8 character split between two reads is kept for the next read). Its replies to terminal queries go back into the PTY. The screen is never sent on its own: `/screen` shows it on request, "needs me" reads the numbered choices from it, and "busy" is read from it.

**While Claude works:** "typing…" (chat action, every 3 s) and an **activity log**: one message, created on the first step, edited as each step arrives (`PreToolUse` hook): `Bash` (its description + command, "in background" if so), `Write` / `Edit` / `MultiEdit` / `NotebookEdit` (path relative to the project + the new code, at most 15 lines / ~700 characters), `Agent` (description). Reading and searching are not shown. Over ~3500 characters → a new message. A plain text answer has no log.

**Busy:** Esc does not fire a hook, so "working" is read from the screen: the bottom lines show `esc to interrupt`. The work ends with `Stop` (log → "✅ Done · 3m 10s"), or when the screen has not been busy for 3 checks in a row (9 s) and no "needs me" is open ("⏹ Stopped"). Also used for `/projects` status and for `Esc` on stop.

**Session ends** (`/exit`, crash) → read error → process reaped → "boothpost closed. Continue at the PC: `claude --continue`".

## 5. Hooks and answers

`hooks.json` runs the app's own binary (absolute path, quoted; PATH may not have `~/.local/bin`) for four events (`PreToolUse` only for `Bash|Write|Edit|MultiEdit|NotebookEdit|Agent|Task`):
```json
{ "type": "command", "command": "'/home/webook/.local/bin/pocketdeskmkd' hook", "timeout": 5 }
```
`pocketdeskmkd hook` reads the hook JSON from stdin, adds `PD_SESSION`, sends it to `hook.sock`, always exits 0 within 2 s (so Claude never waits when the app is off).

| Event | Then |
|---|---|
| `SessionStart` | session ready |
| `PreToolUse` | a step in the activity log |
| `Notification` | "❓ Claude needs your permission" + the step it wants to run + the numbered choices on its screen (whole screen if none) + [1] [2] [3] [↑] [↓] [Esc] [Enter] (buttons expire with the next event). `notification_type: idle_prompt` (sent 60 s after every answer) is ignored. |
| `Stop` | read the answer, send it, activity log → "✅ Done · 3m 10s" |

**Answer:** from `transcript_path` (JSONL), walk back to the last user prompt (a `user` entry with text, not a tool result), collect the assistant's text. If that is empty, use the hook's `last_assistant_message`. Sent as plain text, fenced code blocks in `<pre>`, everything else HTML-escaped.

## 6. Build and install

`Makefile`:
```make
install:
	go build -o ~/.local/bin/pocketdeskmkd .
	install -m 644 pocketdeskmkd.desktop ~/.local/share/applications/
```

## 7. Spike: check first

Results (2026-12-18, Claude Code 2.1.352): 1–5 work. Found: `charmbracelet/x/vt` v0.1.2 prints OSC title text with non-ASCII onto the screen → `vt10x`; `idle_prompt` notification 60 s after each answer; Esc fires no hook; the trust dialog comes before `SessionStart` and needs ↓ + Enter. Fixes are above.

1. Bracketed paste into Claude in a PTY; Enter submits.
2. The Go terminal emulator shows Claude's screen correctly at 80×40.
3. `SessionStart`, `Notification`, `Stop` hooks fire with `--settings`; `PD_SESSION` arrives.
4. The answer reads reliably from `transcript_path` (internal format, may change: keep the reader small).
5. `/exit` then `claude --continue` restores the conversation.
6. `systemd-inhibit` from the app icon keeps the laptop awake with the lid closed.
7. Long polling reconnects after Wi-Fi drops; messages arrive within ~2 s on mobile data.
