package sessions

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

// meta is the per-session state accumulated while scanning a transcript.
// It is persisted in the cache so a grown file can be scanned from Offset on.
type meta struct {
	Offset      int64  `json:"offset"` // bytes consumed: end of the last complete line
	CustomTitle string `json:"customTitle,omitempty"`
	AITitle     string `json:"aiTitle,omitempty"`
	LastPrompt  string `json:"lastPrompt,omitempty"`
	Color       string `json:"color,omitempty"`
	FirstCwd    string `json:"firstCwd,omitempty"`
	MatchedCwd  string `json:"matchedCwd,omitempty"` // a cwd whose encoding equals the project dir name
	ContinuedIn string `json:"continuedIn,omitempty"`
	// LastActivity is the newest user/assistant message timestamp. File mtime
	// is no proxy for use: Claude Code appends bookkeeping records to many
	// sessions at once.
	LastActivity time.Time `json:"lastActivity"`
}

// Line prefixes of the metadata records we care about. Claude Code writes
// these with "type" as the first key, so a prefix check avoids unmarshalling
// the (often huge) message lines.
var (
	pfxCustomTitle = []byte(`{"type":"custom-title"`)
	pfxAITitle     = []byte(`{"type":"ai-title"`)
	pfxLastPrompt  = []byte(`{"type":"last-prompt"`)
	pfxAgentColor  = []byte(`{"type":"agent-color"`)
	pfxContinuedIn = []byte(`{"type":"continued-in"`)
	keyTimestamp   = []byte(`"timestamp":"`)
)

// message is the subset of a user/assistant conversation record we need.
type message struct {
	Type      string    `json:"type"`
	Timestamp time.Time `json:"timestamp"`
	Cwd       string    `json:"cwd"`
}

type record struct {
	CustomTitle          string `json:"customTitle"`
	AITitle              string `json:"aiTitle"`
	LastPrompt           string `json:"lastPrompt"`
	AgentColor           string `json:"agentColor"`
	ContinuedInSessionID string `json:"continuedInSessionId"`
}

// scanFile reads path from m.Offset to the last complete line and folds every
// record into m. A trailing line without '\n' (still being written) is left
// for the next scan.
func scanFile(path, projectDir string, m *meta) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(m.Offset, io.SeekStart); err != nil {
		return err
	}
	r := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return nil // incomplete tail (or nothing) is not consumed
		}
		if err != nil {
			return err
		}
		m.Offset += int64(len(line))
		applyLine(line, projectDir, m)
	}
}

func applyLine(line []byte, projectDir string, m *meta) {
	switch {
	case bytes.HasPrefix(line, pfxCustomTitle),
		bytes.HasPrefix(line, pfxAITitle),
		bytes.HasPrefix(line, pfxLastPrompt),
		bytes.HasPrefix(line, pfxAgentColor),
		bytes.HasPrefix(line, pfxContinuedIn):
		var rec record
		if json.Unmarshal(line, &rec) != nil {
			return
		}
		// Records repeat during a session; the last non-empty value wins.
		setIf(&m.CustomTitle, rec.CustomTitle)
		setIf(&m.AITitle, rec.AITitle)
		setIf(&m.LastPrompt, rec.LastPrompt)
		setIf(&m.Color, rec.AgentColor)
		setIf(&m.ContinuedIn, rec.ContinuedInSessionID)
		return
	}
	// Conversation records carry top-level "type", "timestamp" and "cwd".
	// Keys of the same names can also occur nested inside "message", which
	// comes first, so decode properly instead of searching the raw bytes.
	if !bytes.Contains(line, keyTimestamp) {
		return
	}
	var msg message
	if json.Unmarshal(line, &msg) != nil || (msg.Type != "user" && msg.Type != "assistant") {
		return
	}
	if msg.Timestamp.After(m.LastActivity) {
		m.LastActivity = msg.Timestamp
	}
	if m.MatchedCwd != "" || msg.Cwd == "" {
		return
	}
	if m.FirstCwd == "" {
		m.FirstCwd = msg.Cwd
	}
	if EncodeProjectDir(msg.Cwd) == projectDir {
		m.MatchedCwd = msg.Cwd
	}
}

func setIf(dst *string, v string) {
	if v != "" {
		*dst = v
	}
}

// EncodeProjectDir mirrors how Claude Code names project directories under
// ~/.claude/projects: every character outside [a-zA-Z0-9] becomes '-'.
// Claude Code does this per UTF-16 code unit (JS regex), so a rune outside
// the BMP turns into two dashes.
func EncodeProjectDir(path string) string {
	var b strings.Builder
	b.Grow(len(path))
	for _, c := range path {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
			b.WriteRune(c)
		case c > 0xFFFF:
			b.WriteString("--")
		default:
			b.WriteByte('-')
		}
	}
	return b.String()
}
