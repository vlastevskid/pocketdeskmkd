package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Photos and files sent to the bot are saved in the uploads folder (outside
// the projects, so nothing lands in a repo) and typed into Claude as paths
// together with the caption. Claude is started with --add-dir for that
// folder, so it can read them without asking. Files go after 7 days.

const (
	maxUpload  = 20 << 20 // the Bot API serves files up to 20 MB
	uploadKeep = 7 * 24 * time.Hour
	albumWait  = 1500 * time.Millisecond // photos sent together arrive as separate messages
)

// uploadsDir is ~/.cache/pocketdeskmkd/uploads (mode 0700).
func uploadsDir() (string, error) {
	c, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	d := filepath.Join(c, "pocketdeskmkd", "uploads")
	if err := os.MkdirAll(d, 0o700); err != nil {
		return "", err
	}
	return d, os.Chmod(d, 0o700)
}

// cleanUploads deletes uploads older than uploadKeep.
func cleanUploads(dir string) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > uploadKeep {
			os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// upload is one photo or file in a message.
type upload struct {
	fileID string
	name   string // file name from Telegram ("" for photos)
	size   int64
	photo  bool
}

// album collects the messages of one media group.
type album struct {
	files   []upload
	caption string
	timer   *time.Timer
}

type albums struct {
	mu sync.Mutex
	m  map[string]*album
}

// fileOf returns the photo (largest size) or document in m.
func fileOf(m *models.Message) (upload, bool) {
	if n := len(m.Photo); n > 0 {
		p := m.Photo[n-1]
		return upload{fileID: p.FileID, size: int64(p.FileSize), photo: true}, true
	}
	if d := m.Document; d != nil {
		return upload{fileID: d.FileID, name: d.FileName, size: d.FileSize}, true
	}
	return upload{}, false
}

// onUpload handles a photo or file message. Albums are collected first.
func (a *App) onUpload(m *models.Message, f upload) {
	if m.MediaGroupID == "" {
		go a.handleUploads([]upload{f}, m.Caption)
		return
	}
	a.albums.mu.Lock()
	defer a.albums.mu.Unlock()
	if a.albums.m == nil {
		a.albums.m = map[string]*album{}
	}
	g := a.albums.m[m.MediaGroupID]
	if g == nil {
		g = &album{}
		a.albums.m[m.MediaGroupID] = g
		id := m.MediaGroupID
		g.timer = time.AfterFunc(albumWait, func() {
			a.albums.mu.Lock()
			g := a.albums.m[id]
			delete(a.albums.m, id)
			a.albums.mu.Unlock()
			a.handleUploads(g.files, g.caption)
		})
	} else {
		g.timer.Reset(albumWait)
	}
	g.files = append(g.files, f)
	if m.Caption != "" {
		g.caption = m.Caption
	}
}

// handleUploads saves the files and types them into the active Claude.
func (a *App) handleUploads(files []upload, caption string) {
	if a.activeSession() == nil {
		a.post("No project open. Use /projects, then send it again.", nil)
		return
	}
	var paths []string
	for i, f := range files {
		if f.size > maxUpload {
			a.post(fmt.Sprintf("Too big: Telegram lets bots download files up to 20 MB (this one is %d MB).", f.size>>20), nil)
			continue
		}
		p, err := a.saveUpload(f, i+1)
		if err != nil {
			log.Printf("upload: %v", err)
			a.post("Could not download the file: "+esc(err.Error()), nil)
			continue
		}
		paths = append(paths, p)
	}
	if len(paths) == 0 {
		return
	}
	a.typePrompt(uploadPrompt(caption, paths))
}

// uploadPrompt is what Claude gets: the caption, then the file paths.
func uploadPrompt(caption string, paths []string) string {
	text := strings.TrimSpace(caption)
	if text == "" {
		if len(paths) == 1 {
			text = "Have a look at this file."
		} else {
			text = "Have a look at these files."
		}
	}
	var b strings.Builder
	b.WriteString(text)
	b.WriteString("\n")
	for _, p := range paths {
		b.WriteString("\nAttached: " + p)
	}
	return b.String()
}

// saveUpload downloads a file into the uploads folder and returns its path.
func (a *App) saveUpload(f upload, n int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tf, err := a.bot.GetFile(ctx, &bot.GetFileParams{FileID: f.fileID})
	if err != nil {
		return "", err
	}
	if tf.FileSize > maxUpload {
		return "", errors.New("over 20 MB")
	}
	name := uploadName(f, tf.FilePath, n, time.Now())
	dst := filepath.Join(a.uploads, name)

	req, err := http.NewRequestWithContext(ctx, "GET", a.bot.FileDownloadLink(tf), nil)
	if err != nil {
		return "", errors.New("bad download link")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // the URL holds the token: drop it
			err = ue.Err
		}
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("Telegram answered HTTP %d", resp.StatusCode)
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, io.LimitReader(resp.Body, maxUpload+1))
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(dst)
		return "", err
	}
	return dst, nil
}

// uploadName: "20261219-101530-1-screenshot.png" (time, number in an album,
// then the sent file name, or "photo" plus Telegram's extension). Only safe
// characters are kept.
func uploadName(f upload, telegramPath string, n int, t time.Time) string {
	base := f.name
	if base == "" {
		base = "photo" + path.Ext(telegramPath)
		if !f.photo {
			base = "file" + path.Ext(telegramPath)
		}
	}
	base = filepath.Base(base)
	var b strings.Builder
	for _, r := range base {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('_')
		}
	}
	safe := strings.TrimLeft(b.String(), ".")
	if safe == "" {
		safe = "file"
	}
	if len(safe) > 80 {
		ext := path.Ext(safe)
		if len(ext) > 10 {
			ext = ""
		}
		safe = safe[:80-len(ext)] + ext
	}
	return fmt.Sprintf("%s-%d-%s", t.Format("20060102-150405"), n, safe)
}
