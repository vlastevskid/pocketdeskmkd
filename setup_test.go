package main

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCheckToken(t *testing.T) {
	const good = "123456789:AAHabcdefghijklmnopqrstuvwxyz0123"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bot"+good+"/getMe" {
			w.Write([]byte(`{"ok":true,"result":{"id":1,"is_bot":true,"username":"my_test_bot"}}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		w.Write([]byte(`{"ok":false,"error_code":401,"description":"Unauthorized"}`))
	}))
	defer srv.Close()
	old := telegramURL
	telegramURL = srv.URL
	defer func() { telegramURL = old }()

	if !tokenRe.MatchString(good) || tokenRe.MatchString("hello") || tokenRe.MatchString(good+" x") {
		t.Fatal("tokenRe")
	}
	if name, err := checkToken(good); err != nil || name != "my_test_bot" {
		t.Fatalf("good token: %q %v", name, err)
	}
	bad := "123456789:AAHzzzzzzzzzzzzzzzzzzzzzzzzzzzzzzz"
	if _, err := checkToken(bad); err == nil || strings.Contains(err.Error(), bad) {
		t.Fatalf("bad token: %v", err)
	}
	srv.Close() // unreachable: the error must not leak the token from the URL
	if _, err := checkToken(good); err == nil || strings.Contains(err.Error(), good) {
		t.Fatalf("unreachable: %v", err)
	}
}

func TestTrayIcon(t *testing.T) {
	img, err := png.Decode(bytes.NewReader(trayIcon()))
	if err != nil || img.Bounds().Dx() != 256 || img.Bounds().Dy() != 256 {
		t.Fatalf("icon: %v %v", err, img)
	}
}
