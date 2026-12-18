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
- [ ] `systemd-inhibit` keeps the laptop awake with the lid closed

## 2. App
- [ ] Start / second click stops (`app.pid`, zenity, SIGTERM); "Online" / "Offline"
- [ ] Linking: first `/start` → Allow dialog → `owner_id`
- [ ] Owner check on every update; unknown-user notification
- [ ] Send queue (rate limit, 429, splitting)

## 3. Claude
- [ ] `/projects` → Continue last / New; already-open check
- [ ] PTY + virtual screen + reader; typing; key buttons
- [ ] Live screen message
- [ ] `Stop` → answer; `Notification` → snapshot + buttons
- [ ] `/screen`, `/keys`, `/stop`; stopping the app ends sessions

## 4. Done
- [ ] `Makefile` + `.desktop` file; use it for a week
- [ ] Quick check against docs/SECURITY.md
