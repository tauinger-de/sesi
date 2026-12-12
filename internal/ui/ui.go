// Package ui is the interactive session picker.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/tauinger-de/sesi/internal/agents"
	"github.com/tauinger-de/sesi/internal/sessions"
)

// Choice is the picked session. Agent is set when the session is running.
type Choice struct {
	Session sessions.Session
	Agent   *agents.Agent
}

// Pick shows the picker and returns the choice, or nil if the user quit.
// Typing filters immediately; only the arrow and page keys navigate.
// live maps session IDs to running sessions (may be nil).
// liveErr, if set, is shown so the user knows running sessions are unmarked.
func Pick(all []sessions.Session, live map[string]agents.Agent, liveErr error) (*Choice, error) {
	final, err := tea.NewProgram(newModel(all, live, liveErr)).Run()
	if err != nil {
		return nil, err
	}
	return final.(model).chosen, nil
}

func newModel(all []sessions.Session, live map[string]agents.Agent, liveErr error) model {
	items := make([]list.Item, len(all))
	for i, s := range all {
		it := item{s: s}
		if a, ok := live[s.ID]; ok {
			it.agent = &a
		}
		items[i] = it
	}
	l := list.New(items, delegate{}, 0, 0)
	l.Filter = keywordFilter
	l.SetStatusBarItemName("session", "sessions")
	// The list only renders; the model owns input, title and help.
	l.SetShowTitle(false)
	l.SetShowFilter(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)

	in := textinput.New()
	in.Prompt = "> "
	in.Placeholder = "type to filter by name or directory"
	focus := in.Focus()

	return model{list: l, input: in, total: len(all), liveErr: liveErr, initCmd: focus}
}

type item struct {
	s     sessions.Session
	agent *agents.Agent
}

func (i item) FilterValue() string { return i.s.Title + " " + i.s.Cwd }

// keywordFilter keeps targets containing every whitespace-separated term,
// case-insensitively. Unlike the default fuzzy filter it keeps the input
// order, so matches stay most-recent-first.
func keywordFilter(term string, targets []string) []list.Rank {
	terms := strings.Fields(strings.ToLower(term))
	var ranks []list.Rank
	for i, t := range targets {
		t = strings.ToLower(t)
		ok := true
		for _, k := range terms {
			if !strings.Contains(t, k) {
				ok = false
				break
			}
		}
		if ok {
			ranks = append(ranks, list.Rank{Index: i})
		}
	}
	return ranks
}

type model struct {
	list    list.Model
	input   textinput.Model
	total   int
	liveErr error
	initCmd tea.Cmd
	chosen  *Choice
	confirm *Choice // open in another terminal; waiting for y/N
}

// Lines the model draws around the list: input, count, blank, help.
const chromeHeight = 4

func (m model) Init() tea.Cmd { return m.initCmd }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, max(msg.Height-chromeHeight, 1))
		m.input.SetWidth(max(msg.Width-4, 10))
		return m, nil
	case tea.KeyPressMsg:
		if m.confirm != nil {
			switch msg.String() {
			case "y", "Y":
				m.chosen = m.confirm
				return m, tea.Quit
			case "ctrl+c":
				return m, tea.Quit
			}
			m.confirm = nil // any other key cancels
			return m, nil
		}
		switch msg.String() {
		case "enter":
			it, ok := m.list.SelectedItem().(item)
			if !ok {
				return m, nil
			}
			c := &Choice{Session: it.s, Agent: it.agent}
			// Background sessions are attached to; only a session open in
			// another terminal would get a second, concurrent copy.
			if it.agent != nil && !it.agent.Background() {
				m.confirm = c
				return m, nil
			}
			m.chosen = c
			return m, tea.Quit
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			if m.input.Value() == "" {
				return m, tea.Quit
			}
			m.input.Reset()
			m.applyFilter()
			return m, nil
		case "up":
			m.list.CursorUp()
			return m, nil
		case "down":
			m.list.CursorDown()
			return m, nil
		case "pgup":
			m.list.PrevPage()
			return m, nil
		case "pgdown":
			m.list.NextPage()
			return m, nil
		}
	}
	// Everything else (typing, editing keys, paste, cursor blink) goes to the input.
	before := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	if m.input.Value() != before {
		m.applyFilter()
	}
	return m, cmd
}

func (m *model) applyFilter() {
	if q := strings.TrimSpace(m.input.Value()); q != "" {
		m.list.SetFilterText(q)
	} else {
		m.list.ResetFilter()
	}
}

func (m model) View() tea.View {
	count := fmt.Sprintf("%d sessions", m.total)
	if n := len(m.list.VisibleItems()); n != m.total {
		count = fmt.Sprintf("%d of %d sessions", n, m.total)
	}
	count = dimStyle.Render("  " + count)
	if m.liveErr != nil {
		count += warnStyle.Render(truncate("  · "+m.liveErr.Error(), max(m.list.Width()-20, 10)))
	}
	help := dimStyle.Render("↑/↓ move · pgup/pgdn page · enter resume/attach · esc clear/quit")
	if c := m.confirm; c != nil {
		// Keep it short: "[y/N]" must survive narrow terminals.
		help = warnStyle.Render(fmt.Sprintf(
			"Open in another terminal (pid %d). Resume a second copy? [y/N]", c.Agent.PID))
	}
	content := strings.Join([]string{
		m.input.View(),
		count,
		"",
		m.list.View(),
		help,
	}, "\n")
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

// colors maps Claude Code session color names to ANSI colors.
var colors = map[string]string{
	"red":    "1",
	"green":  "2",
	"yellow": "3",
	"blue":   "4",
	"purple": "5",
	"cyan":   "6",
	"orange": "208",
	"pink":   "213",
}

var (
	dimStyle  = lipgloss.NewStyle().Faint(true)
	warnStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("3"))
)

type delegate struct{}

func (delegate) Height() int                         { return 2 }
func (delegate) Spacing() int                        { return 1 }
func (delegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (delegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
	it, ok := li.(item)
	if !ok {
		return
	}
	s := it.s
	titleStyle := lipgloss.NewStyle().Bold(true)
	if c, ok := colors[s.Color]; ok {
		titleStyle = titleStyle.Foreground(lipgloss.Color(c))
	}
	gutter := "  "
	if index == m.Index() {
		// The bar uses the title's style, so it always matches the name's color
		// (the terminal default when the session has none).
		gutter = titleStyle.Render("▌ ")
	}
	width := max(m.Width()-2, 10)

	badge := liveBadge(it.agent)
	title := titleStyle.Render(truncate(s.Title, max(width-ansi.StringWidth(badge), 5))) + dimStyle.Render(badge)
	sub := dimStyle.Render(truncate(fmt.Sprintf("%s  ·  %s", tildify(s.Cwd), ago(s.LastActive)), width))
	fmt.Fprintf(w, "%s%s\n%s%s", gutter, title, gutter, sub)
}

// liveBadge marks running sessions, e.g. "  ● bg · blocked" or "  ● open · busy".
func liveBadge(a *agents.Agent) string {
	if a == nil {
		return ""
	}
	kind, state := "open", a.Status
	if a.Background() {
		kind = "bg"
		if a.State != "" {
			state = a.State
		}
	}
	if state == "" {
		return "  ● " + kind
	}
	return "  ● " + kind + " · " + state
}

// truncate cuts s to width terminal cells, accounting for wide characters.
func truncate(s string, width int) string { return ansi.Truncate(s, width, "…") }

func tildify(path string) string {
	home, err := os.UserHomeDir()
	if err == nil && (path == home || strings.HasPrefix(path, home+"/")) {
		return "~" + path[len(home):]
	}
	return path
}

func ago(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Format("2006-01-02")
	}
}
