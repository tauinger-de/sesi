// Package ui is the interactive session picker.
package ui

import (
	"context"
	"errors"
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

// Options configures the picker beyond the session list.
type Options struct {
	// LiveErr, if set, is shown so the user knows running sessions are unmarked.
	LiveErr error
	// Query starts the picker in full-text mode with this search.
	Query string
	// Search runs a full-text search; nil disables full-text mode.
	Search func(context.Context, []sessions.Session, string) (map[string]sessions.Hit, error)
	// Delete removes a session; nil disables deleting.
	Delete func(sessions.Session) error
	// Trash says Delete moves to the Trash rather than deleting for good.
	Trash bool
}

// searchDelay is how long typing must pause before a full-text search starts.
const searchDelay = 250 * time.Millisecond

// Pick shows the picker and returns the choice, or nil if the user quit.
// Typing filters immediately; only the arrow and page keys navigate.
// live maps session IDs to running sessions (may be nil).
func Pick(all []sessions.Session, live map[string]agents.Agent, opts Options) (*Choice, error) {
	final, err := tea.NewProgram(newModel(all, live, opts)).Run()
	if err != nil {
		return nil, err
	}
	m := final.(model)
	if m.cancel != nil {
		m.cancel()
	}
	return m.chosen, nil
}

func newModel(all []sessions.Session, live map[string]agents.Agent, opts Options) model {
	items := make([]item, len(all))
	for i, s := range all {
		items[i] = item{s: s}
		if a, ok := live[s.ID]; ok {
			items[i].agent = &a
		}
	}
	marked := map[string]bool{}
	l := list.New(nil, delegate{marked: marked}, 0, 0)
	l.Filter = keywordFilter
	l.SetStatusBarItemName("session", "sessions")
	// The list only renders; the model owns input, title and help.
	l.SetShowTitle(false)
	l.SetShowFilter(false)
	l.SetShowStatusBar(false)
	l.SetShowHelp(false)

	m := model{list: l, input: textinput.New(), all: items, marked: marked, opts: opts}
	m.initCmd = m.input.Focus()
	m.setMode(false)
	if opts.Query != "" && opts.Search != nil {
		m.input.SetValue(opts.Query)
		m.setMode(true)
		m.searching = true
		m.initCmd = tea.Batch(m.initCmd, m.searchCmd())
	}
	m.rebuild(false)
	return m
}

type item struct {
	s       sessions.Session
	agent   *agents.Agent
	snippet string // full-text match, shown in full-text mode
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
	all     []item          // every session, most recent first
	marked  map[string]bool // session IDs marked for deletion; shared with the delegate
	opts    Options
	initCmd tea.Cmd
	chosen  *Choice
	confirm *Choice // open in another terminal; waiting for y/N

	confirmDelete []item // waiting for y/N
	status        string // result of the last action, cleared by the next key
	statusErr     bool

	// Full-text mode. seq identifies the latest query; results of older
	// queries are dropped. hits is nil until a search for a non-empty query
	// has finished.
	fullText  bool
	seq       int
	searching bool
	cancel    context.CancelFunc
	hits      map[string]sessions.Hit
}

type searchTickMsg struct{ seq int }

type searchDoneMsg struct {
	seq  int
	hits map[string]sessions.Hit
	err  error
}

// Lines the model draws around the list: input, count, blank, help.
const chromeHeight = 4

func (m model) Init() tea.Cmd { return m.initCmd }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, max(msg.Height-chromeHeight, 1))
		m.input.SetWidth(max(msg.Width-12, 10))
		return m, nil
	case searchTickMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		return m, m.searchCmd()
	case searchDoneMsg:
		if msg.seq != m.seq {
			return m, nil
		}
		m.searching = false
		if msg.err != nil {
			if !errors.Is(msg.err, context.Canceled) {
				m.status, m.statusErr = "search failed: "+msg.err.Error(), true
			}
			return m, nil
		}
		m.hits = msg.hits
		if m.hits == nil {
			m.hits = map[string]sessions.Hit{}
		}
		m.rebuild(false)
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
		if m.confirmDelete != nil {
			switch msg.String() {
			case "y", "Y":
				m.deleteConfirmed()
			case "ctrl+c":
				return m, tea.Quit
			}
			m.confirmDelete = nil // any other key cancels
			return m, nil
		}
		m.status, m.statusErr = "", false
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
			return m, m.queryChanged()
		case "tab":
			if it, ok := m.list.SelectedItem().(item); ok && m.opts.Delete != nil {
				if m.marked[it.s.ID] {
					delete(m.marked, it.s.ID)
				} else {
					m.marked[it.s.ID] = true
				}
				m.list.CursorDown()
			}
			return m, nil
		case "ctrl+d":
			m.askDelete()
			return m, nil
		case "ctrl+f":
			if m.opts.Search == nil {
				return m, nil
			}
			m.setMode(!m.fullText)
			return m, m.queryChanged()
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
		cmd = tea.Batch(cmd, m.queryChanged())
	}
	return m, cmd
}

// setMode switches between filtering by name and full-text search.
func (m *model) setMode(fullText bool) {
	m.fullText = fullText
	m.list.SetDelegate(delegate{marked: m.marked, snippets: fullText})
	if fullText {
		m.input.Prompt = "text> "
		m.input.Placeholder = "search the conversations (ctrl+f: back to names)"
	} else {
		m.input.Prompt = "> "
		m.input.Placeholder = "type to filter by name or directory"
		if m.opts.Search != nil {
			m.input.Placeholder += " (ctrl+f: full text)"
		}
	}
}

// queryChanged updates the list for a new input value. Name filtering is
// immediate; a full-text search starts once typing pauses.
func (m *model) queryChanged() tea.Cmd {
	if !m.fullText {
		m.rebuild(false)
		return nil
	}
	m.seq++
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if strings.TrimSpace(m.input.Value()) == "" {
		m.searching, m.hits = false, nil
		m.rebuild(false)
		return nil
	}
	// Until the new results arrive the previous ones stay on screen.
	m.searching = true
	seq := m.seq
	return tea.Tick(searchDelay, func(time.Time) tea.Msg { return searchTickMsg{seq} })
}

// searchCmd starts the full-text search for the current input.
func (m *model) searchCmd() tea.Cmd {
	if m.cancel != nil {
		m.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel = cancel
	all := make([]sessions.Session, len(m.all))
	for i, it := range m.all {
		all[i] = it.s
	}
	seq, query, search := m.seq, m.input.Value(), m.opts.Search
	return func() tea.Msg {
		hits, err := search(ctx, all, query)
		return searchDoneMsg{seq, hits, err}
	}
}

// rebuild sets the list's items from m.all for the current mode and input.
// keepCursor keeps the cursor's position, else it goes to the top.
func (m *model) rebuild(keepCursor bool) {
	idx := m.list.Index()
	m.list.ResetFilter()
	q := strings.TrimSpace(m.input.Value())
	var items []list.Item
	for _, it := range m.all {
		if m.fullText && q != "" {
			h, ok := m.hits[it.s.ID]
			if !ok {
				continue
			}
			it.snippet = h.Snippet
		}
		items = append(items, it)
	}
	m.list.SetItems(items)
	if !m.fullText && q != "" {
		m.list.SetFilterText(q)
	}
	if n := len(m.list.VisibleItems()); keepCursor && n > 0 {
		m.list.Select(min(idx, n-1))
	} else {
		m.list.GoToStart()
	}
}

// askDelete asks to delete the marked sessions, or the selected one if none
// is marked. Running sessions are refused.
func (m *model) askDelete() {
	if m.opts.Delete == nil {
		return
	}
	var targets []item
	for _, it := range m.all {
		if m.marked[it.s.ID] {
			targets = append(targets, it)
		}
	}
	if len(targets) == 0 {
		it, ok := m.list.SelectedItem().(item)
		if !ok {
			return
		}
		targets = []item{it}
	}
	for _, it := range targets {
		if it.agent != nil {
			m.status, m.statusErr = fmt.Sprintf("“%s” is running; close or stop it before deleting", it.s.Title), true
			return
		}
	}
	m.confirmDelete = targets
}

func (m *model) deleteConfirmed() {
	gone := map[string]bool{}
	var failed error
	for _, it := range m.confirmDelete {
		if err := m.opts.Delete(it.s); err != nil {
			failed = fmt.Errorf("%s: %w", it.s.Title, err)
			break
		}
		gone[it.s.ID] = true
		delete(m.marked, it.s.ID)
	}
	kept := m.all[:0]
	for _, it := range m.all {
		if !gone[it.s.ID] {
			kept = append(kept, it)
		}
	}
	m.all = kept
	m.rebuild(true)

	where := "deleted"
	if m.opts.Trash {
		where = "moved to the Trash"
	}
	switch {
	case failed != nil && len(gone) > 0:
		m.status, m.statusErr = fmt.Sprintf("%s %s; delete failed: %v", plural(len(gone)), where, failed), true
	case failed != nil:
		m.status, m.statusErr = "delete failed: "+failed.Error(), true
	default:
		m.status = plural(len(gone)) + " " + where
	}
}

func plural(n int) string {
	if n == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", n)
}

func (m model) View() tea.View {
	width := max(m.list.Width(), 20)
	total := len(m.all)
	count := plural(total)
	if n := len(m.list.VisibleItems()); n != total {
		count = fmt.Sprintf("%d of %d sessions", n, total)
	}
	if n := len(m.marked); n > 0 {
		count += fmt.Sprintf(" · %d marked", n)
	}
	if m.searching {
		count += " · searching…"
	}
	line := dimStyle.Render("  " + count)
	switch {
	case m.status != "" && m.statusErr:
		line += warnStyle.Render(truncate("  · "+m.status, max(width-ansi.StringWidth(count)-2, 10)))
	case m.status != "":
		line += okStyle.Render(truncate("  · "+m.status, max(width-ansi.StringWidth(count)-2, 10)))
	case m.opts.LiveErr != nil:
		line += warnStyle.Render(truncate("  · "+m.opts.LiveErr.Error(), max(width-ansi.StringWidth(count)-2, 10)))
	}

	keys := []string{"↑/↓ move", "enter resume"}
	if m.opts.Delete != nil {
		keys = append(keys, "tab mark", "ctrl+d delete")
	}
	if m.opts.Search != nil {
		if m.fullText {
			keys = append(keys, "ctrl+f names")
		} else {
			keys = append(keys, "ctrl+f full text")
		}
	}
	keys = append(keys, "esc clear/quit")
	help := dimStyle.Render(truncate(strings.Join(keys, " · "), width))
	if c := m.confirm; c != nil {
		// Keep it short: "[y/N]" must survive narrow terminals.
		help = warnStyle.Render(fmt.Sprintf(
			"Open in another terminal (pid %d). Resume a second copy? [y/N]", c.Agent.PID))
	}
	if t := m.confirmDelete; t != nil {
		help = warnStyle.Render(deletePrompt(t, m.opts.Trash, width))
	}
	content := strings.Join([]string{
		m.input.View(),
		line,
		"",
		m.list.View(),
		help,
	}, "\n")
	v := tea.NewView(content)
	v.AltScreen = true
	return v
}

// deletePrompt asks for confirmation; the title is cut so "[y/N]" fits.
func deletePrompt(targets []item, trash bool, width int) string {
	what := plural(len(targets))
	if len(targets) == 1 {
		const suffix = "“” permanently? [y/N]"
		what = "“" + truncate(targets[0].s.Title, max(width-len("Delete ")-ansi.StringWidth(suffix), 8)) + "”"
	}
	if trash {
		return "Move " + what + " to the Trash? [y/N]"
	}
	return "Delete " + what + " permanently? [y/N]"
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
	okStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	markStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("1"))
	snipStyle = lipgloss.NewStyle().Faint(true).Italic(true)
)

// delegate renders a session as its title line and a "cwd · age" line, plus
// the matching text in full-text mode.
type delegate struct {
	marked   map[string]bool
	snippets bool
}

func (d delegate) Height() int {
	if d.snippets {
		return 3
	}
	return 2
}
func (delegate) Spacing() int                        { return 1 }
func (delegate) Update(tea.Msg, *list.Model) tea.Cmd { return nil }

func (d delegate) Render(w io.Writer, m list.Model, index int, li list.Item) {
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

	mark := ""
	if d.marked[s.ID] {
		mark = "✕ "
	}
	badge := liveBadge(it.agent)
	title := markStyle.Render(mark) +
		titleStyle.Render(truncate(s.Title, max(width-ansi.StringWidth(mark+badge), 5))) +
		dimStyle.Render(badge)
	sub := dimStyle.Render(truncate(fmt.Sprintf("%s  ·  %s", tildify(s.Cwd), ago(s.LastActive)), width))
	fmt.Fprintf(w, "%s%s\n%s%s", gutter, title, gutter, sub)
	if d.snippets {
		fmt.Fprintf(w, "\n%s%s", gutter, snipStyle.Render(truncate(it.snippet, width)))
	}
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
