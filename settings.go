package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// settings is the top-bar Settings… window: shows the current settings and
// changes one. A new token or folder restarts the app.
func (a *App) settings() {
	if !a.settingsMu.TryLock() {
		return // already open
	}
	defer a.settingsMu.Unlock()
	for {
		a.mu.Lock()
		dir := a.cfg.ProjectsDir
		a.mu.Unlock()
		bot := "(unknown)"
		if a.botName != "" {
			bot = "@" + a.botName
		}
		acct := "Not linked: send /start to the bot"
		if id := a.owner.Load(); id != 0 {
			acct = fmt.Sprintf("Linked (Telegram id %d)", id)
		}
		out, err := exec.Command("zenity", "--list", "--title=pocketdeskmkd settings",
			"--width=640", "--height=320", "--hide-header",
			"--text=Pick a setting, then click Change.",
			"--ok-label=Change…", "--cancel-label=Close",
			"--column=Setting", "--column=Now",
			"Bot token", bot,
			"Projects folder", dir,
			"Telegram account", acct,
			"Settings file", a.cfgPath,
		).Output()
		if err != nil {
			return // Close
		}
		switch strings.TrimSpace(string(out)) {
		case "Bot token":
			token, name, err := askToken()
			if err != nil {
				continue
			}
			if !a.saveAndRestart(func(c *Config) { c.BotToken = token },
				"New bot: @"+name+".\n\nOn your phone, send /start to @"+name+" once so it can message you.") {
				continue
			}
			return
		case "Projects folder":
			newDir, err := askFolder(dir)
			if err != nil || newDir == dir {
				continue
			}
			if !a.saveAndRestart(func(c *Config) { c.ProjectsDir = newDir }, "") {
				continue
			}
			return
		case "Telegram account":
			if a.owner.Load() == 0 {
				info("Not linked yet. On your phone, send /start to your bot, then click Allow here.")
				continue
			}
			if !ask("Unlink your Telegram account?\n\nThe bot stops answering it. To link again (also from a new phone), send /start to the bot and click Allow here.", "Unlink") {
				continue
			}
			a.mu.Lock()
			a.cfg.OwnerID = 0
			err := saveConfig(a.cfgPath, a.cfg)
			a.mu.Unlock()
			if err != nil {
				showError("Could not save: " + err.Error())
				continue
			}
			a.owner.Store(0)
			log.Printf("settings: unlinked")
			a.tray.SetStatus("Not linked: send /start to @" + a.botName)
		case "Settings file":
			exec.Command("xdg-open", filepath.Dir(a.cfgPath)).Start()
		}
	}
}

// saveAndRestart changes config.json and restarts the app to use it. Returns
// false if nothing happened (the user said no).
func (a *App) saveAndRestart(change func(*Config), note string) bool {
	a.mu.Lock()
	n := len(a.sessions)
	a.mu.Unlock()
	msg := "pocketdeskmkd restarts to use the new setting."
	if n > 0 {
		msg += fmt.Sprintf("\n\n%d open Claude session(s) will end. Conversations stay saved; continue them with /projects.", n)
	}
	if note != "" {
		msg += "\n\n" + note
	}
	if !ask(msg, "Save and restart") {
		return false
	}
	a.mu.Lock()
	c := *a.cfg
	change(&c)
	err := saveConfig(a.cfgPath, &c)
	a.mu.Unlock()
	if err != nil {
		showError("Could not save: " + err.Error())
		return false
	}
	log.Printf("settings: saved, restarting")
	restartRequested.Store(true)
	syscall.Kill(os.Getpid(), syscall.SIGTERM)
	return true
}

func ask(text, ok string) bool {
	return exec.Command("zenity", "--question", "--no-markup", "--title=pocketdeskmkd",
		"--width=420", "--ok-label="+ok, "--cancel-label=Cancel", "--text", text).Run() == nil
}

func info(text string) {
	exec.Command("zenity", "--info", "--no-markup", "--title=pocketdeskmkd", "--width=420", "--text", text).Run()
}
