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

## Install

On the Linux PC (Ubuntu or similar), open a terminal and run:

```sh
curl -fsSL https://raw.githubusercontent.com/vlastevskid/pocketdeskmkd/main/install.sh | bash
```

That's all. The script:
1. installs missing system tools with `apt` (`git`, `make`, `zenity`, …; asks for your password only if something is missing),
2. downloads the code to `~/.local/src/pocketdeskmkd`,
3. installs Go to `~/.local/go` if you don't have a recent one (it's only used to build),
4. installs [Claude Code](https://claude.com/claude-code) with its official installer if it's missing,
5. builds the app and puts the **pocketdeskmkd** icon on the Desktop and in the app menu,
6. starts it.

On the first start, windows ask you for:
- **Your bot token.** No bot yet? In Telegram, open **@BotFather**, send `/newbot` and follow the steps; it replies with the token. Also send `/setjoingroups` there and choose **Disable**. The app checks the token with Telegram before saving it.
- **Your projects folder.** The bot lets you browse the folders inside it; any of them can be a project.

Then, on your phone, send `/start` to your bot. A window on the PC asks **"Allow <name> (@username, id …)?"**. Click **Allow**. From then on the bot answers only you.

If Claude Code was just installed, run `claude` once in a terminal and log in.

Run the same command again later to update. Settings are saved in `~/.config/pocketdeskmkd/config.json` (only you can read it); change them from the top-bar icon → **Settings…**.

**Two PCs:** give each PC its own bot. Telegram lets only one program at a time read a bot's messages.

## Usage

- **Start:** click the **pocketdeskmkd** icon (Desktop or app menu). You get "🟢 Online" in Telegram, and an orange **>_** icon appears in the top bar.
- **Stop:** top-bar **>_** icon → **Stop pocketdeskmkd**. You get "🔴 Offline", and the chat above it is cleared. (Clicking the Desktop icon again also asks to stop.)
- The top-bar menu also shows the status and **Open @yourbot in Telegram**.
- **Change settings:** top-bar **>_** icon → **Settings…**. It shows your bot, projects folder and linked Telegram account. Pick one and click **Change…** to enter a new bot token, choose another projects folder, or unlink your account (for example, for a new phone). A new token or folder restarts the app; open Claude conversations stay saved.
- The PC stays awake while the app runs. Messages sent while it was off are dropped, never run late.

| In Telegram | Does |
|---|---|
| `/projects` | your project folders as buttons, with status (● working · ○ waiting · – closed) |
| tap a folder | clears the chat, then shows what's in the folder, its subfolders as buttons (to go deeper), **⬆️ Up**, and **▶️ Continue last conversation** (only if there is one) / **✨ New conversation** |
| any text | typed into Claude as one prompt (queued if Claude is busy) |
| a photo or file | saved on the PC and given to Claude with your caption (several photos sent together = one prompt; up to 20 MB) |
| `/clear` | clears the whole chat (Telegram only allows deleting messages under 48 hours old) |
| `/compact`, `/model`, … | any other `/` command goes straight to Claude |
| `/screen` | a text snapshot of Claude's screen |
| `/keys` | buttons: Enter, Esc, Ctrl+C, 1, 2, 3, ↑, ↓, Shift+Tab |
| `/stop` | close Claude in the active project, clear the chat, and get the command to continue at the desk |

If Claude is already open in a folder you tap, your messages go to it, and the buttons are **✨ New conversation** (Claude's own `/clear`) and **⏹ Close Claude**.

While Claude works, one message keeps growing with each command it runs and each file it writes, with a short code preview. When it finishes, you get the answer. Very long answers come as a `.md` file.

**Phone → desk:** `/stop`, then run the command the bot sends (`cd <project> && claude --continue`).
**Desk → phone:** exit Claude at the desk, then in Telegram pick the project and **Continue last conversation**.

## Security

Your Telegram account can make Claude run commands on your laptop. **Treat it like a shell on your PC.**

- Only the linked Telegram user id is obeyed. Everyone else, groups and old messages are ignored.
- Turn on Telegram **Two-Step Verification**.
- The app runs as you, never as root, and opens no port. It can only start `claude` in folders inside `projects_dir` (no hidden folders, nothing outside it, symlinks checked), paste text and press a fixed set of keys. It never runs a shell command itself.
- Photos and files you send are saved in `~/.cache/pocketdeskmkd/uploads` (only you can read it; deleted after 7 days), outside your projects.
- Bot chats are **not end-to-end encrypted**. Telegram can read them, so don't paste secrets.

Full rules: [docs/SECURITY.md](docs/SECURITY.md).

## Development

Needs Go 1.27+ and, to run it, Claude Code plus `zenity`, `notify-send` and `systemd-inhibit`.

```sh
make build     # ./pocketdeskmkd
make test      # go vet + go test
make install   # binary to ~/.local/bin, icon to the app menu and Desktop
```

| File | Job |
|---|---|
| `main.go` | start, stop on second click, `hook` subcommand |
| `telegram.go` | polling, owner check, commands, buttons, send queue |
| `folders.go` | `/projects`, folder browsing, `/clear` |
| `uploads.go` | photos and files sent to the bot |
| `session.go` | continue / new, already-open check, stop |
| `terminal.go` | PTY + virtual screen, typing, keys, snapshots |
| `hooks.go` | `hook.sock` receiver |
| `answer.go` | reading answers from Claude's transcript |
| `config.go` | `config.json` |
| `setup.go` | first-start windows: bot token + projects folder |
| `tray.go` | top-bar icon: status, open bot, Settings, Stop |
| `settings.go` | Settings window: change token / folder, unlink, restart |
| `install.sh` | the one-line installer |
