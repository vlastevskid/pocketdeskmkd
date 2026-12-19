package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

var tokenRe = regexp.MustCompile(`^[0-9]{5,}:[A-Za-z0-9_-]{30,}$`)

var errCancelled = errors.New("setup cancelled")

// setup asks for the bot token and the projects folder in dialogs and writes
// config.json. It runs on the first start and after Telegram rejects the token.
// old may be nil; its projects folder and owner are kept.
func setup(cfgPath string, old *Config) (botName string, err error) {
	token, botName, err := askToken()
	if err != nil {
		return "", err
	}
	start := ""
	if old != nil {
		start = old.ProjectsDir
	}
	dir, err := askFolder(start)
	if err != nil {
		return "", err
	}
	c := &Config{BotToken: token, ProjectsDir: dir}
	if old != nil {
		c.OwnerID, c.Cols, c.Rows = old.OwnerID, old.Cols, old.Rows
	}
	if err := saveConfig(cfgPath, c); err != nil {
		return "", err
	}
	return botName, nil
}

// askToken asks for a bot token until Telegram accepts one (or Cancel).
func askToken() (token, botName string, err error) {
	text := "Paste your bot token.\n\n" +
		"No bot yet? In Telegram open @BotFather, send /newbot and follow the steps.\n" +
		"BotFather replies with a token like 123456789:AAH…\n\n" +
		"Tip: also send /setjoingroups to BotFather and choose Disable."
	for {
		out, err := exec.Command("zenity", "--entry", "--no-markup", "--title=pocketdeskmkd: bot token",
			"--width=460", "--hide-text", "--text", text).Output()
		if err != nil {
			return "", "", errCancelled
		}
		token = strings.TrimSpace(string(out))
		if !tokenRe.MatchString(token) {
			showError("That doesn't look like a bot token. It should look like 123456789:AAH… (copy it whole from BotFather).")
			continue
		}
		if botName, err = checkToken(token); err != nil {
			showError(err.Error())
			continue
		}
		return token, botName, nil
	}
}

// askFolder asks for the projects folder, starting at start (or home).
func askFolder(start string) (string, error) {
	if start == "" {
		start, _ = os.UserHomeDir()
	}
	for {
		out, err := exec.Command("zenity", "--file-selection", "--directory",
			"--title=Pick the folder that holds your projects (each subfolder is one project)",
			"--filename="+start+"/").Output()
		if err != nil {
			return "", errCancelled
		}
		dir := strings.TrimSpace(string(out))
		if fi, err := os.Stat(dir); err != nil || !fi.IsDir() || !filepath.IsAbs(dir) {
			showError("Pick a folder.")
			continue
		}
		return dir, nil
	}
}

// checkToken asks Telegram who the bot is. Errors never contain the token.
func checkToken(token string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", telegramURL+"/bot"+token+"/getMe", nil)
	if err != nil {
		return "", errors.New("could not check the token")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) { // the URL holds the token: drop it
			err = ue.Err
		}
		return "", fmt.Errorf("Can't reach Telegram: %v\n\nCheck the internet connection and try again.", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound {
		return "", errors.New("Telegram doesn't know this token. Copy it again from BotFather (or send /token there).")
	}
	var r struct {
		OK     bool `json:"ok"`
		Result struct {
			Username string `json:"username"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil || !r.OK || r.Result.Username == "" {
		return "", fmt.Errorf("Telegram gave an unexpected answer (HTTP %d). Try again.", resp.StatusCode)
	}
	return r.Result.Username, nil
}
