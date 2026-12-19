// Command sesi lists Claude Code sessions, most recently used first, and
// resumes the chosen one in its working directory.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/tauinger-de/sesi/internal/agents"
	"github.com/tauinger-de/sesi/internal/sessions"
	"github.com/tauinger-de/sesi/internal/ui"
)

// version is set by release builds via -ldflags "-X main.version=...".
// Otherwise it comes from the module version Go stamps into the binary.
var version = ""

func versionString() string {
	if version != "" {
		return version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" {
		return bi.Main.Version
	}
	return "unknown"
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sesi:", err)
		os.Exit(1)
	}
}

func run() error {
	listOnly := flag.Bool("l", false, "print sessions (id, cwd, title, live state) instead of opening the picker")
	noCache := flag.Bool("no-cache", false, "ignore and do not write the index cache")
	query := flag.String("s", "", "full-text `query`: search the conversation text; with -l print the matches (and a snippet)")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("sesi", versionString())
		return nil
	}

	projectsDir, err := sessions.DefaultProjectsDir()
	if err != nil {
		return err
	}
	cachePath := ""
	if !*noCache {
		if cachePath, err = sessions.DefaultCachePath(); err != nil {
			return err
		}
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return err
	}

	// Ask Claude Code which sessions are running while the transcripts load.
	type liveResult struct {
		m   map[string]agents.Agent
		err error
	}
	liveCh := make(chan liveResult, 1)
	go func() {
		m, err := agents.Running(claude)
		liveCh <- liveResult{m, err}
	}()
	all, err := sessions.Load(projectsDir, cachePath)
	if err != nil {
		return err
	}
	live := <-liveCh
	if live.err != nil {
		live.err = fmt.Errorf("running sessions unknown: claude agents --json: %w", live.err)
	}

	if *listOnly {
		if live.err != nil {
			fmt.Fprintln(os.Stderr, "sesi:", live.err)
		}
		if *query == "" {
			for _, s := range all {
				fmt.Printf("%s\t%s\t%s\t%s\n", s.ID, s.Cwd, s.Title, liveColumn(live.m, s.ID))
			}
			return nil
		}
		hits, err := sessions.Search(context.Background(), all, *query)
		if err != nil {
			return err
		}
		for _, s := range all {
			if h, ok := hits[s.ID]; ok {
				fmt.Printf("%s\t%s\t%s\t%s\t%s\n", s.ID, s.Cwd, s.Title, liveColumn(live.m, s.ID), h.Snippet)
			}
		}
		return nil
	}
	if len(all) == 0 {
		return fmt.Errorf("no sessions found in %s", projectsDir)
	}

	trash := sessions.DefaultTrashDir()
	claudeDir := filepath.Dir(projectsDir)
	chosen, err := ui.Pick(all, live.m, ui.Options{
		LiveErr: live.err,
		Query:   *query,
		Search:  sessions.Search,
		Trash:   trash != "",
		Delete: func(s sessions.Session) error {
			return sessions.Remove(s, claudeDir, trash)
		},
	})
	if err != nil || chosen == nil {
		return err
	}
	if a := chosen.Agent; a != nil && a.Background() {
		return attach(claude, chosen.Session, *a)
	}
	return resume(claude, chosen.Session)
}

// liveColumn is the -l state column: "bg:<id>:<state>", "open:<status>" or "-".
func liveColumn(live map[string]agents.Agent, id string) string {
	a, ok := live[id]
	switch {
	case !ok:
		return "-"
	case a.Background():
		return "bg:" + a.ID + ":" + a.State
	default:
		return "open:" + a.Status
	}
}

// resume replaces this process with `claude --resume <id>` running in the
// session's cwd. Claude Code looks sessions up by the cwd's project dir, so
// starting anywhere else would not find it.
func resume(claude string, s sessions.Session) error {
	if err := os.Chdir(s.Cwd); err != nil {
		return fmt.Errorf("session %s: working directory unavailable: %w", s.ID, err)
	}
	return syscall.Exec(claude, []string{"claude", "--resume", s.ID}, envWithPWD(s.Cwd))
}

// attach replaces this process with `claude attach <id>` for a session that
// runs in the background. Resuming it instead would start a second copy.
func attach(claude string, s sessions.Session, a agents.Agent) error {
	if a.ID == "" {
		return fmt.Errorf("session %s runs in the background but has no attach id", s.ID)
	}
	env := os.Environ()
	if os.Chdir(s.Cwd) == nil { // nice to have; attach does not need it
		env = envWithPWD(s.Cwd)
	}
	return syscall.Exec(claude, []string{"claude", "attach", a.ID}, env)
}

func envWithPWD(cwd string) []string {
	env := []string{"PWD=" + cwd}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PWD=") {
			env = append(env, kv)
		}
	}
	return env
}
