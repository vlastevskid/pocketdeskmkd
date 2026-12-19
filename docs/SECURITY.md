# Security rules

> Part of [PROJECT.md](../PROJECT.md). Last updated: 2026-12-18

My Telegram account can run Claude, and Claude can run commands, on my laptop. **Treat my Telegram account like a shell on the PC.**

## Who can use the bot
- Only `owner_id` (my Telegram user id, set by my **Allow** click on the laptop). Telegram stamps the sender's id on every message; it can't be faked.
- Everything else is ignored without a reply: other users, groups, messages older than the app's start. Unknown users → desktop notification (at most once per minute each).
- Strangers who find the bot get nothing. If one sends `/start` before I link, the Allow dialog shows their name and id: Deny.
- BotFather `/setjoingroups` → Disable.

## My Telegram account
- Whoever controls it controls Claude: Telegram **Two-Step Verification** on; check **Active sessions** now and then.
- Phone lost: stop the app (click the icon), set `"owner_id": 0` in `config.json`, link again with the new phone.

## Bot token
- In `config.json`, mode 0600. Never logged.
- A leaked token lets someone read what I send the bot and post as the bot, not command it as me. Fix: BotFather `/revoke` → new token in `config.json`.

## Telegram can read the chat
Bot chats aren't end-to-end encrypted. Don't paste secrets; remember answers and screenshots may show code.

## What a message can make the app do
- Start `claude` with fixed arguments (`--settings hooks.json`, `--add-dir <uploads>`, optionally `--continue`) only in folders inside `projects_dir`: no hidden folders, no `..`, and the real path (symlinks resolved) must stay inside it.
- Save photos and files I send in `~/.cache/pocketdeskmkd/uploads` (0700, files 0600, safe names, at most 20 MB, deleted after 7 days) and type their paths into Claude.
- List a folder's names (folders and files) inside `projects_dir`, and delete the bot chat's messages (`/clear`, folder taps).
- Type text into Claude as bracketed paste (paste markers removed), or press one of a fixed set of keys.
- Read the screen and Claude's answers.
- Nothing else: never a command line, never `sh -c`.

## The app
- Runs as me, never root. No network port; `hook.sock` folder is 0700. Outgoing only to `api.telegram.org`.
- Stopping it ends every Claude it started. It never starts by itself.
