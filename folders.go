package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Folders: /projects lists the folders in projects_dir; tapping one clears the
// chat and shows what is inside it, its subfolders as buttons (to go deeper),
// and Continue last / New conversation. A project is any folder inside
// projects_dir, named by its path relative to it ("shop" or "shop/api").

const (
	maxListed  = 40 // entries listed in a folder view
	maxFolders = 24 // subfolder buttons
)

// projectDir resolves rel to a folder inside projects_dir, symlinks resolved.
// Hidden folders and anything outside projects_dir are refused.
func (a *App) projectDir(rel string) (string, error) {
	if rel == "" || strings.HasPrefix(rel, "/") || path.Clean(rel) != rel {
		return "", errors.New("bad folder name")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." || part == ".." || strings.HasPrefix(part, ".") {
			return "", errors.New("bad folder name")
		}
	}
	real, err := filepath.EvalSymlinks(filepath.Join(a.cfg.projectsReal, rel))
	if err != nil {
		return "", err
	}
	if !strings.HasPrefix(real, a.cfg.projectsReal+"/") {
		return "", errors.New("not inside projects_dir")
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

// folderEntries lists a folder: subfolders (as rel paths, only ones that
// projectDir accepts) and file names, sorted, hidden ones only counted.
func (a *App) folderEntries(rel string) (dirs []string, files []string, hidden int, err error) {
	dir := a.cfg.projectsReal
	if rel != "" {
		if dir, err = a.projectDir(rel); err != nil {
			return nil, nil, 0, err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, 0, err
	}
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") {
			hidden++
			continue
		}
		sub := path.Join(rel, name)
		if _, err := a.projectDir(sub); err == nil {
			dirs = append(dirs, sub)
		} else if e.Type().IsRegular() || e.Type()&os.ModeSymlink != 0 {
			files = append(files, name)
		}
	}
	sort.Slice(dirs, func(i, j int) bool { return strings.ToLower(dirs[i]) < strings.ToLower(dirs[j]) })
	sort.Slice(files, func(i, j int) bool { return strings.ToLower(files[i]) < strings.ToLower(files[j]) })
	return dirs, files, hidden, nil
}

// mark is the status of rel: ● working, ○ open and waiting, – closed. With
// below, sessions in subfolders count too.
func (a *App) mark(rel string, below bool) string {
	m := "–"
	for name, s := range a.sessions { // a.mu held
		if name != rel && !(below && strings.HasPrefix(name, rel+"/")) {
			continue
		}
		if s.working() {
			return "●"
		}
		m = "○"
	}
	return m
}

// cmdProjects: the top-level folders as buttons, with their status.
func (a *App) cmdProjects() { a.projectsList() }

// projectsList sends the projects list and returns its message id (0 if none).
func (a *App) projectsList() int {
	dirs, _, _, err := a.folderEntries("")
	if err != nil {
		id, _ := a.send("Cannot read projects_dir: "+esc(err.Error()), nil)
		return id
	}
	if len(dirs) == 0 {
		id, _ := a.send("No folders in projects_dir.", nil)
		return id
	}
	var rows [][]models.InlineKeyboardButton
	a.mu.Lock()
	for i, d := range dirs {
		label := a.mark(d, true) + " " + d
		if a.active == d || strings.HasPrefix(a.active, d+"/") {
			label += " ⬅"
		}
		rows = append(rows, []models.InlineKeyboardButton{{Text: label, CallbackData: "p:" + strconv.Itoa(i+1)}})
	}
	a.mu.Unlock()
	id, err := a.send("📂 Projects  (● working · ○ waiting · – closed)", kb(rows))
	if err == nil {
		a.setCtx(id, append([]string{""}, dirs...))
	}
	return id
}

// pickFolder is a folder tap: show the folder, then clear everything above it.
// (Sending first keeps the chat from going empty while it clears.)
func (a *App) pickFolder(rel string) {
	var id int
	if rel == "" {
		id = a.projectsList()
	} else {
		id = a.showFolder(rel)
	}
	if id != 0 {
		a.clearChat(id)
	}
}

// showFolder sends what is in rel, its subfolders as buttons, and what can be
// done there, and returns the message id (0 if none). A Claude already open
// there becomes the active one.
func (a *App) showFolder(rel string) int {
	dir, err := a.projectDir(rel)
	if err != nil {
		id, _ := a.send("Cannot open "+esc(rel)+": "+esc(err.Error()), nil)
		return id
	}
	dirs, files, hidden, err := a.folderEntries(rel)
	if err != nil {
		id, _ := a.send("Cannot read "+esc(rel)+": "+esc(err.Error()), nil)
		return id
	}

	a.mu.Lock()
	s := a.sessions[rel]
	if s != nil {
		a.active = rel
	}
	marks := make([]string, len(dirs))
	for i, d := range dirs {
		marks[i] = a.mark(d, true)
	}
	a.mu.Unlock()

	text := "📂 <b>" + esc(rel) + "</b>"
	if b := gitBranch(dir); b != "" {
		text += "  ·  🌿 " + esc(b)
	}
	text += "\n\n" + listing(dirs, files, hidden)

	var rows [][]models.InlineKeyboardButton
	if s != nil {
		state := "waiting for you"
		if s.working() {
			state = "working"
		}
		text += "\n\n🟢 Claude is open here (" + state + "). Your messages go to it."
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "✨ New conversation", CallbackData: "r"},
			{Text: "⏹ Close Claude", CallbackData: "s"},
		})
	} else if hasHistory(dir) {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "▶️ Continue last conversation", CallbackData: "c"},
			{Text: "✨ New conversation", CallbackData: "n"},
		})
	} else {
		rows = append(rows, []models.InlineKeyboardButton{{Text: "✨ New conversation", CallbackData: "n"}})
	}

	var row []models.InlineKeyboardButton
	for i, d := range dirs {
		if i == maxFolders {
			break
		}
		label := "📁 " + path.Base(d)
		if marks[i] != "–" {
			label = marks[i] + " " + path.Base(d)
		}
		row = append(row, models.InlineKeyboardButton{Text: label, CallbackData: "p:" + strconv.Itoa(i+1)})
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if row != nil {
		rows = append(rows, row)
	}
	if strings.Contains(rel, "/") {
		rows = append(rows, []models.InlineKeyboardButton{
			{Text: "⬆️ Up", CallbackData: "u"}, {Text: "🏠 Projects", CallbackData: "h"}})
	} else {
		rows = append(rows, []models.InlineKeyboardButton{{Text: "⬆️ Projects", CallbackData: "h"}})
	}

	id, err := a.send(text, kb(rows))
	if err == nil {
		a.setCtx(id, append([]string{rel}, dirs...))
	}
	return id
}

// listing is a folder's content as HTML: folders first, then files.
func listing(dirs, files []string, hidden int) string {
	var lines []string
	for _, d := range dirs {
		lines = append(lines, "📁 "+esc(path.Base(d))+"/")
	}
	for _, f := range files {
		lines = append(lines, "📄 "+esc(f))
	}
	more := 0
	if len(lines) > maxListed {
		more = len(lines) - maxListed
		lines = lines[:maxListed]
	}
	if len(lines) == 0 {
		lines = append(lines, "<i>(empty)</i>")
	}
	out := strings.Join(lines, "\n")
	var notes []string
	if more > 0 {
		notes = append(notes, fmt.Sprintf("… and %d more", more))
	}
	if hidden > 0 {
		notes = append(notes, fmt.Sprintf("%d hidden", hidden))
	}
	if len(notes) > 0 {
		out += "\n<i>" + strings.Join(notes, " · ") + "</i>"
	}
	return out
}

// hasHistory: Claude has a saved conversation for dir (~/.claude/projects/<dir
// with every character other than a letter or digit as "-">/*.jsonl).
func hasHistory(dir string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return true
	}
	enc := []byte(dir)
	for i, c := range enc {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			enc[i] = '-'
		}
	}
	m, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", string(enc), "*.jsonl"))
	return len(m) > 0
}

// gitBranch reads the current branch from dir/.git/HEAD ("" if none).
func gitBranch(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	if err != nil {
		return ""
	}
	head := strings.TrimSpace(string(data))
	if b, ok := strings.CutPrefix(head, "ref: refs/heads/"); ok {
		return b
	}
	if len(head) >= 7 {
		return head[:7] // detached
	}
	return ""
}

// newInOpen is "New conversation" for an open Claude: type /clear into it.
func (a *App) newInOpen(rel string) {
	a.mu.Lock()
	s := a.sessions[rel]
	a.mu.Unlock()
	if s == nil {
		a.post("Claude is not open in <b>"+esc(rel)+"</b> any more. Use /projects.", nil)
		return
	}
	select {
	case s.prompts <- "/clear":
		a.post("✨ <b>"+esc(rel)+"</b>: new conversation. Send a message.", nil)
	default:
		a.post("Too many messages waiting. Try again in a moment.", nil)
	}
}

// closeOpen is "Close Claude" in a folder view.
func (a *App) closeOpen(rel string) {
	a.mu.Lock()
	s := a.sessions[rel]
	a.mu.Unlock()
	if s == nil {
		a.post("Claude is not open in <b>"+esc(rel)+"</b>.", nil)
		return
	}
	a.post("Closing <b>"+esc(rel)+"</b>…", nil)
	a.stopSession(s)
}

// --- clearing the chat

// cmdClear is /clear: a short line to go on from, then everything above it goes.
func (a *App) cmdClear() {
	a.mu.Lock()
	active := a.active
	a.mu.Unlock()
	text := "🧹 Chat cleared. /projects"
	if active != "" {
		text = "🧹 Chat cleared. Active: <b>" + esc(active) + "</b> · /projects"
	}
	if id, err := a.send(text, nil); err == nil {
		a.clearChat(id)
	}
}

const clearReach = 3000 // the first clear goes this many messages back

// clearChat deletes the messages older than keep, newest first, down to the
// last clear. Telegram lets a bot delete both sides of a private chat, but
// only messages under 48 hours old. It calls Telegram directly (not through
// the send queue), so new messages are not held up while it runs.
func (a *App) clearChat(keep int) {
	a.clearMu.Lock()
	defer a.clearMu.Unlock()
	a.mu.Lock()
	for id := range a.msgCtx { // their buttons are about to go
		if id < keep {
			delete(a.msgCtx, id)
		}
	}
	a.mu.Unlock()

	top := keep - 1
	low := int(a.cleared.Load()) + 1
	if top-low >= clearReach {
		low = top - clearReach + 1
	}
	if low < 1 {
		low = 1
	}
	for hi := top; hi >= low; hi -= 100 {
		var ids []int
		for id := hi; id >= low && id > hi-100; id-- {
			ids = append(ids, id)
		}
		err := a.retry429(func(ctx context.Context) error {
			_, err := a.bot.DeleteMessages(ctx, &bot.DeleteMessagesParams{ChatID: a.chat(), MessageIDs: ids})
			return err
		})
		if err != nil {
			// Part of this batch may be too old: delete one by one, stop at the first that can't go.
			log.Printf("clear: batch %d-%d: %v", ids[len(ids)-1], ids[0], err)
			for _, id := range ids {
				err := a.retry429(func(ctx context.Context) error {
					_, err := a.bot.DeleteMessage(ctx, &bot.DeleteMessageParams{ChatID: a.chat(), MessageID: id})
					return err
				})
				if err != nil && !strings.Contains(err.Error(), "not found") {
					break
				}
			}
			break // older ones are older still
		}
	}
	if int64(top) > a.cleared.Load() {
		a.cleared.Store(int64(top))
	}
}

// retry429 runs a Telegram call, waiting and retrying when rate limited.
func (a *App) retry429(fn func(ctx context.Context) error) error {
	var err error
	for try := 0; try < 4; try++ {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err = fn(ctx)
		cancel()
		var tm *bot.TooManyRequestsError
		if !errors.As(err, &tm) {
			return err
		}
		time.Sleep(time.Duration(tm.RetryAfter+1) * time.Second)
	}
	return err
}
