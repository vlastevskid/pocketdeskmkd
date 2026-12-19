// pocketdeskmkd: use Claude Code on this laptop from my phone, through my own
// private Telegram bot. See PROJECT.md and docs/.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "hook" {
		runHook()
		return
	}
	if len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "usage: pocketdeskmkd   (or: pocketdeskmkd hook, run by Claude)")
		os.Exit(2)
	}
	if err := run(); err != nil {
		log.Printf("fatal: %v", err)
		showError("pocketdeskmkd: " + err.Error())
		os.Exit(1)
	}
	if restartRequested.Load() {
		// Same PID, so systemd-inhibit keeps the laptop awake; the lock fd closes on exec.
		self, err := os.Executable()
		if err == nil {
			err = syscall.Exec(self, os.Args, os.Environ())
		}
		showError("pocketdeskmkd: could not restart: " + err.Error())
		os.Exit(1)
	}
}

// restartRequested: run returned to start again with the new config.json.
var restartRequested atomic.Bool

func run() error {
	cdir, err := configDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cdir, 0o700); err != nil {
		return err
	}
	os.Chmod(cdir, 0o700)
	logf, err := os.OpenFile(filepath.Join(cdir, "app.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	log.SetOutput(logf) // stays open until exit

	rdir, err := runtimeDir()
	if err != nil {
		return err
	}

	// One app at a time: a second click asks to stop the running one.
	lock, err := os.OpenFile(filepath.Join(rdir, "app.pid"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		if errors.Is(err, syscall.EWOULDBLOCK) {
			askStop(lock)
			return nil
		}
		return err
	}
	defer lock.Close()
	lock.Truncate(0)
	lock.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0)

	cfgPath := filepath.Join(cdir, "config.json")
	cfg, err := loadConfig(cfgPath)
	welcome := false
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errNoToken) {
		// First start (or the token was rejected): ask in dialogs.
		if _, err := setup(cfgPath, cfg); errors.Is(err, errCancelled) {
			return nil
		} else if err != nil {
			return err
		}
		welcome = true
		cfg, err = loadConfig(cfgPath)
	}
	if err != nil {
		return err
	}
	log.SetOutput(&redactor{w: logf, secret: []byte(cfg.BotToken)})
	log.Printf("starting (pid %d)", os.Getpid())

	ensureLocalBinInPath()
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	if _, err := exec.LookPath("claude"); err != nil {
		return errors.New("claude not found in PATH")
	}
	hooksPath := filepath.Join(cdir, "hooks.json")
	if err := writeHooks(hooksPath, self); err != nil {
		return err
	}

	tray, endTray := startTray()
	defer endTray()

	uploads, err := uploadsDir()
	if err != nil {
		return err
	}
	cleanUploads(uploads)

	app := newApp(cfg, cfgPath, hooksPath)
	app.uploads = uploads
	app.tray, app.welcome = tray, welcome
	tray.OnSettings(app.settings)
	sock := filepath.Join(rdir, "hook.sock")
	ln, err := listenHooks(sock, app.onHook)
	if err != nil {
		return err
	}
	defer os.Remove(sock)
	defer ln.Close()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer stop()
	err = app.run(ctx)
	if errors.Is(err, errTokenRejected) {
		cfg.BotToken = "" // the restart asks for a new one
		if err := saveConfig(cfgPath, cfg); err != nil {
			return err
		}
		showError("Telegram rejected the bot token (revoked or wrong?). Enter a new one.")
		restartRequested.Store(true)
		return nil
	}
	return err
}

// runtimeDir is $XDG_RUNTIME_DIR/pocketdeskmkd, mode 0700.
func runtimeDir() (string, error) {
	x := os.Getenv("XDG_RUNTIME_DIR")
	if x == "" {
		return "", errors.New("XDG_RUNTIME_DIR is not set")
	}
	d := filepath.Join(x, "pocketdeskmkd")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	fi, err := os.Lstat(d)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
		return "", fmt.Errorf("%s is not my folder", d)
	}
	return d, os.Chmod(d, 0o700)
}

// askStop is the second click: ask, then SIGTERM the running app.
func askStop(lock *os.File) {
	data, _ := io.ReadAll(lock)
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		showError("pocketdeskmkd is running, but its PID is unknown.")
		return
	}
	if exec.Command("zenity", "--question", "--no-markup", "--title=pocketdeskmkd",
		"--text", "Stop pocketdeskmkd?").Run() != nil {
		return
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		showError("Could not stop pocketdeskmkd: " + err.Error())
	}
}

// ensureLocalBinInPath: an app started from the icon may not have ~/.local/bin in PATH.
func ensureLocalBinInPath() {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	bin := filepath.Join(home, ".local", "bin")
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if p == bin {
			return
		}
	}
	os.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+bin)
}

// redactor keeps the bot token out of the log (HTTP errors include the URL).
type redactor struct {
	w      io.Writer
	secret []byte
}

func (r *redactor) Write(p []byte) (int, error) {
	n := len(p)
	if len(r.secret) > 0 {
		p = bytes.ReplaceAll(p, r.secret, []byte("<token>"))
	}
	_, err := r.w.Write(p)
	return n, err
}
