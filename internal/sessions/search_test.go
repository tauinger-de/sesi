package sessions

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestSearch(t *testing.T) {
	root := t.TempDir()
	cache := filepath.Join(t.TempDir(), "index.json")
	writeSession(t, root, "/work/app", "aaaa-1",
		`{"type":"custom-title","customTitle":"Deploy","sessionId":"aaaa-1"}`+"\n"+
			`{"parentUuid":null,"type":"user","message":{"role":"user","content":"Wie deploye ich die Größe?"},"timestamp":"2026-01-01T10:00:00Z","cwd":"/work/app"}`+"\n"+
			`{"parentUuid":"x","type":"assistant","message":{"role":"assistant","content":[{"type":"thinking","thinking":"secret plan"},{"type":"text","text":"Use the \"Kubernetes\" rollout.\nDone."}]},"timestamp":"2026-01-01T10:01:00Z","cwd":"/work/app"}`+"\n"+
			`{"parentUuid":"y","type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"toolonly output"}]},"timestamp":"2026-01-01T10:02:00Z","cwd":"/work/app"}`+"\n"+
			`{"parentUuid":"z","type":"user","isMeta":true,"message":{"role":"user","content":"metaonly text"},"timestamp":"2026-01-01T10:03:00Z","cwd":"/work/app"}`)
	// An old session continued in bbbb-2: its text counts for bbbb-2.
	writeSession(t, root, "/work/lib", "old-0",
		`{"parentUuid":null,"type":"user","message":{"role":"user","content":"remember the zebra"},"timestamp":"2026-01-01T09:00:00Z","cwd":"/work/lib"}`+"\n"+
			`{"type":"continued-in","continuedInSessionId":"bbbb-2","sessionId":"old-0"}`+"\n")
	writeSession(t, root, "/work/lib", "bbbb-2",
		`{"parentUuid":null,"type":"user","message":{"role":"user","content":"rollout of the library"},"timestamp":"2026-01-02T10:00:00Z","cwd":"/work/lib"}`+"\n")

	all, err := Load(root, cache)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != "bbbb-2" || len(all[0].Continued) != 1 {
		t.Fatalf("sessions = %+v", all)
	}

	ids := func(q string) []string {
		t.Helper()
		hits, err := Search(context.Background(), all, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for id := range hits {
			out = append(out, id)
		}
		sort.Strings(out)
		return out
	}
	cases := map[string][]string{
		"ROLLOUT":            {"aaaa-1", "bbbb-2"},
		"rollout kubernetes": {"aaaa-1"},
		`"kubernetes"`:       {"aaaa-1"}, // quotes are escaped in the JSON
		"größe":              {"aaaa-1"}, // case-folded non-ASCII
		"deploy kubernetes":  {"aaaa-1"}, // "deploy" matches the title
		"zebra library":      {"bbbb-2"}, // across continued transcripts
		"secret":             nil,        // thinking is not searched
		"toolonly":           nil,        // nor tool output
		"metaonly":           nil,        // nor injected meta messages
		"parentuuid":         nil,        // nor JSON keys
		"rollout zebra app":  nil,
	}
	for q, want := range cases {
		if got := ids(q); !reflect.DeepEqual(got, want) {
			t.Errorf("Search(%q) = %v, want %v", q, got, want)
		}
	}

	hits, _ := Search(context.Background(), all, "kubernetes")
	if s := hits["aaaa-1"].Snippet; s != `Use the "Kubernetes" rollout. Done.` {
		t.Errorf("snippet = %q", s)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Search(ctx, all, "rollout"); err == nil {
		t.Error("cancelled search must fail")
	}
}

func TestSnippet(t *testing.T) {
	text := strings.Repeat("ä", 50) + "needle" + strings.Repeat("x", 300)
	s := snippet(text, strings.Index(text, "needle"), 6)
	if !strings.HasPrefix(s, "…"+strings.Repeat("ä", 40)+"needle") || !strings.HasSuffix(s, "x…") {
		t.Errorf("snippet = %q", s)
	}
}

func TestRemove(t *testing.T) {
	claude := t.TempDir()
	root := filepath.Join(claude, "projects")
	trash := t.TempDir()
	mk := func(p string) {
		t.Helper()
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	old := writeSession(t, root, "/work/lib", "old-0",
		`{"type":"user","timestamp":"2026-01-01T09:00:00Z","cwd":"/work/lib"}`+"\n"+
			`{"type":"continued-in","continuedInSessionId":"bbbb-2","sessionId":"old-0"}`+"\n")
	cur := writeSession(t, root, "/work/lib", "bbbb-2",
		`{"type":"user","timestamp":"2026-01-02T10:00:00Z","cwd":"/work/lib"}`+"\n")
	keep := writeSession(t, root, "/work/lib", "keep-3",
		`{"type":"user","timestamp":"2026-01-03T10:00:00Z","cwd":"/work/lib"}`+"\n")
	mk(filepath.Join(filepath.Dir(cur), "bbbb-2", "subagents"))
	mk(filepath.Join(claude, "file-history", "bbbb-2"))
	mk(filepath.Join(claude, "file-history", "old-0"))
	mk(filepath.Join(claude, "session-env", "keep-3"))

	all, err := Load(root, "")
	if err != nil {
		t.Fatal(err)
	}
	var s Session
	for _, x := range all {
		if x.ID == "bbbb-2" {
			s = x
		}
	}
	want := []string{
		cur,
		filepath.Join(filepath.Dir(cur), "bbbb-2"),
		filepath.Join(claude, "file-history", "bbbb-2"),
		old,
		filepath.Join(claude, "file-history", "old-0"),
	}
	if got := Files(s, claude); !reflect.DeepEqual(got, want) {
		t.Fatalf("Files = %v\nwant %v", got, want)
	}

	s.Title = "Lib: rollout/fix"
	if err := Remove(s, claude, trash); err != nil {
		t.Fatal(err)
	}
	for _, p := range want {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	dest := filepath.Join(trash, "sesi Lib- rollout-fix bbbb-2")
	for _, rel := range []string{"projects/-work-lib/bbbb-2.jsonl", "projects/-work-lib/bbbb-2/subagents", "file-history/old-0"} {
		if _, err := os.Stat(filepath.Join(dest, rel)); err != nil {
			t.Errorf("not in trash: %v", err)
		}
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("unrelated session touched: %v", err)
	}

	// Without a trash dir the files are deleted for good.
	k := Session{ID: "keep-3", Path: keep}
	if err := Remove(k, claude, ""); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{keep, filepath.Join(claude, "session-env", "keep-3")} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("%s still exists", p)
		}
	}
	if err := Remove(k, claude, ""); err == nil {
		t.Error("removing a missing session must fail")
	}
}
