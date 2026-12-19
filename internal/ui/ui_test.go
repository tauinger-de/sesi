package ui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/tauinger-de/sesi/internal/agents"
	"github.com/tauinger-de/sesi/internal/sessions"
)

func TestKeywordFilter(t *testing.T) {
	targets := []string{
		"Deploy board /work/board",
		"datev export /work/Alice/datev",
		"Board rebuild /work/alice/board",
	}
	cases := map[string][]int{
		"board":       {0, 2},
		"BOARD alice": {2},
		"  alice  ":   {1, 2},
		"nothing":     nil,
	}
	for term, want := range cases {
		var got []int
		for _, r := range keywordFilter(term, targets) {
			got = append(got, r.Index)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("keywordFilter(%q) = %v, want %v", term, got, want)
		}
	}
}

func press(t *testing.T, m model, key string) model {
	t.Helper()
	var k tea.KeyPressMsg
	switch key {
	case "enter":
		k = tea.KeyPressMsg{Code: tea.KeyEnter}
	case "down":
		k = tea.KeyPressMsg{Code: tea.KeyDown}
	case "tab":
		k = tea.KeyPressMsg{Code: tea.KeyTab}
	case "ctrl+d", "ctrl+f":
		k = tea.KeyPressMsg{Code: rune(key[5]), Mod: tea.ModCtrl}
	default:
		k = tea.KeyPressMsg{Code: rune(key[0]), Text: key}
	}
	next, _ := m.Update(k)
	return next.(model)
}

func TestEnterOnRunningSessions(t *testing.T) {
	all := []sessions.Session{{ID: "plain", Title: "Plain"}, {ID: "open", Title: "Open"}, {ID: "bg", Title: "Bg"}}
	live := map[string]agents.Agent{
		"open": {Kind: "interactive", SessionID: "open", PID: 42, Status: "idle"},
		"bg":   {Kind: "background", SessionID: "bg", ID: "abcd1234", State: "blocked"},
	}
	start := func(down int) model {
		m := newModel(all, live, Options{})
		next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
		m = next.(model)
		for range down {
			m = press(t, m, "down")
		}
		return m
	}

	if m := press(t, start(0), "enter"); m.chosen == nil || m.chosen.Agent != nil || m.chosen.Session.ID != "plain" {
		t.Fatalf("plain session: chosen = %+v", m.chosen)
	}
	if m := press(t, start(2), "enter"); m.chosen == nil || m.chosen.Agent == nil || m.chosen.Agent.ID != "abcd1234" {
		t.Fatalf("background session must be chosen without asking: %+v", m.chosen)
	}

	m := press(t, start(1), "enter")
	if m.chosen != nil || m.confirm == nil {
		t.Fatalf("open session must ask first: chosen=%+v confirm=%+v", m.chosen, m.confirm)
	}
	if !strings.Contains(m.View().Content, "Resume a second copy?") {
		t.Error("confirmation prompt not shown")
	}
	if c := press(t, m, "n"); c.chosen != nil || c.confirm != nil || c.input.Value() != "" {
		t.Fatalf("n must cancel without typing: chosen=%+v confirm=%+v input=%q", c.chosen, c.confirm, c.input.Value())
	}
	if y := press(t, m, "y"); y.chosen == nil || y.chosen.Session.ID != "open" {
		t.Fatalf("y must confirm: %+v", y.chosen)
	}
}

func TestLiveBadge(t *testing.T) {
	cases := []struct {
		a    *agents.Agent
		want string
	}{
		{nil, ""},
		{&agents.Agent{Kind: "interactive", Status: "busy"}, "  ● open · busy"},
		{&agents.Agent{Kind: "background", Status: "idle", State: "blocked"}, "  ● bg · blocked"},
		{&agents.Agent{Kind: "background"}, "  ● bg"},
	}
	for _, c := range cases {
		if got := liveBadge(c.a); got != c.want {
			t.Errorf("liveBadge(%+v) = %q, want %q", c.a, got, c.want)
		}
	}
}

func sized(m model) model {
	next, _ := m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	return next.(model)
}

func visibleIDs(m model) []string {
	var ids []string
	for _, li := range m.list.VisibleItems() {
		ids = append(ids, li.(item).s.ID)
	}
	return ids
}

func TestDelete(t *testing.T) {
	all := []sessions.Session{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C"}, {ID: "run", Title: "Running"}}
	live := map[string]agents.Agent{"run": {Kind: "interactive", SessionID: "run"}}
	var deleted []string
	opts := Options{Trash: true, Delete: func(s sessions.Session) error {
		if s.ID == "c" {
			return errors.New("boom")
		}
		deleted = append(deleted, s.ID)
		return nil
	}}
	m := sized(newModel(all, live, opts))

	// Single delete of the selected session, cancelled with any other key.
	m = press(t, m, "ctrl+d")
	if len(m.confirmDelete) != 1 || !strings.Contains(m.View().Content, "Move “A” to the Trash? [y/N]") {
		t.Fatalf("expected confirmation for A: %+v", m.confirmDelete)
	}
	if m = press(t, m, "x"); m.confirmDelete != nil || deleted != nil || m.input.Value() != "" {
		t.Fatalf("x must cancel without typing: deleted=%v input=%q", deleted, m.input.Value())
	}

	// Mark a and b with tab (which moves down), then delete both.
	m = press(t, press(t, m, "tab"), "tab")
	if !m.marked["a"] || !m.marked["b"] || m.list.Index() != 2 {
		t.Fatalf("marks = %v, cursor = %d", m.marked, m.list.Index())
	}
	m = press(t, press(t, m, "ctrl+d"), "y")
	if !reflect.DeepEqual(deleted, []string{"a", "b"}) || len(m.marked) != 0 {
		t.Fatalf("deleted = %v, marks = %v", deleted, m.marked)
	}
	if got := visibleIDs(m); !reflect.DeepEqual(got, []string{"c", "run"}) {
		t.Fatalf("visible after delete = %v", got)
	}
	if !strings.Contains(m.View().Content, "2 sessions moved to the Trash") {
		t.Error("status not shown")
	}

	// A failing delete keeps the session and reports the error.
	m.list.Select(0)
	m = press(t, press(t, m, "ctrl+d"), "y")
	if got := visibleIDs(m); len(got) != 2 || !strings.Contains(m.status, "boom") {
		t.Fatalf("after failed delete: visible=%v status=%q", got, m.status)
	}

	// Running sessions are refused.
	m.list.Select(1)
	m = press(t, m, "ctrl+d")
	if m.confirmDelete != nil || !strings.Contains(m.status, "running") {
		t.Fatalf("running session must be refused: confirm=%v status=%q", m.confirmDelete, m.status)
	}
}

func TestFullText(t *testing.T) {
	all := []sessions.Session{{ID: "a", Title: "Alpha"}, {ID: "b", Title: "Beta"}, {ID: "c", Title: "Gamma"}}
	var queries []string
	search := func(_ context.Context, ss []sessions.Session, q string) (map[string]sessions.Hit, error) {
		queries = append(queries, q)
		return map[string]sessions.Hit{"c": {Snippet: "…about " + q}}, nil
	}
	m := sized(newModel(all, nil, Options{Search: search}))
	m = press(t, m, "ctrl+f")
	if !m.fullText {
		t.Fatal("ctrl+f must switch to full-text mode")
	}
	m = press(t, press(t, m, "z"), "q")
	if !m.searching || len(visibleIDs(m)) != 3 {
		t.Fatalf("typing must only schedule a search: searching=%v visible=%v", m.searching, visibleIDs(m))
	}

	// A stale tick is ignored; the current one starts the search.
	if _, cmd := m.Update(searchTickMsg{seq: m.seq - 1}); cmd != nil {
		t.Fatal("stale tick must not search")
	}
	_, cmd := m.Update(searchTickMsg{seq: m.seq})
	done := cmd().(searchDoneMsg)
	if !reflect.DeepEqual(queries, []string{"zq"}) {
		t.Fatalf("queries = %v", queries)
	}
	next, _ := m.Update(done)
	m = next.(model)
	if got := visibleIDs(m); !reflect.DeepEqual(got, []string{"c"}) || m.searching {
		t.Fatalf("visible = %v, searching = %v", got, m.searching)
	}
	if !strings.Contains(m.View().Content, "…about zq") {
		t.Error("snippet not shown")
	}

	// Back to names: the same input now filters by title.
	m = press(t, m, "ctrl+f")
	if got := visibleIDs(m); m.fullText || len(got) != 0 {
		t.Fatalf("name mode: fullText=%v visible=%v", m.fullText, got)
	}
}
