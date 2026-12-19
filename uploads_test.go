package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func TestUploadName(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 15, 30, 0, time.UTC)
	for _, c := range []struct {
		f    upload
		tp   string
		n    int
		want string
	}{
		{upload{photo: true}, "photos/file_3.jpg", 1, "20261219-101530-1-photo.jpg"},
		{upload{name: "Screen Shot (2).png"}, "documents/file_9.png", 2, "20261219-101530-2-Screen_Shot__2_.png"},
		{upload{name: "../../etc/passwd"}, "documents/x", 1, "20261219-101530-1-passwd"},
		{upload{name: ".hidden"}, "documents/x", 1, "20261219-101530-1-hidden"},
		{upload{name: "...."}, "", 1, "20261219-101530-1-file"},
		{upload{}, "documents/file_1.pdf", 1, "20261219-101530-1-file.pdf"},
	} {
		if got := uploadName(c.f, c.tp, c.n, at); got != c.want {
			t.Errorf("uploadName(%+v) = %q, want %q", c.f, got, c.want)
		}
	}
	long := uploadName(upload{name: strings.Repeat("a", 200) + ".png"}, "", 1, at)
	if !strings.HasSuffix(long, ".png") || len(long) > 100 {
		t.Errorf("long name %q", long)
	}
}

func TestUploadPrompt(t *testing.T) {
	if got := uploadPrompt("  fix this button ", []string{"/u/a.png"}); got != "fix this button\n\nAttached: /u/a.png" {
		t.Errorf("got %q", got)
	}
	if got := uploadPrompt("", []string{"/u/a.png", "/u/b.png"}); got != "Have a look at these files.\n\nAttached: /u/a.png\nAttached: /u/b.png" {
		t.Errorf("got %q", got)
	}
}

func TestFileOf(t *testing.T) {
	m := &models.Message{Photo: []models.PhotoSize{{FileID: "small"}, {FileID: "big", FileSize: 9}}}
	if f, ok := fileOf(m); !ok || f.fileID != "big" || !f.photo {
		t.Errorf("photo: %+v", f)
	}
	m = &models.Message{Document: &models.Document{FileID: "d", FileName: "log.txt", FileSize: 5}}
	if f, ok := fileOf(m); !ok || f.fileID != "d" || f.name != "log.txt" || f.photo {
		t.Errorf("doc: %+v", f)
	}
	if _, ok := fileOf(&models.Message{Text: "hi"}); ok {
		t.Error("text taken as file")
	}
}

func TestSaveUpload(t *testing.T) {
	const token = "1:secret"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bot" + token + "/getFile":
			w.Write([]byte(`{"ok":true,"result":{"file_id":"x","file_unique_id":"u","file_size":5,"file_path":"photos/file_1.jpg"}}`))
		case "/file/bot" + token + "/photos/file_1.jpg":
			w.Write([]byte("IMAGE"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	b, err := bot.New(token, bot.WithServerURL(srv.URL), bot.WithSkipGetMe())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{bot: b, uploads: t.TempDir()}
	p, err := a.saveUpload(upload{fileID: "x", photo: true}, 1)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(p)
	fi, _ := os.Stat(p)
	if string(data) != "IMAGE" || fi.Mode().Perm() != 0o600 || !strings.HasSuffix(p, "-1-photo.jpg") {
		t.Fatalf("saved %q %q %v", p, data, fi.Mode())
	}
	srv.Close() // unreachable: the error must not contain the token
	if _, err := a.saveUpload(upload{fileID: "x", photo: true}, 2); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("err %v", err)
	}
}

func TestCleanUploads(t *testing.T) {
	d := t.TempDir()
	old, fresh := d+"/old.png", d+"/new.png"
	os.WriteFile(old, nil, 0o600)
	os.WriteFile(fresh, nil, 0o600)
	past := time.Now().Add(-8 * 24 * time.Hour)
	os.Chtimes(old, past, past)
	cleanUploads(d)
	if _, err := os.Stat(old); err == nil {
		t.Error("old upload kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("new upload removed")
	}
}

func TestAlbumIsOnePrompt(t *testing.T) {
	f := &fakeDeletes{}
	a := testClearApp(t, f)
	for i, id := range []string{"p1", "p2", "p3"} {
		m := &models.Message{MediaGroupID: "g1", Photo: []models.PhotoSize{{FileID: id}}}
		if i == 0 {
			m.Caption = "these screens"
		}
		fu, _ := fileOf(m)
		a.onUpload(m, fu)
	}
	time.Sleep(albumWait + 700*time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	// No project is open, so the album is answered once, not three times.
	if len(f.texts) != 1 || !strings.Contains(f.texts[0], "No project open") {
		t.Fatalf("texts %q", f.texts)
	}
}
