package main

import (
	_ "embed"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"fyne.io/systray"
)

// Tray is the top-bar icon: status, a link to the bot, and Stop.
type Tray struct {
	mu       sync.Mutex
	status   *systray.MenuItem
	open     *systray.MenuItem
	botName  string
	settings func()
	ready    chan struct{}
}

// startTray shows the icon. Stop sends SIGTERM to this process, the same as
// the second click. Call the returned func on exit to remove the icon.
func startTray() (*Tray, func()) {
	t := &Tray{ready: make(chan struct{})}
	start, end := systray.RunWithExternalLoop(t.onReady, nil)
	start()
	return t, end
}

func (t *Tray) onReady() {
	systray.SetIcon(trayIcon())
	systray.SetTitle("pocketdeskmkd")
	systray.SetTooltip("pocketdeskmkd")
	t.mu.Lock()
	t.status = systray.AddMenuItem("Starting…", "")
	t.status.Disable()
	t.open = systray.AddMenuItem("Open bot in Telegram", "")
	t.open.Hide()
	t.mu.Unlock()
	systray.AddSeparator()
	settings := systray.AddMenuItem("Settings…", "Bot token, projects folder, linked account")
	stop := systray.AddMenuItem("Stop pocketdeskmkd", "Ends its Claude sessions; conversations stay saved")
	close(t.ready)
	go func() {
		for {
			select {
			case <-t.open.ClickedCh:
				t.mu.Lock()
				name := t.botName
				t.mu.Unlock()
				if name != "" {
					exec.Command("xdg-open", "https://t.me/"+name).Start()
				}
			case <-settings.ClickedCh:
				t.mu.Lock()
				f := t.settings
				t.mu.Unlock()
				if f != nil {
					go f()
				}
			case <-stop.ClickedCh:
				stop.Disable()
				t.SetStatus("Stopping…")
				syscall.Kill(os.Getpid(), syscall.SIGTERM)
			}
		}
	}()
}

// SetStatus changes the first (greyed) menu line. Safe on a nil Tray.
func (t *Tray) SetStatus(s string) {
	if t == nil {
		return
	}
	go func() {
		<-t.ready
		t.mu.Lock()
		defer t.mu.Unlock()
		t.status.SetTitle(s)
	}()
}

// OnSettings sets what Settings… does. Safe on a nil Tray.
func (t *Tray) OnSettings(f func()) {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.settings = f
	t.mu.Unlock()
}

// SetBot shows "Open @name in Telegram". Safe on a nil Tray.
func (t *Tray) SetBot(name string) {
	if t == nil || name == "" {
		return
	}
	go func() {
		<-t.ready
		t.mu.Lock()
		defer t.mu.Unlock()
		t.botName = name
		t.open.SetTitle("Open @" + name + " in Telegram")
		t.open.Show()
	}()
}

// trayIcon is the app icon (also used by the Desktop shortcut): >_ on orange.
//
//go:embed pocketdeskmkd.png
var trayIconPNG []byte

func trayIcon() []byte { return trayIconPNG }
