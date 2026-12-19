package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"sync"
	"syscall"

	"fyne.io/systray"
)

// Tray is the top-bar icon: status, a link to the bot, and Stop.
type Tray struct {
	mu      sync.Mutex
	status  *systray.MenuItem
	open    *systray.MenuItem
	botName string
	ready   chan struct{}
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

// trayIcon draws a terminal prompt (>_) on an orange rounded square.
func trayIcon() []byte {
	rows := []string{
		"..oooooooooooo..",
		".oooooooooooooo.",
		"oooooooooooooooo",
		"oowwoooooooooooo",
		"ooowwooooooooooo",
		"oooowwoooooooooo",
		"ooooowwooooooooo",
		"oooooowwoooooooo",
		"oooooowwoooooooo",
		"ooooowwooooooooo",
		"oooowwoooooooooo",
		"ooowwooooooooooo",
		"oowwoooowwwwwwoo",
		"oooooooowwwwwwoo",
		".oooooooooooooo.",
		"..oooooooooooo..",
	}
	const scale = 4
	orange := color.NRGBA{0xD9, 0x77, 0x57, 0xFF}
	white := color.NRGBA{0xFF, 0xFF, 0xFF, 0xFF}
	img := image.NewNRGBA(image.Rect(0, 0, 16*scale, 16*scale))
	for y, row := range rows {
		for x, ch := range row {
			var c color.NRGBA
			switch ch {
			case 'o':
				c = orange
			case 'w':
				c = white
			default:
				continue
			}
			for dy := 0; dy < scale; dy++ {
				for dx := 0; dx < scale; dx++ {
					img.SetNRGBA(x*scale+dx, y*scale+dy, c)
				}
			}
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}
