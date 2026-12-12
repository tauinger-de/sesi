package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEncodeProjectDir(t *testing.T) {
	cases := map[string]string{
		"/Users/alice/code/sesi":          "-Users-alice-code-sesi",
		"/a/Mobile Documents/iCloud~md~x": "-a-Mobile-Documents-iCloud-md-x",
		"/tmp/Geschäft":                   "-tmp-Gesch-ft",
		"/tmp/x😀y":                        "-tmp-x--y",
	}
	for in, want := range cases {
		if got := EncodeProjectDir(in); got != want {
			t.Errorf("EncodeProjectDir(%q) = %q, want %q", in, got, want)
		}
	}
}

// writeSession creates <root>/<encoded cwd>/<id>.jsonl with the given lines.
func writeSession(t *testing.T, root, cwd, id, content string) string {
	t.Helper()
	dir := filepath.Join(root, EncodeProjectDir(cwd))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func appendTo(t *testing.T, p, content string) {
	t.Helper()
	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "index.json")

	// cwd changes mid-session: the one matching the project dir must win.
	p := writeSession(t, root, "/work/app", "aaaa-1",
		`{"type":"ai-title","aiTitle":"Auto title","sessionId":"aaaa-1"}`+"\n"+
			`{"message":{"cwd":"/nested"},"type":"user","timestamp":"2026-01-01T10:00:00Z","cwd":"/work/app/sub"}`+"\n"+
			`{"type":"assistant","timestamp":"2026-01-01T11:00:00Z","cwd":"/work/app"}`+"\n"+
			`{"type":"system","timestamp":"2026-06-01T00:00:00Z","cwd":"/work/app"}`+"\n"+
			`{"type":"custom-title","customTitle":"Old","sessionId":"aaaa-1"}`+"\n"+
			`{"type":"custom-title","customTitle":"My session","sessionId":"aaaa-1"}`+"\n"+
			`{"type":"agent-color","agentColor":"green","sessionId":"aaaa-1"}`+"\n")
	writeSession(t, root, "/work/other", "bbbb-2",
		`{"type":"last-prompt","lastPrompt":"fix\n  the   bug","sessionId":"bbbb-2"}`+"\n"+
			`{"type":"user","timestamp":"2026-01-02T00:00:00Z","cwd":"/work/other"}`+"\n")
	writeSession(t, root, "/work/old", "cccc-3",
		`{"type":"user","timestamp":"2026-01-03T00:00:00Z","cwd":"/work/old"}`+"\n"+
			`{"type":"continued-in","continuedInSessionId":"x","sessionId":"cccc-3"}`+"\n")
	writeSession(t, root, "/work/empty", "dddd-4", `{"type":"mode","mode":"normal"}`+"\n")

	// mtime would rank a newest; the message timestamps must decide.
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, future, future); err != nil {
		t.Fatal(err)
	}

	got, err := Load(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d sessions, want 2: %+v", len(got), got)
	}
	if got[0].ID != "bbbb-2" || got[1].ID != "aaaa-1" {
		t.Fatalf("order = %s, %s; want most recent first", got[0].ID, got[1].ID)
	}
	if got[0].Title != "fix the bug" {
		t.Errorf("last-prompt fallback title = %q", got[0].Title)
	}
	a := got[1]
	wantActive := time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC)
	if a.Title != "My session" || a.Color != "green" || a.Cwd != "/work/app" || !a.LastActive.Equal(wantActive) {
		t.Errorf("session a = %+v", a)
	}

	// Append a rename plus an incomplete line; the cached offset must not
	// consume the partial line, and the rename must be picked up.
	appendTo(t, p, `{"type":"custom-title","customTitle":"Renamed","sessionId":"aaaa-1"}`+"\n"+
		`{"type":"user","timestamp":"2026-02-01T00:00:00Z","cwd":"/work/app"}`+"\n"+
		`{"type":"agent-color","agentColor":"yel`)
	got, err = Load(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	a = got[0]
	if a.ID != "aaaa-1" || a.Title != "Renamed" || a.Color != "green" {
		t.Fatalf("after append: %+v", a)
	}

	appendTo(t, p, `low","sessionId":"aaaa-1"}`+"\n")
	got, err = Load(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Color != "yellow" {
		t.Fatalf("completed partial line not applied: color = %q", got[0].Color)
	}
}
