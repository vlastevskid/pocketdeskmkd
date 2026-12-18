// Throwaway spike: claude in a PTY + vt emulator + hooks over a unix socket.
//
//	spike serve <workdir>   run in background; control through the ctl FIFO
//	spike hook              hook command (stdin JSON -> hook.sock)
//
// ctl commands (one per line): start [continue] | paste <text> | key <name> | screen | stop
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/hinshun/vt10x"
	"unicode/utf8"
	"github.com/creack/pty"
)

var dir = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "pdspike")

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hook" {
		hook()
		return
	}
	serve(os.Args[2])
}

func hook() {
	defer os.Exit(0)
	data, _ := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return
	}
	m["pd_session"] = os.Getenv("PD_SESSION")
	c, err := net.DialTimeout("unix", filepath.Join(dir, "hook.sock"), time.Second)
	if err != nil {
		return
	}
	c.SetDeadline(time.Now().Add(2 * time.Second))
	json.NewEncoder(c).Encode(m)
	c.Close()
}

var (
	mu   sync.Mutex
	emu  vt10x.Terminal
	ptmx *os.File
	cmd  *exec.Cmd
	logf *os.File
)

func logp(format string, a ...any) {
	fmt.Fprintf(logf, time.Now().Format("15:04:05.000 ")+format+"\n", a...)
}

func screen() string {
	mu.Lock()
	defer mu.Unlock()
	var b strings.Builder
	emu.Lock()
	defer emu.Unlock()
	for y := 0; y < 40; y++ {
		var line strings.Builder
		for x := 0; x < 80; x++ {
			r := emu.Cell(x, y).Char
			if r == 0 {
				r = ' '
			}
			line.WriteRune(r)
		}
		b.WriteString(strings.TrimRight(line.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}

func dumpScreen(tag string) {
	s := screen()
	os.WriteFile(filepath.Join(dir, "screen.txt"), []byte(s), 0600)
	os.WriteFile(filepath.Join(dir, "screen-"+tag+".txt"), []byte(s), 0600)
	logp("screen dumped (%s)", tag)
}

func serve(workdir string) {
	os.MkdirAll(dir, 0700)
	logf, _ = os.OpenFile(filepath.Join(dir, "log.txt"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	self, _ := os.Executable()
	hooksPath := filepath.Join(dir, "hooks.json")
	h := map[string]any{"type": "command", "command": "'" + self + "' hook", "timeout": 5}
	grp := []any{map[string]any{"hooks": []any{h}}}
	hj, _ := json.MarshalIndent(map[string]any{"hooks": map[string]any{
		"SessionStart": grp, "Notification": grp, "Stop": grp}}, "", "  ")
	os.WriteFile(hooksPath, hj, 0600)

	sock := filepath.Join(dir, "hook.sock")
	os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		panic(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				var m map[string]any
				if json.NewDecoder(c).Decode(&m) != nil {
					return
				}
				ev, _ := m["hook_event_name"].(string)
				keys := []string{}
				for k := range m {
					keys = append(keys, k)
				}
				j, _ := json.Marshal(m)
				logp("HOOK %s session=%v keys=%v", ev, m["pd_session"], keys)
				logp("HOOKJSON %s", j)
				time.Sleep(300 * time.Millisecond)
				dumpScreen("hook-" + ev)
				if ev == "Stop" {
					if tp, _ := m["transcript_path"].(string); tp != "" {
						os.WriteFile(filepath.Join(dir, "transcript_path"), []byte(tp), 0600)
					}
				}
			}()
		}
	}()

	fifo := filepath.Join(dir, "ctl")
	os.Remove(fifo)
	syscall.Mkfifo(fifo, 0600)
	logp("serving; workdir=%s", workdir)
	for {
		f, err := os.Open(fifo)
		if err != nil {
			panic(err)
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			verb, arg, _ := strings.Cut(line, " ")
			logp("CTL %s", verb)
			switch verb {
			case "start":
				start(workdir, hooksPath, arg == "continue")
			case "paste":
				arg = strings.ReplaceAll(arg, `\n`, "\n")
				arg = strings.NewReplacer("\x1b[200~", "", "\x1b[201~", "").Replace(arg)
				ptmx.Write([]byte("\x1b[200~" + arg + "\x1b[201~"))
				time.Sleep(150 * time.Millisecond)
				ptmx.Write([]byte("\r"))
			case "type": // raw typing, no paste markers
				ptmx.Write([]byte(arg))
			case "key":
				k := map[string]string{"enter": "\r", "esc": "\x1b", "ctrlc": "\x03", "shifttab": "\x1b[Z", "1": "1", "2": "2", "3": "3", "down": "\x1b[B"}[arg]
				ptmx.Write([]byte(k))
			case "screen":
				dumpScreen("manual")
			case "stop":
				logp("bye")
				os.Exit(0)
			}
		}
		f.Close()
	}
}

func start(workdir, hooksPath string, cont bool) {
	args := []string{"--settings", hooksPath}
	if cont {
		args = append(args, "--continue")
	}
	cmd = exec.Command("claude", args...)
	cmd.Dir = workdir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PD_SESSION=spikeproj")
	var err error
	ptmx, err = pty.StartWithSize(cmd, &pty.Winsize{Cols: 80, Rows: 40})
	if err != nil {
		logp("start error: %v", err)
		return
	}
	emu = vt10x.New(vt10x.WithSize(80, 40), vt10x.WithWriter(ptmx))
	raw, _ := os.OpenFile(filepath.Join(dir, "raw.bin"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	// replies from the emulator (DA, cursor position...) go back to claude
	go func() {
		buf := make([]byte, 32*1024)
		carry := 0
		for {
			n, err := ptmx.Read(buf[carry:])
			n += carry
			if n > 0 {
				raw.Write(buf[carry:n])
				k := completeUTF8(buf[:n])
				emu.Write(buf[:k])
				carry = copy(buf, buf[k:n])
			}
			if err != nil {
				logp("pty read end: %v", err)
				st := cmd.Wait()
				logp("claude exited: %v", st)
				return
			}
		}
	}()
	logp("claude started pid=%d args=%v", cmd.Process.Pid, args)
}

// completeUTF8 returns the length of b without a trailing incomplete rune.
func completeUTF8(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-3; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return i
			}
			break
		}
	}
	return len(b)
}
