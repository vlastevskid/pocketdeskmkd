# pocketdeskmkd

Use **Claude Code on your Linux laptop from your phone, from anywhere**, by chatting with your own private Telegram bot.

The laptop stays at home. You send a message to the bot on mobile data, and it is typed into Claude Code running on the laptop. You get back what Claude does (commands it runs, files it edits) and its answers. When Claude needs a decision, you get its choices as buttons.

- **Nothing to install on the phone.** Telegram is the interface.
- **Works behind CGNAT and firewalls.** The laptop only connects *out* to Telegram. No open port, tunnel, VPN, domain or server.
- **One Go binary.** No Docker, tmux or database.
- **Phone ⇄ desk.** Start on the phone, continue at the desk with `claude --continue`, and back.

"mkd" = made in Macedonia 🇲🇰

## How it works

```
 Home (laptop)                                      Anywhere (phone)
┌─────────────────────────────────────────┐        ┌─────────────────┐
│ pocketdeskmkd                           │        │ Telegram        │
│  ├─ Telegram bot (long polling) ────────┼─HTTPS─►│  your bot chat  │
│  │                         out only     │        │  prompts        │
│  ├─ PTY per project ⇄ claude            │        │  activity log   │
│  └─ hook.sock ◄── Claude Code hooks     │        │  answers        │
│                                         │        │  key buttons    │
│  ~/.claude/projects/  (saved chats)     │        └─────────────────┘
└─────────────────────────────────────────┘
```

1. The bot keeps asking Telegram for new messages (long polling), so the laptop never has to accept a connection.
2. Each project gets a real `claude` process in its own pseudo-terminal (PTY). Your message is pasted into it as if you typed it.
3. A virtual screen in Go (a terminal emulator) follows what is on Claude's screen, so the app knows when Claude is busy or asking a question.
4. Claude Code hooks tell the app when Claude runs a tool, finishes, or needs you. The answer is read from Claude's saved conversation file.

More detail: [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md) · [docs/SECURITY.md](docs/SECURITY.md) · [docs/how-it-works.html](docs/how-it-works.html)

## Requirements

- Linux desktop (built and used on Ubuntu) with `zenity`, `notify-send`, `systemd-inhibit` and `gio` (Ubuntu has them all)
- [Claude Code](https://claude.com/claude-code) installed and logged in
- Go 1.27+
- A Telegram account

## Setup

1. **Create a bot.** In Telegram, open **@BotFather**, send `/newbot` and copy the token. Then send `/setjoingroups` and choose **Disable**.
2. **Write the config** at `~/.config/pocketdeskmkd/config.json`:
   ```json
   {
     "bot_token": "123456:ABC…",
     "projects_dir": "/home/you/projects"
   }
   ```
   `projects_dir` is the folder whose subfolders show up as projects. The app sets the file to mode `0600`.
3. **Install:**
   ```sh
   make install
   ```
   This puts the binary in `~/.local/bin/` and an app icon in the app menu and on the Desktop.
4. **Link your account.** Click the icon, then send `/start` to your bot from your phone. A dialog on the laptop asks **"Allow <name> (@username, id …)?"**. Click **Allow**. From then on the bot answers only you.

## Usage

**Click the icon** to start: you get "🟢 Online" in Telegram. **Click it again** to stop: "🔴 Offline". The laptop stays awake while the app runs. Messages sent while it was off are dropped, never run late.

| In Telegram | Does |
|---|---|
| `/projects` | list projects with status (● working · ○ waiting · – closed), then **Continue last conversation** or **New conversation** |
| any text | typed into Claude as one prompt (queued if Claude is busy) |
| `/compact`, `/clear`, `/model`, … | any other `/` command goes straight to Claude |
| `/screen` | a text snapshot of Claude's screen |
| `/keys` | buttons: Enter, Esc, Ctrl+C, 1, 2, 3, ↑, ↓, Shift+Tab |
| `/stop` | close Claude in the active project and get the command to continue at the desk |

While Claude works, one message keeps growing with each command it runs and each file it writes, with a short code preview. When it finishes, you get the answer. Very long answers come as a `.md` file.

**Phone → desk:** `/stop`, then run the command the bot sends (`cd <project> && claude --continue`).
**Desk → phone:** exit Claude at the desk, then in Telegram pick the project and **Continue last conversation**.

## Security

Your Telegram account can make Claude run commands on your laptop. **Treat it like a shell on your PC.**

- Only the linked Telegram user id is obeyed. Everyone else, groups and old messages are ignored.
- Turn on Telegram **Two-Step Verification**.
- The app runs as you, never as root, and opens no port. It can only start `claude` in subfolders of `projects_dir`, paste text and press a fixed set of keys. It never runs a shell command itself.
- Bot chats are **not end-to-end encrypted**. Telegram can read them, so don't paste secrets.

Full rules: [docs/SECURITY.md](docs/SECURITY.md).

## Development

```sh
make build   # ./pocketdeskmkd
make test    # go vet + go test
```

| File | Job |
|---|---|
| `main.go` | start, stop on second click, `hook` subcommand |
| `telegram.go` | polling, owner check, commands, buttons, send queue |
| `session.go` | projects, continue / new, already-open check, stop |
| `terminal.go` | PTY + virtual screen, typing, keys, snapshots |
| `hooks.go` | `hook.sock` receiver |
| `answer.go` | reading answers from Claude's transcript |
| `config.go` | `config.json` |
