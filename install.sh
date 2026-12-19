#!/usr/bin/env bash
# pocketdeskmkd installer (Linux). Run:
#   curl -fsSL https://raw.githubusercontent.com/vlastevskid/pocketdeskmkd/main/install.sh | bash
# Again later to update. It gets the code, builds it, adds the app icon and starts the app,
# which then asks for your bot token in a window.
set -euo pipefail

REPO="https://github.com/vlastevskid/pocketdeskmkd.git"
SRC="$HOME/.local/src/pocketdeskmkd"
BIN="$HOME/.local/bin/pocketdeskmkd"

say() { printf '\033[1;32m==>\033[0m %s\n' "$*"; }
die() { printf '\033[1;31merror:\033[0m %s\n' "$*" >&2; exit 1; }

[ "$(uname -s)" = Linux ] || die "pocketdeskmkd runs on Linux only."
[ "$(id -u)" -ne 0 ] || die "Run this as your normal user, not root (no sudo in front)."

# 1. System tools
missing=()
for t in git:git curl:curl tar:tar make:make zenity:zenity notify-send:libnotify-bin xdg-open:xdg-utils; do
	command -v "${t%%:*}" >/dev/null || missing+=("${t#*:}")
done
command -v systemd-inhibit >/dev/null || die "systemd-inhibit is missing (pocketdeskmkd needs systemd)."
if [ ${#missing[@]} -gt 0 ]; then
	command -v apt-get >/dev/null || die "Please install: ${missing[*]}"
	say "Installing ${missing[*]} (asks for your password)"
	sudo apt-get update -qq && sudo apt-get install -y -qq "${missing[@]}"
fi

# 2. Code
if [ -d "$SRC/.git" ]; then
	say "Updating the code in $SRC"
	git -C "$SRC" pull -q --ff-only
else
	say "Downloading the code to $SRC"
	mkdir -p "$(dirname "$SRC")"
	git clone -q --depth 1 "$REPO" "$SRC"
fi

# 3. Go (only to build; goes to ~/.local/go if the system has none or an old one)
need=$(sed -n 's/^go //p' "$SRC/go.mod")
have_ok() { # $1 = go binary
	local v
	v=$("$1" env GOVERSION 2>/dev/null) || return 1
	v=${v#go}
	[ "$(printf '%s\n%s\n' "$need" "$v" | sort -V | head -1)" = "$need" ]
}
GO=""
for g in "$(command -v go || true)" "$HOME/.local/go/bin/go"; do
	if [ -n "$g" ] && [ -x "$g" ] && have_ok "$g"; then GO=$g; break; fi
done
if [ -z "$GO" ]; then
	case "$(uname -m)" in
		x86_64) arch=amd64 ;; aarch64|arm64) arch=arm64 ;; *) die "Unsupported CPU: $(uname -m)" ;;
	esac
	ver=$(curl -fsSL 'https://go.dev/VERSION?m=text' | head -1)
	say "Installing Go ($ver) to ~/.local/go"
	tmp=$(mktemp -d)
	curl -fsSL "https://go.dev/dl/$ver.linux-$arch.tar.gz" | tar -C "$tmp" -xz
	rm -rf "$HOME/.local/go"
	mkdir -p "$HOME/.local"
	mv "$tmp/go" "$HOME/.local/go"
	rmdir "$tmp"
	GO="$HOME/.local/go/bin/go"
fi

# 4. Claude Code
export PATH="$HOME/.local/bin:$PATH"
installed_claude=0
if ! command -v claude >/dev/null; then
	say "Installing Claude Code (official installer)"
	curl -fsSL https://claude.ai/install.sh | bash
	installed_claude=1
fi

# 5. Build and install the app + icons
say "Building pocketdeskmkd"
GOTOOLCHAIN=local make -s -C "$SRC" install GO="$GO"

# 6. Start it (it asks for the bot token on the first start)
if pgrep -u "$(id -u)" -x pocketdeskmkd >/dev/null; then
	say "pocketdeskmkd is already running: stop it (top-bar icon → Stop) and start it again to use the new version."
elif [ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]; then
	say "Starting pocketdeskmkd"
	setsid -f systemd-inhibit --what=sleep:idle:handle-lid-switch --who=pocketdeskmkd \
		--why="Claude from phone" "$BIN" </dev/null >/dev/null 2>&1
fi

echo
say "Done."
if [ "$installed_claude" = 1 ]; then
	echo "    Claude Code was just installed: open a terminal, run 'claude' once and log in."
fi
echo "    Start: the pocketdeskmkd icon (Desktop or app menu). Stop: the orange >_ icon in the top bar → Stop."
