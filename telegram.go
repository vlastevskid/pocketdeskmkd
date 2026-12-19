package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

var telegramURL = "https://api.telegram.org"

var errTokenRejected = errors.New("telegram rejected bot_token")

// App is the running bot: Telegram, sessions and the send queue.
type App struct {
	cfg       *Config
	cfgPath   string
	hooksPath string
	bot       *bot.Bot
	start     int64 // updates older than this (unix seconds) are ignored
	owner     atomic.Int64
	q         *sendQueue

	mu          sync.Mutex
	sessions    map[string]*Session
	active      string
	nextID      int
	msgCtx      map[int][]string // message id → project names its buttons refer to
	unknownSeen map[int64]time.Time
	stopping    bool
	linkMu      sync.Mutex

	tray       *Tray // top-bar icon (may be nil)
	settingsMu sync.Mutex
	welcome    bool   // just set up: show how to link
	botName    string // the bot's @username

	cleared atomic.Int64 // messages up to this id were cleared
	clearMu sync.Mutex   // one clear at a time
	uploads string       // folder for photos and files sent to the bot
	albums  albums
}

func newApp(cfg *Config, cfgPath, hooksPath string) *App {
	a := &App{
		cfg: cfg, cfgPath: cfgPath, hooksPath: hooksPath,
		q:           newSendQueue(),
		sessions:    map[string]*Session{},
		msgCtx:      map[int][]string{},
		unknownSeen: map[int64]time.Time{},
	}
	a.owner.Store(cfg.OwnerID)
	return a
}

// run starts the bot and blocks until ctx is done, then stops everything.
func (a *App) run(ctx context.Context) error {
	var err error
	for {
		a.bot, err = bot.New(a.cfg.BotToken,
			bot.WithServerURL(telegramURL),
			bot.WithDefaultHandler(a.handle),
			bot.WithNotAsyncHandlers(),
			bot.WithErrorsHandler(func(err error) { log.Printf("telegram: %v", err) }),
			bot.WithHTTPClient(51*time.Second, &http.Client{Timeout: 70 * time.Second}), // getUpdates timeout=50
			bot.WithAllowedUpdates(bot.AllowedUpdates{"message", "callback_query"}),
			bot.WithCheckInitTimeout(15*time.Second),
		)
		if err == nil {
			break
		}
		if errors.Is(err, bot.ErrorUnauthorized) || errors.Is(err, bot.ErrorNotFound) {
			return fmt.Errorf("%w: %v", errTokenRejected, err)
		}
		log.Printf("telegram getMe: %v (retrying)", err)
		a.tray.SetStatus("Connecting to Telegram…")
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(5 * time.Second):
		}
	}
	go a.q.run(a.bot)
	if me, err := a.bot.GetMe(ctx); err == nil {
		a.botName = me.Username
		a.tray.SetBot(me.Username)
	}
	go a.setCommands()

	dctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	if _, err := a.bot.DeleteWebhook(dctx, &bot.DeleteWebhookParams{DropPendingUpdates: true}); err != nil {
		log.Printf("deleteWebhook: %v", err)
	}
	cancel()
	a.start = time.Now().Unix()

	if a.owner.Load() != 0 {
		a.post("🟢 Online", nil)
		notify("pocketdeskmkd online", "")
		a.tray.SetStatus("🟢 Online")
	} else {
		notify("pocketdeskmkd online", "Not linked yet: send /start to your bot from your phone.")
		a.tray.SetStatus("Not linked: send /start to @" + a.botName)
	}
	if a.welcome {
		go a.showWelcome()
	}

	pollCtx, stopPolling := context.WithCancel(context.Background())
	polled := make(chan struct{})
	go func() { a.bot.Start(pollCtx); close(polled) }()
	log.Printf("online")

	<-ctx.Done()
	log.Printf("stopping")
	a.tray.SetStatus("Stopping…")
	a.mu.Lock()
	a.stopping = true
	var all []*Session
	for _, s := range a.sessions {
		all = append(all, s)
	}
	a.mu.Unlock()
	cleared := a.goOffline()
	stopPolling()
	var wg sync.WaitGroup
	for _, s := range all {
		wg.Add(1)
		go func() { defer wg.Done(); a.stopSession(s) }()
	}
	wg.Wait()
	select {
	case <-cleared:
	case <-time.After(10 * time.Second):
	}
	select {
	case <-polled:
	case <-time.After(3 * time.Second):
	}
	log.Printf("stopped")
	return nil
}

// allowed: the update is from the owner, in their private chat, and not older than the app.
func allowed(u *models.Update, owner, start int64) bool {
	if owner == 0 {
		return false
	}
	var from *models.User
	var chat *models.Chat
	var date int
	switch {
	case u.Message != nil:
		from, chat, date = u.Message.From, &u.Message.Chat, u.Message.Date
	case u.CallbackQuery != nil:
		m := u.CallbackQuery.Message.Message
		if m == nil {
			return false
		}
		from, chat, date = &u.CallbackQuery.From, &m.Chat, m.Date
	default:
		return false
	}
	return from != nil && int64(date) >= start && chat.Type == models.ChatTypePrivate &&
		from.ID == owner && chat.ID == from.ID
}

func (a *App) handle(ctx context.Context, b *bot.Bot, u *models.Update) {
	owner := a.owner.Load()
	if owner == 0 {
		a.maybeLink(u)
		return
	}
	if !allowed(u, owner, a.start) {
		a.noteUnknown(u, owner)
		return
	}
	if u.Message != nil {
		a.onMessage(u.Message)
	} else {
		a.onCallback(u.CallbackQuery)
	}
}

// maybeLink: while no owner is set, a /start in a private chat asks on the laptop.
func (a *App) maybeLink(u *models.Update) {
	m := u.Message
	if m == nil || m.From == nil || m.From.IsBot || int64(m.Date) < a.start ||
		m.Chat.Type != models.ChatTypePrivate || m.Chat.ID != m.From.ID ||
		!isStart(m.Text) {
		return
	}
	if !a.linkMu.TryLock() {
		return // one dialog at a time
	}
	from := *m.From
	go func() {
		defer a.linkMu.Unlock()
		name := strings.TrimSpace(from.FirstName + " " + from.LastName)
		who := fmt.Sprintf("id %d", from.ID)
		if from.Username != "" {
			who = "@" + from.Username + ", " + who
		}
		err := exec.Command("zenity", "--question", "--no-markup", "--title=pocketdeskmkd",
			"--ok-label=Allow", "--cancel-label=Deny",
			"--text", fmt.Sprintf("Allow %s (%s)?", name, who)).Run()
		if err != nil {
			log.Printf("link: denied id %d", from.ID)
			return
		}
		a.mu.Lock()
		a.cfg.OwnerID = from.ID
		err = saveConfig(a.cfgPath, a.cfg)
		a.mu.Unlock()
		if err != nil {
			log.Printf("link: save config: %v", err)
			showError("Could not save config.json: " + err.Error())
			return
		}
		a.owner.Store(from.ID)
		log.Printf("link: owner set to id %d", from.ID)
		a.tray.SetStatus("🟢 Online")
		a.post("Linked ✓\nUse /projects to start.", nil)
	}()
}

// noteUnknown shows a desktop notification for messages from other people (once a minute each).
func (a *App) noteUnknown(u *models.Update, owner int64) {
	var from *models.User
	if u.Message != nil {
		from = u.Message.From
	} else if u.CallbackQuery != nil {
		from = &u.CallbackQuery.From
	}
	if from == nil || from.ID == owner {
		return
	}
	a.mu.Lock()
	last := a.unknownSeen[from.ID]
	recent := time.Since(last) < time.Minute
	if !recent {
		a.unknownSeen[from.ID] = time.Now()
	}
	a.mu.Unlock()
	if recent {
		return
	}
	log.Printf("ignored update from unknown id %d", from.ID)
	name := strings.TrimSpace(from.FirstName + " " + from.LastName)
	if from.Username != "" {
		name += " @" + from.Username
	}
	notify("pocketdeskmkd: unknown user", fmt.Sprintf("%s (id %d) messaged your bot. Ignored.", name, from.ID))
}

func (a *App) onMessage(m *models.Message) {
	text := m.Text
	if f, ok := fileOf(m); ok {
		a.onUpload(m, f)
		return
	}
	if text == "" {
		a.post("Send text, photos or files. (Voice, video and stickers aren't supported.)", nil)
		return
	}
	cmd := ""
	if f := strings.Fields(text); len(f) == 1 && strings.HasPrefix(f[0], "/") {
		cmd, _, _ = strings.Cut(f[0], "@")
	}
	switch cmd {
	case "/projects":
		a.cmdProjects()
	case "/screen":
		a.cmdScreen()
	case "/keys":
		a.cmdKeys()
	case "/stop":
		go a.cmdStop()
	case "/clear":
		go a.cmdClear()
	case "/start":
		a.post("Linked ✓\nUse /projects to start.", nil)
	default:
		a.typePrompt(text)
	}
}

func (a *App) activeSession() *Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[a.active]
}

func (a *App) cmdScreen() {
	s := a.activeSession()
	if s == nil {
		a.post("No project open. Use /projects.", nil)
		return
	}
	a.post("<b>"+esc(s.name)+"</b>\n<pre>"+esc(s.term.Snapshot(a.cfg.Rows))+"</pre>", nil)
}

func (a *App) cmdKeys() {
	s := a.activeSession()
	if s == nil {
		a.post("No project open. Use /projects.", nil)
		return
	}
	a.post("Keys for the active project:", keysKB([][]string{
		{"enter", "esc", "ctrlc"}, {"1", "2", "3"}, {"up", "down", "stab"},
	}, 0, 0))
}

// cmdStop is /stop: close the active Claude and clear the chat (the
// "Closing…" line stays, and "closed · continue at the PC" follows it).
func (a *App) cmdStop() {
	s := a.activeSession()
	text := "No project open. /projects"
	if s != nil {
		text = "Closing <b>" + esc(s.name) + "</b>…"
	}
	id, err := a.send(text, nil)
	if s != nil {
		go a.stopSession(s)
	}
	if err == nil {
		a.clearChat(id)
	}
}

func (a *App) typePrompt(text string) {
	s := a.activeSession()
	if s == nil {
		a.post("No project open. Use /projects.", nil)
		return
	}
	select {
	case s.prompts <- text:
	default:
		a.post("Too many messages waiting. Try again in a moment.", nil)
		return
	}
	select {
	case <-s.ready:
	default:
		a.post("⏳ Claude is still starting; your message will be typed when it is ready.", nil)
	}
}

func (a *App) onCallback(cq *models.CallbackQuery) {
	mid := cq.Message.Message.ID
	ack := func(text string) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			a.bot.AnswerCallbackQuery(ctx, &bot.AnswerCallbackQueryParams{CallbackQueryID: cq.ID, Text: text})
		}()
	}
	kind, rest, _ := strings.Cut(cq.Data, ":")
	names := a.getCtx(mid)
	switch kind {
	case "p": // folder picked: clear the chat, show it
		i, err := strconv.Atoi(rest)
		if err != nil || i < 1 || i >= len(names) {
			ack("Expired. Send /projects again.")
			return
		}
		ack("")
		go a.pickFolder(names[i])
	case "u", "h": // up one folder / all projects
		if len(names) < 1 {
			ack("Expired. Send /projects again.")
			return
		}
		ack("")
		up := ""
		if kind == "u" {
			if up = path.Dir(names[0]); up == "." {
				up = ""
			}
		}
		go a.pickFolder(up)
	case "r", "s": // open Claude here: new conversation (/clear) / close it
		if len(names) < 1 || names[0] == "" {
			ack("Expired. Send /projects again.")
			return
		}
		a.dropButtons(mid)
		ack("")
		if kind == "r" {
			go a.newInOpen(names[0])
		} else {
			go a.closeOpen(names[0])
		}
	case "c", "n", "y": // continue / new / start anyway
		if len(names) < 1 || names[0] == "" {
			ack("Expired. Send /projects again.")
			return
		}
		a.dropButtons(mid)
		a.delCtx(mid)
		ack("")
		cont := kind == "c" || (kind == "y" && rest == "c")
		go a.openProject(names[0], cont, kind == "y")
	case "x":
		a.dropButtons(mid)
		a.delCtx(mid)
		ack("Cancelled")
	case "k":
		f := strings.Split(rest, ":")
		if len(f) != 3 {
			ack("")
			return
		}
		sid, _ := strconv.Atoi(f[1])
		seq, _ := strconv.Atoi(f[2])
		ack(a.pressKey(f[0], sid, seq, mid))
	default:
		ack("")
	}
}

func (a *App) setCtx(id int, names []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.msgCtx) > 500 {
		a.msgCtx = map[int][]string{}
	}
	a.msgCtx[id] = names
}

func (a *App) getCtx(id int) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.msgCtx[id]
}

func (a *App) delCtx(id int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.msgCtx, id)
}

// --- keyboards

func kb(rows [][]models.InlineKeyboardButton) models.ReplyMarkup {
	return &models.InlineKeyboardMarkup{InlineKeyboard: rows}
}

// keysKB: key buttons for session sid (0 = the active one); seq 0 never expires.
func keysKB(layout [][]string, sid, seq int) models.ReplyMarkup {
	var rows [][]models.InlineKeyboardButton
	for _, r := range layout {
		var row []models.InlineKeyboardButton
		for _, k := range r {
			row = append(row, models.InlineKeyboardButton{
				Text: keyLabels[k], CallbackData: fmt.Sprintf("k:%s:%d:%d", k, sid, seq)})
		}
		rows = append(rows, row)
	}
	return kb(rows)
}

var needsLayout = [][]string{{"1", "2", "3"}, {"up", "down"}, {"esc", "enter"}}

// --- sending (all chat messages go through one queue, about 1 per second)

func (a *App) chat() int64 { return a.owner.Load() }

// send posts an HTML message and waits for its id.
func (a *App) send(html string, markup models.ReplyMarkup) (int, error) {
	var id int
	err := a.q.do(func(ctx context.Context, b *bot.Bot) error {
		m, err := b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: a.chat(), Text: html, ParseMode: models.ParseModeHTML, ReplyMarkup: markup,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()},
		})
		if err == nil {
			id = m.ID
		}
		return err
	})
	return id, err
}

// post queues an HTML message without waiting.
func (a *App) post(html string, markup models.ReplyMarkup) {
	a.q.push(&job{fn: func(ctx context.Context, b *bot.Bot) error {
		_, err := b.SendMessage(ctx, &bot.SendMessageParams{
			ChatID: a.chat(), Text: html, ParseMode: models.ParseModeHTML, ReplyMarkup: markup,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()},
		})
		return err
	}})
}

// goOffline sends "🔴 Offline" (waiting up to 5 s), then clears the chat
// above it in the background. The channel closes when the clearing is done.
func (a *App) goOffline() chan struct{} {
	cleared := make(chan struct{})
	if a.owner.Load() == 0 {
		close(cleared)
		return cleared
	}
	sent := make(chan int, 1)
	go func() { id, _ := a.send("🔴 Offline", nil); sent <- id }()
	select {
	case id := <-sent:
		if id != 0 {
			go func() { a.clearChat(id); close(cleared) }()
			return cleared
		}
	case <-time.After(5 * time.Second):
	}
	close(cleared)
	return cleared
}

// edit replaces a message's text; queued edits of the same message are merged.
func (a *App) edit(id int, html string, markup models.ReplyMarkup) {
	a.q.push(&job{key: "edit:" + strconv.Itoa(id), fn: func(ctx context.Context, b *bot.Bot) error {
		_, err := b.EditMessageText(ctx, &bot.EditMessageTextParams{
			ChatID: a.chat(), MessageID: id, Text: html, ParseMode: models.ParseModeHTML, ReplyMarkup: markup,
			LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: bot.True()},
		})
		if err != nil && strings.Contains(err.Error(), "message is not modified") {
			return nil
		}
		return err
	}})
}

// typing shows "typing…" in the chat for about 5 seconds.
func (a *App) typing() {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a.bot.SendChatAction(ctx, &bot.SendChatActionParams{ChatID: a.chat(), Action: models.ChatActionTyping})
	}()
}

func (a *App) dropButtons(id int) {
	a.q.push(&job{fn: func(ctx context.Context, b *bot.Bot) error {
		_, err := b.EditMessageReplyMarkup(ctx, &bot.EditMessageReplyMarkupParams{
			ChatID: a.chat(), MessageID: id,
			ReplyMarkup: &models.InlineKeyboardMarkup{InlineKeyboard: [][]models.InlineKeyboardButton{}},
		})
		if err != nil && strings.Contains(err.Error(), "message is not modified") {
			return nil
		}
		return err
	}})
}

func (a *App) sendFile(name, content, caption string) {
	a.q.push(&job{fn: func(ctx context.Context, b *bot.Bot) error {
		_, err := b.SendDocument(ctx, &bot.SendDocumentParams{
			ChatID:   a.chat(),
			Document: &models.InputFileUpload{Filename: name, Data: strings.NewReader(content)},
			Caption:  caption, ParseMode: models.ParseModeHTML,
		})
		return err
	}})
}

type job struct {
	key  string // non-empty: a later job with the same key replaces this one while queued
	fn   func(ctx context.Context, b *bot.Bot) error
	done chan error
}

type sendQueue struct {
	mu   sync.Mutex
	cond *sync.Cond
	jobs []*job
}

func newSendQueue() *sendQueue {
	q := &sendQueue{}
	q.cond = sync.NewCond(&q.mu)
	return q
}

func (q *sendQueue) push(j *job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if j.key != "" {
		for _, o := range q.jobs {
			if o.key == j.key {
				o.fn = j.fn
				return
			}
		}
	}
	q.jobs = append(q.jobs, j)
	q.cond.Signal()
}

func (q *sendQueue) do(fn func(ctx context.Context, b *bot.Bot) error) error {
	j := &job{fn: fn, done: make(chan error, 1)}
	q.push(j)
	return <-j.done
}

func (q *sendQueue) run(b *bot.Bot) {
	for {
		q.mu.Lock()
		for len(q.jobs) == 0 {
			q.cond.Wait()
		}
		j := q.jobs[0]
		q.jobs = q.jobs[1:]
		fn := j.fn
		q.mu.Unlock()

		var err error
		for try := 0; try < 4; try++ {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			err = fn(ctx, b)
			cancel()
			var tm *bot.TooManyRequestsError
			if errors.As(err, &tm) {
				time.Sleep(time.Duration(tm.RetryAfter+1) * time.Second)
				continue
			}
			break
		}
		if err != nil {
			log.Printf("send: %v", err)
		}
		if j.done != nil {
			j.done <- err
		}
		time.Sleep(time.Second)
	}
}

// --- desktop

func notify(title, body string) {
	safe := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	args := []string{"--app-name=pocketdeskmkd", safe.Replace(title)}
	if body != "" {
		args = append(args, safe.Replace(body))
	}
	cmd := exec.Command("notify-send", args...)
	if err := cmd.Start(); err == nil {
		go cmd.Wait()
	}
}

func showError(msg string) {
	exec.Command("zenity", "--error", "--no-markup", "--title=pocketdeskmkd", "--text", msg).Run()
}

func kb2(t1, d1, t2, d2 string) models.ReplyMarkup {
	return kb([][]models.InlineKeyboardButton{{{Text: t1, CallbackData: d1}, {Text: t2, CallbackData: d2}}})
}

func isStart(text string) bool {
	f := strings.Fields(text)
	if len(f) == 0 {
		return false
	}
	cmd, _, _ := strings.Cut(f[0], "@")
	return cmd == "/start"
}

// showWelcome is shown once, right after setup, when the bot is online.
func (a *App) showWelcome() {
	bot := "your bot"
	if a.botName != "" {
		bot = "@" + a.botName
	}
	text := "pocketdeskmkd is online.\n\n"
	if a.owner.Load() == 0 {
		text += "On your phone: open Telegram, find " + bot + " and send /start. Then click Allow on this computer.\n\n"
	} else {
		text += "On your phone: send /start to " + bot + " once, so it can message you.\n\n"
	}
	text += "To stop it: the orange >_ icon in the top bar → Stop pocketdeskmkd.\n" +
		"To start it again: the pocketdeskmkd icon in the app menu or on the Desktop."
	exec.Command("zenity", "--info", "--no-markup", "--title=pocketdeskmkd", "--width=420", "--text", text).Run()
}

// setCommands fills Telegram's "/" menu in the bot chat.
func (a *App) setCommands() {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := a.bot.SetMyCommands(ctx, &bot.SetMyCommandsParams{Commands: []models.BotCommand{
		{Command: "projects", Description: "Pick a project folder"},
		{Command: "clear", Description: "Clear this chat"},
		{Command: "screen", Description: "Snapshot of Claude's screen"},
		{Command: "keys", Description: "Key buttons (Enter, Esc, arrows…)"},
		{Command: "stop", Description: "Close Claude in the active project"},
	}})
	if err != nil {
		log.Printf("setMyCommands: %v", err)
	}
}
