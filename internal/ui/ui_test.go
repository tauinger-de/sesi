package ui

import (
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
		m := newModel(all, live, nil)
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
