// Package ui is the interactive session picker.
package ui

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"sesi/internal/sessions"
)

// Pick shows the picker and returns the chosen session, or nil if the user quit.
func Pick(all []sessions.Session) (*sessions.Session, error) {
	items := make([]list.Item, len(all))
	for i, s := range all {
		items[i] = item{s}
	}
	l := list.New(items, delegate{}, 0, 0)
	l.Title = "Claude Code sessions"
	l.SetStatusBarItemName("session", "sessions")

	final, err := tea.NewProgram(model{list: l}).Run()
	if err != nil {
		return nil, err
	}
	return final.(model).chosen, nil
}

type item struct{ s sessions.Session }

// FilterValue lets "/" filtering match on both name and directory.
func (i item) FilterValue() string { return i.s.Title + " " + i.s.Cwd }

type model struct {
	list   list.Model
	chosen *sessions.Session
}

func (m model) Init() tea.Cmd { return nil }

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.list.SetSize(msg.Width, msg.Height)
	case tea.KeyPressMsg:
		// While typing a filter, enter applies the filter instead of choosing.
		if msg.String() == "enter" && !m.list.SettingFilter() {
			if it, ok := m.list.SelectedItem().(item); ok {
				s := it.s
				m.chosen = &s
				return m, tea.Quit
			}
		}
	}
	var cmd tea.Cmd
	m.list, cmd = m.list.Update(msg)
	return m, cmd
}

func (m model) View() tea.View {
	v := tea.NewView(m.list.View())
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
	cursorStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("12")).Bold(true)
	dimStyle    = lipgloss.NewStyle().Faint(true)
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
	gutter := "  "
	if index == m.Index() {
		gutter = cursorStyle.Render("▌ ")
	}
	width := max(m.Width()-2, 10)

	titleStyle := lipgloss.NewStyle().Bold(true)
	if c, ok := colors[s.Color]; ok {
		titleStyle = titleStyle.Foreground(lipgloss.Color(c))
	}
	title := titleStyle.Render(truncate(s.Title, width))
	sub := dimStyle.Render(truncate(fmt.Sprintf("%s  ·  %s", tildify(s.Cwd), ago(s.LastActive)), width))
	fmt.Fprintf(w, "%s%s\n%s%s", gutter, title, gutter, sub)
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
