// Command sesi lists Claude Code sessions, most recently used first, and
// resumes the chosen one in its working directory.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

	"sesi/internal/sessions"
	"sesi/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sesi:", err)
		os.Exit(1)
	}
}

func run() error {
	listOnly := flag.Bool("l", false, "print sessions (id, cwd, title) instead of opening the picker")
	noCache := flag.Bool("no-cache", false, "ignore and do not write the index cache")
	flag.Parse()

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
	all, err := sessions.Load(projectsDir, cachePath)
	if err != nil {
		return err
	}

	if *listOnly {
		for _, s := range all {
			fmt.Printf("%s\t%s\t%s\n", s.ID, s.Cwd, s.Title)
		}
		return nil
	}
	if len(all) == 0 {
		return fmt.Errorf("no sessions found in %s", projectsDir)
	}

	chosen, err := ui.Pick(all)
	if err != nil || chosen == nil {
		return err
	}
	return resume(*chosen)
}

// resume replaces this process with `claude --resume <id>` running in the
// session's cwd. Claude Code looks sessions up by the cwd's project dir, so
// starting anywhere else would not find it.
func resume(s sessions.Session) error {
	if err := os.Chdir(s.Cwd); err != nil {
		return fmt.Errorf("session %s: working directory unavailable: %w", s.ID, err)
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		return err
	}
	env := []string{"PWD=" + s.Cwd}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "PWD=") {
			env = append(env, kv)
		}
	}
	return syscall.Exec(claude, []string{"claude", "--resume", s.ID}, env)
}
