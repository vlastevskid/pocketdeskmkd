package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Session is one claude process in a project folder.
type Session struct {
	id      int
	name    string
	dir     string
	cmd     *exec.Cmd
	term    *Terminal
	ready   chan struct{} // closed on SessionStart
	exited  chan struct{} // closed when claude has exited
	prompts chan string

	mu        sync.Mutex
	readyOnce sync.Once
	live      *liveMsg
	needsID   int  // message with the current "needs me" buttons
	waiting   bool // a "needs me" is open and no key was pressed since
	seq       int  // bumped on every event; old buttons stop working
}

type liveMsg struct {
	start time.Time
	stop  chan string // final text for the live message
	idle  int         // checks in a row that were not busy
}

func (s *Session) working() bool {
	s.mu.Lock()
	live := s.live != nil
	s.mu.Unlock()
	return live || s.term.Busy()
}

// projects lists the direct subfolders of projects_dir (hidden ones skipped).
func (a *App) projects() ([]string, error) {
	entries, err := os.ReadDir(a.cfg.projectsReal)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if _, err := a.projectDir(e.Name()); err == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names, nil
}

// projectDir resolves a project name to a direct subfolder of projects_dir, symlinks resolved.
func (a *App) projectDir(name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsRune(name, '/') {
		return "", errors.New("bad project name")
	}
	real, err := filepath.EvalSymlinks(filepath.Join(a.cfg.projectsReal, name))
	if err != nil {
		return "", err
	}
	if filepath.Dir(real) != a.cfg.projectsReal {
		return "", errors.New("not a direct subfolder of projects_dir")
	}
	fi, err := os.Stat(real)
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", errors.New("not a folder")
	}
	return real, nil
}

func (a *App) pickProject(name string) {
	a.mu.Lock()
	s := a.sessions[name]
	if s != nil {
		a.active = name
	}
	a.mu.Unlock()
	if s != nil {
		a.post("Now on <b>"+esc(name)+"</b>.", nil)
		return
	}
	id, err := a.send("<b>"+esc(name)+"</b>", kb2("Continue last conversation", "c", "New conversation", "n"))
	if err == nil {
		a.setCtx(id, []string{name})
	}
}

func (a *App) openProject(name string, cont, force bool) {
	dir, err := a.projectDir(name)
	if err != nil {
		a.post("Cannot open "+esc(name)+": "+esc(err.Error()), nil)
		return
	}
	a.mu.Lock()
	s := a.sessions[name]
	if s != nil {
		a.active = name
	}
	a.mu.Unlock()
	if s != nil {
		a.post("<b>"+esc(name)+"</b> is already open here. Now on it.", nil)
		return
	}
	if !force && claudeOpenIn(dir) {
		mode := "n"
		if cont {
			mode = "c"
		}
		id, err := a.send("Claude is already open in <b>"+esc(name)+"</b> on the PC. Continue anyway?",
			kb2("Yes, start", "y:"+mode, "Cancel", "x"))
		if err == nil {
			a.setCtx(id, []string{name})
		}
		return
	}
	if err := a.startSession(name, dir, cont); err != nil {
		log.Printf("start %s: %v", name, err)
		a.post("Could not start Claude in "+esc(name)+": "+esc(err.Error()), nil)
		return
	}
	how := "new conversation"
	if cont {
		how = "continuing last conversation"
	}
	a.post("Starting <b>"+esc(name)+"</b> ("+how+")…", nil)
}

func (a *App) startSession(name, dir string, cont bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stopping {
		return errors.New("the app is stopping")
	}
	if a.sessions[name] != nil {
		a.active = name
		return nil
	}
	args := []string{"--settings", a.hooksPath}
	if cont {
		args = append(args, "--continue")
	}
	cmd := exec.Command("claude", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "PD_SESSION="+name)
	term, err := startTerminal(cmd, a.cfg.Cols, a.cfg.Rows)
	if err != nil {
		return err
	}
	a.nextID++
	s := &Session{
		id: a.nextID, name: name, dir: dir, cmd: cmd, term: term,
		ready: make(chan struct{}), exited: make(chan struct{}), prompts: make(chan string, 16),
	}
	a.sessions[name] = s
	a.active = name
	log.Printf("session %s started (pid %d, continue=%v)", name, cmd.Process.Pid, cont)
	go a.watchExit(s)
	go a.typer(s)
	go a.watchStartup(s)
	return nil
}

// typer types queued prompts once Claude is ready, in order.
func (a *App) typer(s *Session) {
	select {
	case <-s.ready:
	case <-s.exited:
		return
	}
	for {
		select {
		case p := <-s.prompts:
			s.mu.Lock()
			s.waiting = false
			s.mu.Unlock()
			if err := s.term.Paste(p); err != nil {
				log.Printf("session %s: type: %v", s.name, err)
			}
			a.ensureLive(s)
		case <-s.exited:
			return
		}
	}
}

// watchStartup: no SessionStart after 10 s → Claude is probably asking something (e.g. trust).
func (a *App) watchStartup(s *Session) {
	select {
	case <-s.ready:
	case <-s.exited:
	case <-time.After(10 * time.Second):
		a.needsMe(s, "Claude has not started yet. It may be asking something:")
	}
}

func (a *App) watchExit(s *Session) {
	err := s.cmd.Wait()
	log.Printf("session %s exited: %v", s.name, err)
	a.mu.Lock()
	if a.sessions[s.name] == s {
		delete(a.sessions, s.name)
	}
	if a.active == s.name {
		a.active = ""
	}
	stopping := a.stopping
	a.mu.Unlock()
	close(s.exited)
	s.term.Close()
	a.endLive(s, "⏹ <b>"+esc(s.name)+"</b> closed")
	a.expireNeeds(s)
	if !stopping {
		a.post("<b>"+esc(s.name)+"</b> closed. Continue at the PC:\n<code>"+
			esc("cd "+shellPath(s.dir)+" && claude --continue")+"</code>", nil)
	}
}

// stopSession: Esc if busy, type /exit, wait; then SIGHUP / SIGKILL its process group.
func (a *App) stopSession(s *Session) {
	pid := s.cmd.Process.Pid
	select {
	case <-s.ready:
		s.mu.Lock()
		waiting := s.waiting
		s.mu.Unlock()
		if waiting || s.term.Busy() {
			s.term.Key("esc")
			time.Sleep(700 * time.Millisecond)
		}
		s.term.Paste("/exit")
		select {
		case <-s.exited:
			return
		case <-time.After(10 * time.Second):
		}
	default: // not started yet (e.g. a dialog): no /exit
	}
	syscall.Kill(-pid, syscall.SIGHUP)
	select {
	case <-s.exited:
		return
	case <-time.After(5 * time.Second):
	}
	syscall.Kill(-pid, syscall.SIGKILL)
	select {
	case <-s.exited:
	case <-time.After(2 * time.Second):
	}
}

// pressKey handles a key button. It returns the text for the button tap answer.
func (a *App) pressKey(key string, sid, seq, msgID int) string {
	var s *Session
	a.mu.Lock()
	if sid == 0 {
		s = a.sessions[a.active]
	} else {
		for _, x := range a.sessions {
			if x.id == sid {
				s = x
			}
		}
	}
	a.mu.Unlock()
	if s == nil {
		return "No project open."
	}
	s.mu.Lock()
	expired := seq != 0 && seq != s.seq
	if !expired {
		s.waiting = false
	}
	s.mu.Unlock()
	if expired {
		a.dropButtons(msgID)
		return "Expired."
	}
	if err := s.term.Key(key); err != nil {
		return "Failed."
	}
	go func() {
		time.Sleep(1500 * time.Millisecond)
		if s.term.Busy() {
			a.ensureLive(s)
		}
	}()
	return keyLabels[key] + " sent to " + s.name
}

// --- hook events

func (a *App) onHook(ev hookEvent) {
	a.mu.Lock()
	s := a.sessions[ev.Session]
	a.mu.Unlock()
	if s == nil {
		return
	}
	log.Printf("hook %s %s %s", ev.Event, ev.Session, ev.NotificationType)
	switch ev.Event {
	case "SessionStart":
		a.expireNeeds(s)
		first := false
		s.readyOnce.Do(func() { close(s.ready); first = true })
		if first {
			a.post("🟢 <b>"+esc(s.name)+"</b> ready. Send a message.", nil)
		}
	case "Notification":
		if ev.NotificationType == "idle_prompt" {
			return
		}
		a.expireNeeds(s)
		a.needsMe(s, ev.Message)
	case "Stop":
		a.expireNeeds(s)
		s.mu.Lock()
		l := s.live
		s.mu.Unlock()
		if l != nil {
			a.endLive(s, "✅ <b>"+esc(s.name)+"</b> · Done · "+elapsed(l.start))
		}
		go a.sendAnswer(s, ev)
	}
}

func (a *App) sendAnswer(s *Session, ev hookEvent) {
	var text string
	for try := 0; try < 3; try++ {
		var err error
		text, err = readAnswer(ev.TranscriptPath)
		if err != nil {
			log.Printf("session %s: transcript: %v", s.name, err)
		}
		if text != "" {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	if text == "" {
		text = strings.TrimSpace(ev.LastAssistantMessage)
	}
	if text == "" {
		return
	}
	if units(text) > fileLimit {
		a.sendFile("answer.md", text, "<b>"+esc(s.name)+"</b> · answer ("+strconv.Itoa(units(text))+" characters)")
		return
	}
	for _, part := range splitMessage(text, msgLimit) {
		a.post(part, nil)
	}
}

// needsMe sends a screen snapshot with key buttons that work until the next event.
func (a *App) needsMe(s *Session, why string) {
	time.Sleep(300 * time.Millisecond) // let the screen finish drawing
	s.mu.Lock()
	s.seq++
	seq := s.seq
	s.waiting = true
	s.mu.Unlock()
	head := "❓ <b>" + esc(s.name) + "</b>"
	if why != "" {
		head += ": " + esc(why)
	}
	id, err := a.send(head+"\n<pre>"+esc(s.term.Snapshot(a.cfg.Rows))+"</pre>", keysKB(needsLayout, s.id, seq))
	if err != nil {
		return
	}
	s.mu.Lock()
	current := s.seq == seq
	if current {
		s.needsID = id
	}
	s.mu.Unlock()
	if !current {
		a.dropButtons(id)
	}
}

func (a *App) expireNeeds(s *Session) {
	s.mu.Lock()
	s.seq++
	id := s.needsID
	s.needsID = 0
	s.waiting = false
	s.mu.Unlock()
	if id != 0 {
		a.dropButtons(id)
	}
}

// --- live message: the last screen lines while Claude works

func (a *App) ensureLive(s *Session) {
	s.mu.Lock()
	if s.live != nil {
		s.live.idle = 0
		s.mu.Unlock()
		return
	}
	l := &liveMsg{start: time.Now(), stop: make(chan string, 1)}
	s.live = l
	s.mu.Unlock()
	go a.runLive(s, l)
}

func (a *App) endLive(s *Session, final string) {
	s.mu.Lock()
	l := s.live
	s.live = nil
	s.mu.Unlock()
	if l != nil {
		select {
		case l.stop <- final:
		default:
		}
	}
}

func (a *App) runLive(s *Session, l *liveMsg) {
	text := func(snap string) string {
		return "⏳ <b>" + esc(s.name) + "</b> · " + elapsed(l.start) + "\n<pre>" + esc(snap) + "</pre>"
	}
	last := s.term.Snapshot(25)
	id, err := a.send(text(last), nil)
	if err != nil {
		a.endLive(s, "")
		return
	}
	t := time.NewTicker(3 * time.Second)
	defer t.Stop()
	for {
		select {
		case final := <-l.stop:
			if final != "" {
				a.edit(id, final, nil)
			}
			return
		case <-t.C:
			busy := s.term.Busy()
			s.mu.Lock()
			if busy || s.waiting {
				l.idle = 0
			} else {
				l.idle++
			}
			idle := l.idle
			s.mu.Unlock()
			if idle >= 3 {
				a.endLive(s, "⏹ <b>"+esc(s.name)+"</b> · Stopped · "+elapsed(l.start))
				continue // the final text arrives on l.stop
			}
			if snap := s.term.Snapshot(25); snap != last {
				last = snap
				a.edit(id, text(snap), nil)
			}
		}
	}
}

func elapsed(t time.Time) string {
	d := time.Since(t).Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// shellPath is dir for a command line to copy: ~ for home, quoted if needed.
func shellPath(dir string) string {
	home, _ := os.UserHomeDir()
	rest, ok := strings.CutPrefix(dir, home+"/")
	if home == "" || !ok {
		return shellQuote(dir)
	}
	if strings.ContainsAny(rest, " '\"\\$`!*?[](){}<>|&;#~") {
		return "~/" + shellQuote(rest)
	}
	return "~/" + rest
}

// --- "already open" check

// claudeOpenIn reports whether one of my claude processes, not started by
// this app, has dir as its working folder.
func claudeOpenIn(dir string) bool {
	uid := uint32(os.Getuid())
	me := os.Getpid()
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		comm, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err != nil || strings.TrimSpace(string(comm)) != "claude" {
			continue
		}
		fi, err := os.Stat("/proc/" + e.Name())
		if err != nil || fi.Sys().(*syscall.Stat_t).Uid != uid {
			continue
		}
		cwd, err := os.Readlink("/proc/" + e.Name() + "/cwd")
		if err != nil || cwd != dir {
			continue
		}
		if descendantOf(pid, me) {
			continue
		}
		return true
	}
	return false
}

func descendantOf(pid, ancestor int) bool {
	for i := 0; i < 64 && pid > 1; i++ {
		data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
		if err != nil {
			return false
		}
		s := string(data)
		f := strings.Fields(s[strings.LastIndexByte(s, ')')+1:])
		if len(f) < 2 {
			return false
		}
		pid, _ = strconv.Atoi(f[1])
		if pid == ancestor {
			return true
		}
	}
	return false
}
