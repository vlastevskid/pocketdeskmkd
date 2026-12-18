package main

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/creack/pty"
	"github.com/hinshun/vt10x"
)

const (
	pasteStart = "\x1b[200~"
	pasteEnd   = "\x1b[201~"
)

// keys are the only keys a button can press.
var keys = map[string]string{
	"enter": "\r",
	"esc":   "\x1b",
	"ctrlc": "\x03",
	"stab":  "\x1b[Z",
	"up":    "\x1b[A",
	"down":  "\x1b[B",
	"1":     "1",
	"2":     "2",
	"3":     "3",
}

var keyLabels = map[string]string{
	"enter": "Enter", "esc": "Esc", "ctrlc": "Ctrl+C", "stab": "Shift+Tab",
	"up": "↑", "down": "↓", "1": "1", "2": "2", "3": "3",
}

// Terminal is claude in a PTY plus a virtual screen of what it shows.
type Terminal struct {
	ptmx       *os.File
	vt         vt10x.Terminal
	cols, rows int
	wmu        sync.Mutex
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func startTerminal(cmd *exec.Cmd, cols, rows int) (*Terminal, error) {
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	t := &Terminal{ptmx: ptmx, cols: cols, rows: rows}
	// The emulator's answers to terminal queries go back to claude.
	t.vt = vt10x.New(vt10x.WithSize(cols, rows), vt10x.WithWriter(writerFunc(t.write)))
	go t.read()
	return t, nil
}

// read feeds everything claude prints into the virtual screen until the PTY closes.
func (t *Terminal) read() {
	buf := make([]byte, 64*1024)
	carry := 0
	for {
		n, err := t.ptmx.Read(buf[carry:])
		n += carry
		if n > 0 {
			k := completeUTF8(buf[:n])
			t.vt.Write(buf[:k])
			carry = copy(buf, buf[k:n])
		}
		if err != nil {
			return
		}
	}
}

// completeUTF8 returns the length of b without a trailing incomplete character.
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

func (t *Terminal) write(b []byte) (int, error) {
	t.wmu.Lock()
	defer t.wmu.Unlock()
	return t.ptmx.Write(b)
}

func (t *Terminal) Close() { t.ptmx.Close() }

// stripPasteMarkers removes bracketed-paste markers, so text cannot end the paste early.
func stripPasteMarkers(s string) string {
	r := strings.NewReplacer(pasteStart, "", pasteEnd, "")
	for {
		n := r.Replace(s)
		if n == s {
			return s
		}
		s = n
	}
}

// Paste types text as one bracketed paste, then presses Enter.
func (t *Terminal) Paste(text string) error {
	if _, err := t.write([]byte(pasteStart + stripPasteMarkers(text) + pasteEnd)); err != nil {
		return err
	}
	time.Sleep(100 * time.Millisecond)
	_, err := t.write([]byte("\r"))
	return err
}

// Key presses one of the fixed keys.
func (t *Terminal) Key(id string) error {
	b, ok := keys[id]
	if !ok {
		return fmt.Errorf("unknown key %q", id)
	}
	_, err := t.write([]byte(b))
	return err
}

// Lines returns the screen, one string per row, trailing spaces removed.
func (t *Terminal) Lines() []string {
	t.vt.Lock()
	defer t.vt.Unlock()
	lines := make([]string, t.rows)
	var b strings.Builder
	for y := 0; y < t.rows; y++ {
		b.Reset()
		for x := 0; x < t.cols; x++ {
			r := t.vt.Cell(x, y).Char
			if r == 0 {
				r = ' '
			}
			b.WriteRune(r)
		}
		lines[y] = strings.TrimRight(b.String(), " ")
	}
	return lines
}

// Snapshot returns up to the last n non-blank-trimmed lines of the screen.
func (t *Terminal) Snapshot(n int) string {
	lines := trimBlank(t.Lines())
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(trimBlank(lines), "\n")
}

func trimBlank(lines []string) []string {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// Busy reports whether Claude is working: its footer shows "esc to interrupt".
func (t *Terminal) Busy() bool {
	lines := trimBlank(t.Lines())
	for i := len(lines) - 1; i >= 0 && i >= len(lines)-4; i-- {
		if strings.Contains(lines[i], "esc to interrupt") {
			return true
		}
	}
	return false
}

var optionLine = regexp.MustCompile(`^\s*(❯\s*)?\d+\.\s+\S`)

// screenOptions returns the numbered choices of the dialog at the bottom of
// the screen (below the last ──── line), e.g. "❯ 1. Yes", "2. No".
func screenOptions(lines []string) []string {
	from := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" && strings.Trim(t, "─") == "" {
			from = i + 1
			break
		}
	}
	var opts []string
	for _, l := range lines[from:] {
		if optionLine.MatchString(l) {
			opts = append(opts, strings.TrimSpace(strings.ReplaceAll(l, "\u00a0", " ")))
		}
	}
	return opts
}
