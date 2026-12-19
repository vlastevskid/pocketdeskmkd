# v1 build plan

> Part of [PROJECT.md](../PROJECT.md). Last updated: 2026-12-18

## 0. Setup
- [x] Install Go; `git init` (private)
- [ ] Bot from @BotFather (`/setjoingroups` → Disable); Telegram Two-Step Verification on
- [ ] `config.json` with token + projects folder

## 1. Spike (throwaway)
- [x] `claude` in a PTY: paste a prompt, Enter submits; virtual screen correct at 80×40
- [x] Hooks (`SessionStart`, `Notification`, `Stop`) reach `hook.sock` with `PD_SESSION`
- [x] Answer read from `transcript_path`
- [ ] Message from the phone on mobile data arrives within ~2 s
- [x] `/exit` then `claude --continue` restores the conversation
- [x] `systemd-inhibit` keeps the laptop awake with the lid closed (checked 2026-12-19)

## 2. App
- [x] Start / second click stops (`app.pid`, zenity, SIGTERM); "Online" / "Offline"
- [x] Linking: first `/start` → Allow dialog → `owner_id`
- [x] Owner check on every update; unknown-user notification
- [x] Send queue (rate limit, 429, splitting)

## 3. Claude
- [x] `/projects` → Continue last / New; already-open check
- [x] PTY + virtual screen + reader; typing; key buttons
- [x] Live screen message
- [x] `Stop` → answer; `Notification` → snapshot + buttons
- [x] `/screen`, `/keys`, `/stop`; stopping the app ends sessions

## 4. Done
- [x] `Makefile` + `.desktop` file
- [ ] Use it for a week
- [x] Quick check against docs/SECURITY.md

## 5. Easy setup
- [x] `install.sh`: one `curl … | bash` → tools, code, Go, Claude Code, build, icons, start
- [x] First start: token + projects folder in windows (token checked with Telegram)
- [x] Top-bar icon: status, open bot, Settings, Stop
- [x] Settings: change token / projects folder (restart), unlink
- [ ] Install on a second PC with the one-liner

## 6. Folders and /clear
- [x] Folder browsing: listing, subfolders, Up, Continue (if saved) / New
- [x] Folder tap and `/clear` delete the chat (48 h limit)
- [x] `/` menu in Telegram (setMyCommands)
- [ ] Try on the phone

## 7. Photos and files
- [x] Photo / file → uploads folder → path typed into Claude (`--add-dir`); albums = one prompt
- [x] Claude reads an attached image (checked with `claude -p`)
- [ ] Try from the phone
