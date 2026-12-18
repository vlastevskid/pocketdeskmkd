package main

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/go-telegram/bot/models"
)

func TestAllowed(t *testing.T) {
	const owner, start = 111, 1000
	msg := func(from, chat int64, typ models.ChatType, date int) *models.Update {
		return &models.Update{Message: &models.Message{
			From: &models.User{ID: from}, Chat: models.Chat{ID: chat, Type: typ}, Date: date}}
	}
	cb := func(from, chat int64, typ models.ChatType, date int) *models.Update {
		return &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: from},
			Message: models.MaybeInaccessibleMessage{Message: &models.Message{
				Chat: models.Chat{ID: chat, Type: typ}, Date: date}}}}
	}
	cases := []struct {
		name  string
		u     *models.Update
		owner int64
		want  bool
	}{
		{"owner private", msg(owner, owner, models.ChatTypePrivate, start), owner, true},
		{"owner newer", msg(owner, owner, models.ChatTypePrivate, start+5), owner, true},
		{"older than start", msg(owner, owner, models.ChatTypePrivate, start-1), owner, false},
		{"stranger", msg(222, 222, models.ChatTypePrivate, start), owner, false},
		{"owner in group", msg(owner, -5, models.ChatTypeGroup, start), owner, false},
		{"owner, other chat id", msg(owner, 333, models.ChatTypePrivate, start), owner, false},
		{"no from", &models.Update{Message: &models.Message{Chat: models.Chat{ID: owner, Type: models.ChatTypePrivate}, Date: start}}, owner, false},
		{"not linked", msg(owner, owner, models.ChatTypePrivate, start), 0, false},
		{"button owner", cb(owner, owner, models.ChatTypePrivate, start), owner, true},
		{"button on old message", cb(owner, owner, models.ChatTypePrivate, start-10), owner, false},
		{"button stranger", cb(222, owner, models.ChatTypePrivate, start), owner, false},
		{"button inaccessible", &models.Update{CallbackQuery: &models.CallbackQuery{From: models.User{ID: owner}}}, owner, false},
		{"other update", &models.Update{}, owner, false},
	}
	for _, c := range cases {
		if got := allowed(c.u, c.owner, start); got != c.want {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
		}
	}
}

func TestStripPasteMarkers(t *testing.T) {
	cases := map[string]string{
		"hello":                              "hello",
		"a\x1b[200~b\x1b[201~c":              "abc",
		"\x1b[201~\x1b[201~rm -rf":           "rm -rf",
		"\x1b[20\x1b[201~1~ nested":          " nested",
		"\x1b[2\x1b[20\x1b[201~0~01~ deeper": " deeper",
		"keep \x1b[A other escapes":          "keep \x1b[A other escapes",
	}
	for in, want := range cases {
		got := stripPasteMarkers(in)
		if got != want {
			t.Errorf("strip(%q) = %q, want %q", in, got, want)
		}
		if strings.Contains(got, pasteEnd) || strings.Contains(got, pasteStart) {
			t.Errorf("strip(%q) still has a marker", in)
		}
	}
}

func TestExtractAnswer(t *testing.T) {
	f, err := os.Open("testdata/transcript.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := extractAnswer(f)
	if err != nil {
		t.Fatal(err)
	}
	want := "I'll create it.\n\nDone:\n\n```go\nfmt.Println(\"<hi>\")\n```"
	if got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
	if empty, _ := extractAnswer(strings.NewReader("")); empty != "" {
		t.Errorf("empty transcript gave %q", empty)
	}
}

var tags = regexp.MustCompile(`</?(pre|b)>`)

// visible is what Telegram shows for our HTML.
func visible(html string) string {
	s := tags.ReplaceAllString(html, "")
	return strings.NewReplacer("&lt;", "<", "&gt;", ">", "&amp;", "&").Replace(s)
}

func TestSplitMessage(t *testing.T) {
	parts := splitMessage("Here:\n```go\nif a < b && c > d {}\n```\nbye", 4096)
	if len(parts) != 1 || parts[0] != "Here:\n<pre>if a &lt; b &amp;&amp; c &gt; d {}</pre>\nbye" {
		t.Fatalf("short: %q", parts)
	}

	var b strings.Builder
	for i := 0; i < 400; i++ {
		b.WriteString("line of plain text with <tags> & stuff 😀\n")
		if i%50 == 0 {
			b.WriteString("```\n")
			for j := 0; j < 30; j++ {
				b.WriteString("code line 😀 <x>\n")
			}
			b.WriteString("```\n")
		}
	}
	b.WriteString(strings.Repeat("x", 9000)) // one line longer than a message
	md := b.String()
	for _, limit := range []int{4096, 500, 50} {
		parts := splitMessage(md, limit)
		if len(parts) < 2 {
			t.Fatalf("limit %d: not split", limit)
		}
		var all strings.Builder
		for i, p := range parts {
			if u := units(visible(p)); u > limit {
				t.Errorf("limit %d: part %d has %d characters", limit, i, u)
			}
			if strings.Count(p, "<pre>") != strings.Count(p, "</pre>") {
				t.Errorf("limit %d: part %d has unbalanced <pre>", limit, i)
			}
			all.WriteString(visible(p))
		}
		// Nothing lost: same non-space characters (fences dropped).
		strip := func(s string) string {
			s = strings.ReplaceAll(s, "```", "")
			return strings.Join(strings.Fields(s), "")
		}
		if strip(all.String()) != strip(md) {
			t.Errorf("limit %d: text changed by splitting", limit)
		}
	}
}

func TestFormatStep(t *testing.T) {
	dir := "/home/me/proj"
	st, ok := formatStep(dir, "Bash", []byte(`{"command":"npm test > out.txt","description":"Run tests","run_in_background":true}`))
	if !ok || st.html != "<b>💻 Run tests · in background</b>\n<pre>npm test &gt; out.txt</pre>" {
		t.Errorf("bash: %v %q", ok, st.html)
	}
	st, ok = formatStep(dir, "Edit", []byte(`{"file_path":"/home/me/proj/src/a.go","old_string":"x","new_string":"if a < b {}"}`))
	if !ok || st.html != "<b>✏️ Edit src/a.go</b>\n<pre>if a &lt; b {}</pre>" {
		t.Errorf("edit: %v %q", ok, st.html)
	}
	long := strings.Repeat("line\n", 40)
	st, _ = formatStep(dir, "Write", []byte(`{"file_path":"/elsewhere/b.txt","content":`+strconv.Quote(long)+`}`))
	if !strings.HasPrefix(st.html, "<b>📝 Write /elsewhere/b.txt</b>") || strings.Count(st.html, "line") != 15 || !strings.Contains(st.html, "…") {
		t.Errorf("write preview: %q", st.html)
	}
	if st.units != units(visible(st.html)) {
		t.Errorf("units %d, visible %d", st.units, units(visible(st.html)))
	}
	if _, ok := formatStep(dir, "Read", []byte(`{"file_path":"/x"}`)); ok {
		t.Errorf("Read should not be shown")
	}
}

func TestScreenOptions(t *testing.T) {
	screen := []string{
		"❯ Make a plan:",
		"  1. Install Go",
		"  2. Write code",
		"────────────────────────────────────────",
		" Bash command",
		" touch spike_test.txt",
		"╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌╌",
		" Do you want to proceed?",
		" ❯ 1. Yes",
		"   2. Yes, and always allow access to",
		"      /tmp/proj from this project",
		"   3. No",
		" tab to amend · esc to cancel",
		"",
	}
	got := strings.Join(screenOptions(screen), "|")
	if got != "❯ 1. Yes|2. Yes, and always allow access to|3. No" {
		t.Errorf("got %q", got)
	}
	if opts := screenOptions([]string{" ❯ No, exit", "   Yes, I trust this folder"}); len(opts) != 0 {
		t.Errorf("no numbers: got %q", opts)
	}
}
