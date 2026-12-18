package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"unicode/utf8"
)

const (
	msgLimit  = 4096  // Telegram message limit (characters after entity parsing)
	fileLimit = 12000 // longer answers are sent as answer.md
)

// transcriptEntry is the part of a transcript line (JSONL) the reader uses.
// The format is Claude's internal one: keep this small.
type transcriptEntry struct {
	Type        string `json:"type"`
	IsMeta      bool   `json:"isMeta"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func readAnswer(path string) (string, error) {
	if !strings.HasSuffix(path, ".jsonl") {
		return "", errors.New("not a transcript")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return extractAnswer(f)
}

// extractAnswer walks back to the last user prompt and joins the assistant
// text that came after it.
func extractAnswer(r io.Reader) (string, error) {
	var entries []transcriptEntry
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			var e transcriptEntry
			if json.Unmarshal(line, &e) == nil && !e.IsSidechain && !e.IsMeta &&
				(e.Type == "user" || e.Type == "assistant") {
				entries = append(entries, e)
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
	}
	start := 0
	for i := len(entries) - 1; i >= 0; i-- {
		if entries[i].Type == "user" && isPrompt(entries[i].Message.Content) {
			start = i + 1
			break
		}
	}
	var parts []string
	for _, e := range entries[start:] {
		if e.Type != "assistant" {
			continue
		}
		var blocks []contentBlock
		if json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		for _, b := range blocks {
			if b.Type == "text" && strings.TrimSpace(b.Text) != "" {
				parts = append(parts, strings.TrimSpace(b.Text))
			}
		}
	}
	return strings.Join(parts, "\n\n"), nil
}

// isPrompt: a user entry with text (a string, or text blocks), not a tool result.
func isPrompt(raw json.RawMessage) bool {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s) != ""
	}
	var blocks []contentBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return false
	}
	text := false
	for _, b := range blocks {
		switch b.Type {
		case "tool_result":
			return false
		case "text":
			text = true
		}
	}
	return text
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func esc(s string) string { return htmlEscaper.Replace(s) }

type segment struct {
	text string
	code bool
}

// segments splits markdown into plain text and fenced code blocks (fences dropped).
func segments(md string) []segment {
	var out []segment
	var cur []string
	code := false
	flush := func() {
		if len(cur) > 0 {
			out = append(out, segment{strings.Join(cur, "\n"), code})
			cur = nil
		}
	}
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(strings.TrimLeft(line, " "), "```") {
			flush()
			code = !code
			continue
		}
		cur = append(cur, line)
	}
	flush()
	return out
}

// units counts characters the way Telegram does (UTF-16 code units).
func units(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// prefixUnits returns the byte length of the longest prefix of s with at most n units.
func prefixUnits(s string, n int) int {
	u := 0
	for i, r := range s {
		w := 1
		if r >= 0x10000 {
			w = 2
		}
		if u+w > n {
			return i
		}
		u += w
	}
	return len(s)
}

// splitMessage turns an answer into Telegram HTML messages of at most limit
// visible characters: plain text escaped, fenced code in <pre>.
func splitMessage(md string, limit int) []string {
	var parts []string
	var cur strings.Builder
	used := 0
	flush := func() {
		if s := strings.TrimSpace(cur.String()); s != "" {
			parts = append(parts, s)
		}
		cur.Reset()
		used = 0
	}
	for _, seg := range segments(md) {
		text := seg.text
		if seg.code {
			text = strings.Trim(text, "\n")
		}
		for text != "" {
			if used == 0 && !seg.code {
				text = strings.TrimLeft(text, "\n")
				if text == "" {
					break
				}
			}
			room := limit - used
			if seg.code {
				room-- // the newline after </pre>
				if used > 0 {
					room-- // the newline before <pre>
				}
			}
			chunk, rest := cutText(text, room, used == 0)
			if chunk == "" {
				if used == 0 { // limit too small for even one character: take one anyway
					_, w := utf8.DecodeRuneInString(text)
					chunk, rest = text[:w], text[w:]
				} else {
					flush()
					continue
				}
			}
			if seg.code {
				if used > 0 {
					cur.WriteString("\n")
					used++
				}
				cur.WriteString("<pre>" + esc(strings.TrimRight(chunk, "\n")) + "</pre>\n")
				used++
			} else {
				cur.WriteString(esc(chunk))
			}
			used += units(chunk)
			text = rest
			if rest != "" {
				flush()
			}
		}
	}
	flush()
	return parts
}

// cutText takes the part of text that fits in room units, preferring to cut
// after a newline. If nothing fits nicely and the message is not empty, it
// returns "" so the caller starts a new message.
func cutText(text string, room int, fresh bool) (string, string) {
	if room <= 0 {
		return "", text
	}
	if units(text) <= room {
		return text, ""
	}
	i := prefixUnits(text, room)
	if nl := strings.LastIndexByte(text[:i], '\n'); nl > 0 {
		return text[:nl+1], text[nl+1:]
	}
	if !fresh || i == 0 {
		return "", text
	}
	return text[:i], text[i:]
}
