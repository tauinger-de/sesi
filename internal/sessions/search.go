package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// Hit is a session that matched a full-text search.
type Hit struct {
	// Snippet is message text around the first match, whitespace collapsed.
	// Empty when the name or directory alone matched.
	Snippet string
}

// Search finds sessions whose conversation contains every whitespace-separated
// term of query, case-insensitively. A term also counts as found if it occurs
// in the session's name or directory. Only the text of user prompts and
// Claude's replies is searched, not tool calls, tool output or metadata.
// The transcripts of continued predecessors count as part of the session.
func Search(ctx context.Context, all []Session, query string) (map[string]Hit, error) {
	terms := strings.Fields(strings.ToLower(query))
	if len(terms) == 0 {
		return nil, nil
	}
	needles := make([][]byte, len(terms))
	for i, t := range terms {
		needles[i] = jsonEscape(t)
	}

	hits := map[string]Hit{}
	var mu sync.Mutex
	jobs := make(chan Session)
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for s := range jobs {
				if h, ok := searchSession(ctx, s, terms, needles); ok {
					mu.Lock()
					hits[s.ID] = h
					mu.Unlock()
				}
			}
		}()
	}
feed:
	for _, s := range all {
		select {
		case jobs <- s:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return hits, nil
}

// searchState tracks which terms one session has matched so far.
type searchState struct {
	terms   []string
	needles [][]byte
	found   []bool
	left    int
	snippet string
}

func (st *searchState) done() bool { return st.left == 0 && st.snippet != "" }

func searchSession(ctx context.Context, s Session, terms []string, needles [][]byte) (Hit, bool) {
	st := &searchState{terms: terms, needles: needles, found: make([]bool, len(terms)), left: len(terms)}
	name := strings.ToLower(s.Title + " " + s.Cwd)
	for i, t := range terms {
		if strings.Contains(name, t) {
			st.found[i] = true
			st.left--
		}
	}
	if st.left == 0 {
		return Hit{}, true // the name says enough; skip the transcript
	}
	for _, p := range append([]string{s.Path}, s.Continued...) {
		if searchFile(ctx, p, st) != nil || st.done() {
			break
		}
	}
	return Hit{Snippet: st.snippet}, st.left == 0
}

// searchFile feeds the conversation text of path into st. Lines are first
// matched as raw, lowercased JSON against the escaped terms, so only
// candidate lines are decoded.
func searchFile(ctx context.Context, path string, st *searchState) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 1<<20)
	var lower []byte
	for n := 0; ; n++ {
		if n%256 == 0 && ctx.Err() != nil {
			return ctx.Err()
		}
		line, err := r.ReadBytes('\n')
		if len(line) > 0 {
			lower = appendLower(lower[:0], line)
			candidate := false
			for i, nd := range st.needles {
				// Until a snippet exists, a found term is still worth decoding.
				if (!st.found[i] || st.snippet == "") && bytes.Contains(lower, nd) {
					candidate = true
					break
				}
			}
			if candidate {
				for _, text := range conversationText(line) {
					st.match(text)
				}
				if st.done() {
					return nil
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func (st *searchState) match(text string) {
	lower := strings.ToLower(text)
	for i, t := range st.terms {
		at := strings.Index(lower, t)
		if at < 0 {
			continue
		}
		if !st.found[i] {
			st.found[i] = true
			st.left--
		}
		if st.snippet == "" {
			src := text
			if len(lower) != len(text) { // case mapping changed byte offsets
				src = lower
			}
			st.snippet = snippet(src, at, len(t))
		}
	}
}

// snippet returns text around [at, at+n), cut at rune boundaries, with
// whitespace collapsed.
func snippet(text string, at, n int) string {
	const before, after = 40, 160
	start := at
	for r := 0; start > 0 && r < before; r++ {
		_, size := utf8.DecodeLastRuneInString(text[:start])
		start -= size
	}
	end := at + n
	for r := 0; end < len(text) && r < after; r++ {
		_, size := utf8.DecodeRuneInString(text[end:])
		end += size
	}
	out := strings.Join(strings.Fields(text[start:end]), " ")
	if start > 0 {
		out = "…" + out
	}
	if end < len(text) {
		out += "…"
	}
	return out
}

// convoRecord is the part of a user/assistant record that holds text.
type convoRecord struct {
	Type    string `json:"type"`
	IsMeta  bool   `json:"isMeta"` // injected by Claude Code, not typed by the user
	Message struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// conversationText returns the prompt and reply text of a user or assistant
// record: string content or "text" blocks. Tool use, tool results and
// thinking are left out.
func conversationText(line []byte) []string {
	var rec convoRecord
	if json.Unmarshal(line, &rec) != nil || rec.IsMeta || (rec.Type != "user" && rec.Type != "assistant") {
		return nil
	}
	c := bytes.TrimSpace(rec.Message.Content)
	if len(c) == 0 {
		return nil
	}
	if c[0] == '"' {
		var s string
		if json.Unmarshal(c, &s) != nil {
			return nil
		}
		return []string{s}
	}
	var blocks []contentBlock
	if json.Unmarshal(c, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			out = append(out, b.Text)
		}
	}
	return out
}

// appendLower appends the lowercase form of b to dst, with an ASCII fast path.
func appendLower(dst, b []byte) []byte {
	for i := 0; i < len(b); {
		c := b[i]
		if c < utf8.RuneSelf {
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			dst = append(dst, c)
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError {
			dst = append(dst, b[i:i+size]...)
		} else {
			dst = utf8.AppendRune(dst, unicode.ToLower(r))
		}
		i += size
	}
	return dst
}

// jsonEscape returns t as it appears inside a JSON string written by
// Claude Code (JSON.stringify: no HTML escaping, raw UTF-8).
func jsonEscape(t string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(t)
	b := bytes.TrimSpace(buf.Bytes())
	return b[1 : len(b)-1]
}
