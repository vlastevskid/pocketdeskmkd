package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/go-telegram/bot"
)

func testRoot(t *testing.T) (*App, string) {
	t.Helper()
	base := t.TempDir()
	root := filepath.Join(base, "projects")
	for _, d := range []string{"shop/api", "shop/web", "blog", ".secret", "shop/.git"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.MkdirAll(filepath.Join(base, "outside"), 0o755)
	os.WriteFile(filepath.Join(root, "notes.md"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "shop", "README.md"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "shop", ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644)
	os.Symlink(filepath.Join(base, "outside"), filepath.Join(root, "escape"))
	os.Symlink(filepath.Join(root, "shop", "api"), filepath.Join(root, "api-link"))
	real, _ := filepath.EvalSymlinks(root)
	return &App{cfg: &Config{projectsReal: real}, sessions: map[string]*Session{}}, real
}

func TestProjectDir(t *testing.T) {
	a, root := testRoot(t)
	for rel, want := range map[string]string{
		"shop":     filepath.Join(root, "shop"),
		"shop/api": filepath.Join(root, "shop", "api"),
		"api-link": filepath.Join(root, "shop", "api"), // symlink inside: allowed
	} {
		if got, err := a.projectDir(rel); err != nil || got != want {
			t.Errorf("projectDir(%q) = %q, %v; want %q", rel, got, err, want)
		}
	}
	for _, rel := range []string{"", ".", "..", "../outside", "escape", ".secret", "shop/.git",
		"shop/../blog", "/etc", "shop/", "notes.md", "missing"} {
		if got, err := a.projectDir(rel); err == nil {
			t.Errorf("projectDir(%q) = %q, want an error", rel, got)
		}
	}
}

func TestFolderEntries(t *testing.T) {
	a, _ := testRoot(t)
	dirs, files, hidden, err := a.folderEntries("")
	if err != nil || !reflect.DeepEqual(dirs, []string{"api-link", "blog", "shop"}) ||
		!reflect.DeepEqual(files, []string{"escape", "notes.md"}) || hidden != 1 {
		t.Fatalf("root: %v %v %d %v", dirs, files, hidden, err)
	}
	dirs, files, hidden, err = a.folderEntries("shop")
	if err != nil || !reflect.DeepEqual(dirs, []string{"shop/api", "shop/web"}) ||
		!reflect.DeepEqual(files, []string{"README.md"}) || hidden != 1 {
		t.Fatalf("shop: %v %v %d %v", dirs, files, hidden, err)
	}
	if _, _, _, err := a.folderEntries("../outside"); err == nil {
		t.Fatal("outside listed")
	}
	if b := gitBranch(filepath.Join(a.cfg.projectsReal, "shop")); b != "main" {
		t.Fatalf("branch %q", b)
	}
}

func TestListing(t *testing.T) {
	got := listing([]string{"shop/api"}, []string{"a<b>.go"}, 2)
	want := "📁 api/\n📄 a&lt;b&gt;.go\n<i>2 hidden</i>"
	if got != want {
		t.Fatalf("got %q", got)
	}
	var many []string
	for i := 0; i < maxListed+5; i++ {
		many = append(many, "f")
	}
	if !strings.Contains(listing(nil, many, 0), "… and 5 more") {
		t.Fatal("no 'more'")
	}
	if listing(nil, nil, 0) != "<i>(empty)</i>" {
		t.Fatal("empty")
	}
}

func TestHasHistory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	enc := filepath.Join(home, ".claude", "projects", "-home-me-My-projects-shop-com")
	os.MkdirAll(enc, 0o755)
	if hasHistory("/home/me/My projects/shop.com") {
		t.Fatal("history without a .jsonl")
	}
	os.WriteFile(filepath.Join(enc, "abc.jsonl"), []byte("{}"), 0o644)
	if !hasHistory("/home/me/My projects/shop.com") || hasHistory("/home/me/other") {
		t.Fatal("hasHistory")
	}
}

// fakeDeletes is a Telegram server that records deleteMessages / deleteMessage
// calls. Messages below tooOld can't be deleted.
type fakeDeletes struct {
	mu      sync.Mutex
	batches [][]int
	singles []int
	tooOld  int
	calls   []string // method names in order
	texts   []string // sendMessage text
	marks   []string // sendMessage reply_markup
}

func (f *fakeDeletes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	r.ParseMultipartForm(1 << 20)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, r.URL.Path[strings.LastIndexByte(r.URL.Path, '/')+1:])
	if strings.HasSuffix(r.URL.Path, "/sendMessage") {
		f.texts = append(f.texts, r.FormValue("text"))
		f.marks = append(f.marks, r.FormValue("reply_markup"))
		w.Write([]byte(`{"ok":true,"result":{"message_id":300,"date":1,"chat":{"id":42,"type":"private"}}}`))
		return
	}
	fail := func() {
		w.WriteHeader(400)
		w.Write([]byte(`{"ok":false,"error_code":400,"description":"Bad Request: message can't be deleted"}`))
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/deleteMessages"):
		var ids []int
		json.Unmarshal([]byte(r.FormValue("message_ids")), &ids)
		if len(ids) == 0 {
			var p struct {
				MessageIDs []int `json:"message_ids"`
			}
			json.Unmarshal(body, &p)
			ids = p.MessageIDs
		}
		f.batches = append(f.batches, ids)
		for _, id := range ids {
			if id < f.tooOld {
				fail()
				return
			}
		}
	case strings.HasSuffix(r.URL.Path, "/deleteMessage"):
		var id int
		json.Unmarshal([]byte(r.FormValue("message_id")), &id)
		f.singles = append(f.singles, id)
		if id < f.tooOld {
			fail()
			return
		}
	}
	w.Write([]byte(`{"ok":true,"result":true}`))
}

func testClearApp(t *testing.T, f *fakeDeletes) *App {
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	b, err := bot.New("1:x", bot.WithServerURL(srv.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{q: newSendQueue(), bot: b, msgCtx: map[int][]string{}, sessions: map[string]*Session{}}
	a.owner.Store(42)
	go a.q.run(b)
	return a
}

func span(ids []int) [2]int { return [2]int{ids[0], ids[len(ids)-1]} }

func TestClearChat(t *testing.T) {
	f := &fakeDeletes{}
	a := testClearApp(t, f)
	a.clearChat(251) // 251 is the new message: kept
	var got [][2]int
	for _, b := range f.batches {
		got = append(got, span(b))
	}
	if want := [][2]int{{250, 151}, {150, 51}, {50, 1}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("first clear: %v, want %v", got, want)
	}
	// The next clear only goes back to what was already cleared.
	f.batches = nil
	a.clearChat(261)
	if len(f.batches) != 1 || span(f.batches[0]) != [2]int{260, 251} {
		t.Fatalf("second clear: %v", f.batches)
	}
}

func TestClearChatTooOld(t *testing.T) {
	f := &fakeDeletes{tooOld: 120}
	a := testClearApp(t, f)
	a.clearChat(251)
	// 250-151 goes in one batch; 150-51 fails, so 150..120 one by one, stop at 119.
	if len(f.batches) != 2 || span(f.batches[1]) != [2]int{150, 51} {
		t.Fatalf("batches: %v", f.batches)
	}
	if n := len(f.singles); n != 32 || f.singles[0] != 150 || f.singles[n-1] != 119 {
		t.Fatalf("singles: %v", f.singles)
	}
}

func TestPickFolder(t *testing.T) {
	f := &fakeDeletes{}
	a := testClearApp(t, f)
	b, root := testRoot(t)
	a.cfg = b.cfg
	t.Setenv("HOME", t.TempDir()) // no saved conversations
	a.setCtx(150, []string{"old"})
	a.pickFolder("shop") // the fake server gives the new message id 300
	if len(f.calls) != 4 || f.calls[0] != "sendMessage" || f.calls[1] != "deleteMessages" {
		t.Fatalf("calls: %v (want the folder sent first, then the chat above it cleared)", f.calls)
	}
	if b := f.batches[0]; b[0] != 299 {
		t.Fatalf("first deleted id %d, want 299 (the new message 300 stays)", b[0])
	}
	if a.getCtx(150) != nil {
		t.Fatal("old buttons' context kept")
	}
	text, mark := f.texts[0], f.marks[0]
	for _, want := range []string{"📂 <b>shop</b>", "🌿 main", "📁 api/", "📁 web/", "📄 README.md", "1 hidden"} {
		if !strings.Contains(text, want) {
			t.Errorf("text has no %q:\n%s", want, text)
		}
	}
	for _, want := range []string{"New conversation", "📁 api", "📁 web", "⬆️ Projects"} {
		if !strings.Contains(mark, want) {
			t.Errorf("buttons have no %q: %s", want, mark)
		}
	}
	if strings.Contains(mark, "Continue last") {
		t.Errorf("Continue offered without a saved conversation: %s", mark)
	}
	if ctx := a.getCtx(300); !reflect.DeepEqual(ctx, []string{"shop", "shop/api", "shop/web"}) {
		t.Errorf("ctx %v", ctx)
	}

	// A saved conversation adds Continue; a nested folder gets Up.
	enc := []byte(filepath.Join(root, "shop", "api"))
	for i, c := range enc {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			enc[i] = '-'
		}
	}
	hist := filepath.Join(os.Getenv("HOME"), ".claude", "projects", string(enc))
	os.MkdirAll(hist, 0o755)
	os.WriteFile(filepath.Join(hist, "x.jsonl"), []byte("{}"), 0o644)
	a.pickFolder("shop/api")
	mark = f.marks[len(f.marks)-1]
	for _, want := range []string{"Continue last conversation", "⬆️ Up", "🏠 Projects"} {
		if !strings.Contains(mark, want) {
			t.Errorf("nested buttons have no %q: %s", want, mark)
		}
	}
}

func TestStopClears(t *testing.T) {
	f := &fakeDeletes{}
	a := testClearApp(t, f)
	a.cmdStop() // no project open: still sends a line, then clears above it
	if len(f.calls) < 2 || f.calls[0] != "sendMessage" || f.calls[1] != "deleteMessages" || f.batches[0][0] != 299 {
		t.Fatalf("calls %v batches %v", f.calls, f.batches)
	}
}

func TestOfflineClears(t *testing.T) {
	f := &fakeDeletes{}
	a := testClearApp(t, f)
	<-a.goOffline()
	if len(f.calls) < 2 || f.calls[0] != "sendMessage" || f.texts[0] != "🔴 Offline" ||
		f.calls[1] != "deleteMessages" || f.batches[0][0] != 299 {
		t.Fatalf("calls %v texts %v batches %v", f.calls, f.texts, f.batches)
	}
}
