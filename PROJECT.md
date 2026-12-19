# My Finest Creation — Claude Code from my phone, through Telegram

> Status: **v1 built** (milestones 1–4). Personal tool, built for my own use; the code is public. User guide: [README.md](README.md).
> Working name: `pocketdeskmkd` ("mkd" = made in Macedonia 🇲🇰).
> Last updated: 2026-12-19
>
> More detail: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) · [docs/SECURITY.md](docs/SECURITY.md) · [docs/TASKS.md](docs/TASKS.md) · [docs/how-it-works.html](docs/how-it-works.html)

---

## 1. What it is

**One small Go program** on my Linux laptop that lets me use **Claude Code on the laptop** from my phone, **from anywhere**, by chatting with **my own private Telegram bot**.

- The laptop stays at home, on. I go out and chat with the bot on mobile data.
- Nothing to install on the phone: Telegram is the interface.
- Works behind my provider's CGNAT: the laptop only connects **out** to Telegram.
- The program runs Claude in its own terminal (PTY), types my messages into it, and tells me what it runs and writes.
- Start on the phone, continue at the desk with `claude --continue`, and back.

---

## 2. Rules

1. Claude Code only. Only my Telegram account.
2. One Go binary. No Docker, tmux, database or web page. One-line `install.sh`; a top-bar icon to stop it.
3. Claude runs as a child of the app in a PTY, as me, with my tools and Claude login.
4. Telegram long polling only: outgoing connections, no open port.
5. **Click the app icon = start. Top-bar icon → Stop (or click the app icon again) = stop.** No autostart.
6. Stopping the app ends its Claude sessions; conversations stay saved.
7. A conversation is open either in the app or at the desk, never both (the app checks).
8. The laptop stays awake while the app runs.
9. Linux (my Ubuntu laptop). Security: [docs/SECURITY.md](docs/SECURITY.md).

---

## 3. How it works

```
 Home (behind CGNAT)                                           Anywhere
┌──────────────────────────────────────────────┐            ┌──────────────────┐
│ Ubuntu laptop                                │            │ Phone            │
│                                              │            │  Telegram app    │
│  pocketdeskmkd (runs as me, kept awake)      │            │   my bot chat    │
│   ├─ Telegram bot (long polling) ────────────┼── HTTPS ─► │   prompts        │
│   │                              out only    │  Telegram  │   activity log   │
│   ├─ PTY per project ⇄ claude (live)         │            │   answers        │
│   └─ hook.sock ◄── Claude hooks              │            │   key buttons    │
│                                              │            └──────────────────┘
│  ~/.claude/projects/… (saved conversations)  │
└──────────────────────────────────────────────┘
```
- **Out of the home network:** the bot keeps asking Telegram for new messages (outgoing only).
- **Typing:** my message is written into Claude's terminal as if I typed it.
- **Watching:** Claude's output arrives live; a virtual screen in Go knows what's on it.
- **Done / needs me:** Claude's hooks tell the app; the answer is read from Claude's saved conversation.
- **Privacy:** Telegram can read the bot chat (not end-to-end encrypted).

---

## 4. Flows

### 4.1 Setup (once)
1. `curl -fsSL https://raw.githubusercontent.com/vlastevskid/pocketdeskmkd/main/install.sh | bash` → tools, code, Go, Claude Code if missing, build, icons, starts the app.
2. First start: window asks for the bot token (from **@BotFather** `/newbot`; checked with `getMe`), then a folder picker for the projects folder → `config.json` (0600).
3. Send `/start` to the bot from my phone → laptop dialog **"Allow <name> (@username, id 123456789)?"** → **Allow**. My id is saved in `config.json`; the bot obeys only me from now on.

### 4.2 Every day
- **Click the icon** → notification, Telegram message **"🟢 Online"**, orange **>_** icon in the top bar. Leave the laptop on, plugged in, go out.
- **Top-bar icon → Stop pocketdeskmkd** (or click the app icon again → "Stop pocketdeskmkd?" → Yes) → **"🔴 Offline"**, and the chat above it is cleared.
- Messages sent while it was off are dropped when it starts (never run late).
- **Top-bar icon → Settings…** → shows bot, projects folder, linked account → change token / folder (app restarts itself) or unlink (new phone).
- Telegram rejects the token (revoked) → error, then the token window right away.

### 4.3 Using Claude
1. `/projects` → project folder buttons with status (● working · ○ waiting · – closed).
2. Tap a folder → the folder view is sent, then **everything above it is cleared**: what's in the folder (📁 folders, 📄 files, git branch), its subfolders as buttons (go deeper), **[⬆️ Up]**, and **[▶️ Continue last conversation]** (only if Claude has one for that folder) **[✨ New conversation]**. Any folder inside projects_dir can be a project. Claude already open there → it becomes active; buttons **[✨ New conversation]** (types `/clear` into it) **[⏹ Close Claude]**.
3. Send a message → typed into Claude as one prompt. A photo or file → saved in `~/.cache/pocketdeskmkd/uploads` (0700, kept 7 days) and typed in as `caption + Attached: <path>`; an album = one prompt; Claude starts with `--add-dir` for that folder. While Claude works, it queues it (like typing at the desk).
4. While Claude works: "typing…" in the chat, and an activity log: one message that grows with each command Claude runs (also in background) and each file it writes or edits, with a short code preview. The terminal itself is not sent.
5. Done: the answer as message(s); very long ones as a `.md` file.
6. Claude needs me: what it wants to do + the numbered choices from its screen (the whole screen only if there are none) + buttons **[1] [2] [3] [↑] [↓] [Esc] [Enter]**.
7. Other text starting with `/` (`/compact`, `/model`…) goes straight to Claude. `/clear` is the bot's: it clears the chat.

| Bot command | Does |
|---|---|
| `/projects` | project folders + status; tap to browse |
| `/clear` | delete the chat's messages (under 48 h old, Telegram's limit) |
| `/screen` | snapshot of the active session (only when I ask) |
| `/keys` | buttons: Enter, Esc, Ctrl+C, 1, 2, 3, ↑, ↓, Shift+Tab |
| `/stop` | close Claude in the active project, clear the chat + the command to continue at the desk |

### 4.4 Phone ⇄ desk
- **Phone → desk:** `/stop` → bot replies `cd ~/Desktop/My\ projects/boothpost && claude --continue`.
- **Desk → phone:** exit Claude at the desk → bot: project → **Continue last conversation**.
- Claude already open in that folder at the desk → the bot warns first.

---

## 5. v1 vs later

**v1:** everything above.

**Later, only if I miss it:** pick older conversations from Telegram · Allow/Deny buttons with the exact command · hide secrets in answers · rich formatting.

---

## 6. Tech

| Part | Tech |
|---|---|
| App | Go, one binary |
| Telegram | Bot API long polling, `github.com/go-telegram/bot` |
| Terminal | `github.com/creack/pty` |
| Virtual screen | Go terminal emulator `github.com/hinshun/vt10x` (`charmbracelet/x/vt` drew Claude's window title onto the screen) |
| Done / needs me | Claude Code hooks → `pocketdeskmkd hook` → `hook.sock` |
| Answers | Claude's saved conversation (`transcript_path`) |
| Keep awake | `systemd-inhibit` in the app icon's command |
| Dialogs / notifications | `zenity` / `notify-send` (both come with Ubuntu) |
| Config | `~/.config/pocketdeskmkd/config.json` |

Three Go libraries, three tools Ubuntu already has.

### Repo layout
```
/main.go                 start, stop-on-second-click, `hook` subcommand
/telegram.go             polling, owner check, commands, buttons, send queue
/folders.go              /projects, folder browsing, /clear
/uploads.go              photos and files sent to the bot
/session.go              continue / new, already-open check, stop
/terminal.go             PTY + virtual screen, typing, keys, snapshots
/hooks.go                hook.sock receiver
/answer.go               transcript reader, splitting
/config.go               config.json
/setup.go                first-start windows (token, projects folder)
/tray.go                 top-bar icon (status, open bot, Settings, Stop)
/settings.go             Settings window, restart
/install.sh              one-line installer
/pocketdeskmkd.desktop
/Makefile                build + install
/docs/
```

---

## 7. Open decisions
1. Final name.
2. Terminal size: 80×40 (proposed) or wider.

---

## 8. Decision log

| Date | Decision | Why |
|---|---|---|
| 2026-12-16/17 | No central server, no multi-agent manager, no Remote Control, no plain SSH | I host nothing; Remote Control ties to the Claude account owner; SSH isn't phone-friendly. |
| 2026-12-18 | No Tailscale, domain, ngrok, Cloudflare, Tor, WireGuard, port forwarding | Home line is behind CGNAT; no accounts, servers, router changes or extra apps. |
| 2026-12-18 | **Telegram bot, long polling** | Works behind CGNAT; Telegram is already on the phone. Cost: Telegram can read the chat. |
| 2026-12-18 | **One Go binary, Claude in its own PTY** (no Docker, no tmux) | Simplest; Claude runs as me with all my tools. |
| 2026-12-18 | Stopping ends sessions; handover via `claude --continue` | Simplest; Claude saves conversations. |
| 2026-12-18 | **Only for me:** no installer, releases, tray, web page, database, QR linking | Config file + `make install`; click to start/stop; first `/start` + Allow links my account. |
| 2026-12-18 | No live terminal in the chat: answers + activity log (commands, code) from the `PreToolUse` hook | Less noise on the phone; I see what Claude does, not its screen. |
| 2026-12-19 | **Photos and files to Claude**: saved outside the projects, `--add-dir`, path in the prompt | Screenshots from the phone; nothing lands in a repo; no extra service. |
| 2026-12-19 | **Folder browsing; tapping a folder clears the chat; `/clear` is the bot's** (Claude's `/clear` = **New conversation** in an open folder) | Any folder can be a project; a clean chat per folder. |
| 2026-12-19 | **Public repo; one-line `install.sh`; token asked in a window; top-bar icon with Stop** (`fyne.io/systray`) | Setting up another PC must be one command; stopping shouldn't mean finding the Desktop icon. |
| 2026-12-18 | Spike fixes: vt10x; ignore `idle_prompt`; busy = footer shows `esc to interrupt`; snapshot if no `SessionStart` after 10 s; ↑ ↓ keys; absolute hook path | Found in the spike (see docs/ARCHITECTURE.md §7). |
