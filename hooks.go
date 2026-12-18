package main

import (
	"encoding/json"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// hookEvent is the part of Claude's hook JSON the app uses.
type hookEvent struct {
	Event                string          `json:"hook_event_name"`
	Session              string          `json:"pd_session"`
	TranscriptPath       string          `json:"transcript_path"`
	NotificationType     string          `json:"notification_type"`
	Message              string          `json:"message"`
	LastAssistantMessage string          `json:"last_assistant_message"`
	ToolName             string          `json:"tool_name"`
	ToolInput            json.RawMessage `json:"tool_input"`
}

// shownTools are the tools whose start is shown in the chat (PreToolUse matcher).
const shownTools = "Bash|Write|Edit|MultiEdit|NotebookEdit|Agent|Task"

// writeHooks writes the settings file passed to claude with --settings.
func writeHooks(path, self string) error {
	h := map[string]any{"type": "command", "command": shellQuote(self) + " hook", "timeout": 5}
	grp := []any{map[string]any{"hooks": []any{h}}}
	tools := []any{map[string]any{"matcher": shownTools, "hooks": []any{h}}}
	data, err := json.MarshalIndent(map[string]any{"hooks": map[string]any{
		"SessionStart": grp, "Notification": grp, "Stop": grp, "PreToolUse": tools,
	}}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o600)
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// listenHooks receives hook events on a unix socket (its folder is 0700) and
// hands them, in order, to handle.
func listenHooks(path string, handle func(hookEvent)) (net.Listener, error) {
	os.Remove(path)
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	os.Chmod(path, 0o600)
	events := make(chan hookEvent, 64)
	go func() {
		for ev := range events {
			handle(ev)
		}
	}()
	go func() {
		defer close(events)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.SetDeadline(time.Now().Add(3 * time.Second))
			var ev hookEvent
			err = json.NewDecoder(io.LimitReader(c, 4<<20)).Decode(&ev)
			c.Close()
			if err != nil {
				log.Printf("hook: bad event: %v", err)
				continue
			}
			events <- ev
		}
	}()
	return ln, nil
}

// runHook is `pocketdeskmkd hook`: Claude runs it for each hook event. It
// forwards the event to the app and always exits 0 within 2 s, printing nothing.
func runHook() {
	time.AfterFunc(2*time.Second, func() { os.Exit(0) })
	data, _ := io.ReadAll(io.LimitReader(os.Stdin, 4<<20))
	var m map[string]any
	if json.Unmarshal(data, &m) != nil {
		return
	}
	sess, rt := os.Getenv("PD_SESSION"), os.Getenv("XDG_RUNTIME_DIR")
	if sess == "" || rt == "" {
		return
	}
	m["pd_session"] = sess
	c, err := net.DialTimeout("unix", filepath.Join(rt, "pocketdeskmkd", "hook.sock"), time.Second)
	if err != nil {
		return
	}
	c.SetDeadline(time.Now().Add(time.Second))
	json.NewEncoder(c).Encode(m)
	c.Close()
}
